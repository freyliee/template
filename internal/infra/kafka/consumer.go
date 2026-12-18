package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/sync/errgroup"

	"github.com/freyliee/template/internal/consumer/tripcommands"
	"github.com/freyliee/template/internal/domain/trip"
)

type ExecuteCommand func(context.Context, trip.Data, uuid.UUID) (bool, error)

type commandOutcome struct {
	result    string
	dlqRecord *kgo.Record
	delivery  <-chan error
	done      bool
}

type Consumer struct {
	client     *kgo.Client
	publisher  *Publisher
	execute    ExecuteCommand
	logger     *slog.Logger
	group      string
	topic      string
	dlq        string
	consumed   metric.Int64Counter
	lag        metric.Registration
	lagTimeout time.Duration
	outcomes   map[int32]map[int64]*commandOutcome
}

func NewConsumer(client *kgo.Client, publisher *Publisher, execute ExecuteCommand, logger *slog.Logger, group, topic, dlq string, exportTimeout time.Duration) (*Consumer, error) {
	meter := publisher.tel.Metrics.Meter("tripgo.messaging")
	consumed, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}
	c := &Consumer{
		client: client, publisher: publisher, execute: execute, logger: logger, group: group, topic: topic, dlq: dlq, consumed: consumed,
		lagTimeout: min(publisher.timeout, exportTimeout/3),
		outcomes:   make(map[int32]map[int64]*commandOutcome),
	}
	c.lag, err = c.observeLag(meter, kadm.NewClient(client))
	if err != nil {
		return nil, err
	}

	return c, nil
}

func (c *Consumer) observeLag(meter metric.Meter, admin groupLagReader) (metric.Registration, error) {
	gauge, err := meter.Int64ObservableGauge("tripgo.consumer.lag")
	if err != nil {
		return nil, err
	}
	return meter.RegisterCallback(func(ctx context.Context, obs metric.Observer) error {
		timeout := c.lagTimeout
		if deadline, ok := ctx.Deadline(); ok {
			timeout = min(timeout, time.Until(deadline)/2)
		}
		queryCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		total, err := c.readLag(queryCtx, admin)
		if err != nil {
			c.logger.WarnContext(ctx, "read consumer lag failed", "group", c.group, "error", err)
			return nil
		}
		obs.ObserveInt64(gauge, total)

		return nil
	}, gauge)
}

func (c *Consumer) readLag(ctx context.Context, admin groupLagReader) (int64, error) {
	groups, err := admin.Lag(ctx, c.group)
	if err != nil {
		return 0, err
	}
	group, ok := groups[c.group]
	if !ok {
		return 0, fmt.Errorf("consumer group %s not found", c.group)
	}
	if err := group.Error(); err != nil {
		return 0, err
	}
	var total int64
	for _, partition := range group.Lag[c.topic] {
		if partition.Err != nil {
			return 0, partition.Err
		}
		total += partition.Lag
	}

	return total, nil
}

func (c *Consumer) Close() error {
	err := c.lag.Unregister()
	c.client.Close()

	return err
}

func (c *Consumer) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if !c.poll(ctx) {
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
			case <-timer.C:
			}
			timer.Stop()
		}
	}
}

func (c *Consumer) poll(ctx context.Context) bool {
	fetches := c.client.PollRecords(ctx, 16)
	defer c.client.AllowRebalance()
	if ctx.Err() != nil {
		return true
	}

	fetches.EachError(func(topic string, partition int32, err error) {
		c.logger.WarnContext(ctx, "fetch commands failed", "topic", topic, "partition", partition, "error", err)
	})

	var workers errgroup.Group
	workers.SetLimit(4)
	var partitions []kgo.FetchTopicPartition
	fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
		if len(partition.Records) > 0 {
			partitions = append(partitions, partition)
		}
	})

	ends := make([]int, len(partitions))
	for i, part := range partitions {
		outcomes := c.outcomes[part.Partition]
		if outcomes == nil {
			outcomes = make(map[int64]*commandOutcome)
			c.outcomes[part.Partition] = outcomes
		}
		for offset := range outcomes {
			if offset < part.Records[0].Offset {
				delete(outcomes, offset)
			}
		}

		workers.Go(func() error {
			for _, record := range part.Records {
				if ctx.Err() != nil || !c.handle(context.WithoutCancel(ctx), record, outcomes) {
					break
				}
				ends[i]++
			}

			return nil
		})
	}
	_ = workers.Wait()

	return c.commit(ctx, partitions, ends)
}

