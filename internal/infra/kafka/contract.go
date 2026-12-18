//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package kafka
package kafka

import (
	"context"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
)

type recordProducer interface {
	TryProduce(context.Context, *kgo.Record, func(*kgo.Record, error))
}

type groupLagReader interface {
	Lag(context.Context, ...string) (kadm.DescribedGroupLags, error)
}
