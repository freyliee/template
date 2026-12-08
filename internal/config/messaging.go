package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

func loadMessaging(cfg *Config) error {
	cfg.GRPCAddr = envOr("GRPC_ADDR", ":9091")
	cfg.PushGRPCAddr = strings.TrimSpace(os.Getenv("PUSH_GRPC_ADDR"))
	for _, address := range strings.Split(os.Getenv("BROKER_BROKERS"), ",") {
		if address = strings.TrimSpace(address); address != "" {
			cfg.Brokers = append(cfg.Brokers, address)
		}
	}
	if len(cfg.Brokers) == 0 {
		return fmt.Errorf("BROKER_BROKERS is required")
	}

	cfg.TripEventsTopic = envOr("TRIP_EVENTS_TOPIC", "trip.events.v1")
	cfg.TripCommandsTopic = envOr("TRIP_COMMANDS_TOPIC", "trip.commands.v1")
	cfg.TripCommandsDLQTopic = envOr("TRIP_COMMANDS_DLQ_TOPIC", "trip.commands.v1.dlq")
	cfg.ConsumerGroup = envOr("CONSUMER_GROUP", "trip-service")
	if cfg.TripCommandsTopic == cfg.TripCommandsDLQTopic {
		return fmt.Errorf("command and DLQ topics must be different")
	}
	cfg.BrokerTimeout = 3 * time.Second
	if os.Getenv("BROKER_REQUEST_TIMEOUT") != "" {
		timeout, err := readDuration("BROKER_REQUEST_TIMEOUT")
		if err != nil {
			return err
		}
		cfg.BrokerTimeout = timeout
	}

	return nil
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}

	return fallback
}