func (c *Consumer) commit(ctx context.Context, partitions []kgo.FetchTopicPartition, ends []int) bool {
	commits := make([]*kgo.Record, 0, len(partitions))
	for i, partition := range partitions {
		if ends[i] > 0 {
			commits = append(commits, partition.Records[ends[i]-1])
		}
	}

	if len(commits) > 0 {
		commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.publisher.timeout)
		err := c.client.CommitRecords(commitCtx, commits...)
		cancel()
		if err != nil {
			c.logger.ErrorContext(ctx, "commit command offsets failed", "error", err)
			clear(ends)
		} else {
			for _, record := range commits {
				outcomes := c.outcomes[record.Partition]
				for offset := range outcomes {
					if offset <= record.Offset {
						delete(outcomes, offset)
					}
				}
				if len(outcomes) == 0 {
					delete(c.outcomes, record.Partition)
				}
			}
		}
	}

	rewind := make(map[int32]kgo.EpochOffset)
	for i, partition := range partitions {
		if ends[i] < len(partition.Records) {
			record := partition.Records[ends[i]]
			rewind[record.Partition] = kgo.EpochOffset{Epoch: record.LeaderEpoch, Offset: record.Offset}
		}
	}
	if len(rewind) > 0 {
		c.client.SetOffsets(map[string]map[int32]kgo.EpochOffset{c.topic: rewind})
	}

	return len(rewind) == 0
}

func (c *Consumer) handle(ctx context.Context, record *kgo.Record, outcomes map[int64]*commandOutcome) bool {
	outcome, ok := outcomes[record.Offset]
	if !ok {
		outcome = c.process(ctx, record)
		outcomes[record.Offset] = outcome
	}

	if outcome.done {
		return true
	}
	if outcome.dlqRecord != nil {
		if err := c.publisher.publishAndWait(ctx, outcome.dlqRecord, &outcome.delivery); err != nil {
			c.logger.ErrorContext(ctx, "publish to DLQ failed", "topic", record.Topic, "partition", record.Partition, "offset", record.Offset, "error", err)
			return false
		}
		c.logger.ErrorContext(ctx, "command sent to DLQ", "topic", record.Topic, "partition", record.Partition, "offset", record.Offset, "error", headers{outcome.dlqRecord}.Get("dlq.error"))
	}

	outcome.done = true
	c.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", outcome.result)))

	return true
}

func (c *Consumer) process(ctx context.Context, record *kgo.Record) *commandOutcome {
	id, input, err := tripcommands.Decode(record.Value)
	reason := "invalid_command"
	result := "ok"
	if err == nil {
		commandCtx, cancel := context.WithTimeout(ctx, c.publisher.timeout)
		var duplicate bool
		duplicate, err = c.execute(commandCtx, input, id)
		cancel()
		reason = "processing_failed"
		if duplicate {
			result = "duplicate"
		}
	}
	if err != nil {
		return &commandOutcome{result: "dlq", dlqRecord: deadLetter(c.dlq, record, reason, err)}
	}

	return &commandOutcome{result: result}
}

func deadLetter(topic string, record *kgo.Record, reason string, cause error) *kgo.Record {
	original := append([]kgo.RecordHeader(nil), record.Headers...)
	message := &kgo.Record{Topic: topic, Key: record.Key, Value: record.Value, Headers: original}
	carrier := headers{message}
	carrier.Set("dlq.reason", reason)
	carrier.Set("dlq.error", cause.Error())
	carrier.Set("dlq.original_topic", record.Topic)
	carrier.Set("dlq.original_partition", strconv.FormatInt(int64(record.Partition), 10))
	carrier.Set("dlq.original_offset", strconv.FormatInt(record.Offset, 10))
	carrier.Set("dlq.occurred_at", time.Now().UTC().Format(time.RFC3339Nano))

	return message
}
