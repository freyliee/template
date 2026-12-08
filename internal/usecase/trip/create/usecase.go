package create

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/freyliee/template/internal/domain/trip"
	"github.com/freyliee/template/internal/model"
)

type Usecase struct {
	repository tripRepository
	tx         txManager
	clock      clock
	observer   observer
	logger     *slog.Logger
}

func New(repository tripRepository, tx txManager, clock clock, observer observer, logger *slog.Logger) *Usecase {
	return &Usecase{repository: repository, tx: tx, clock: clock, observer: observer, logger: logger}
}

func (u *Usecase) Execute(ctx context.Context, input model.CreateTripInput) (trip.Trip, error) {
	entity, _, err := u.execute(ctx, input, uuid.Nil, nil)
	return entity, err
}

type commandRepository interface {
	RegisterCommand(ctx context.Context, commandID, tripID uuid.UUID) (bool, error)
}

func (u *Usecase) ExecuteCommand(ctx context.Context, input model.CreateTripInput, commandID uuid.UUID, commands commandRepository) (bool, error) {
	if commandID == uuid.Nil {
		return false, &trip.ValidationError{Field: "command_id", Message: "must be a non-zero UUID"}
	}

	_, duplicate, err := u.execute(ctx, input, commandID, commands)

	return duplicate, err
}

func (u *Usecase) execute(ctx context.Context, input model.CreateTripInput, commandID uuid.UUID, commands commandRepository) (trip.Trip, bool, error) {
	entity, err := trip.New(uuid.New(), input, u.clock.Now())
	if err != nil {
		return trip.Trip{}, false, err
	}

	var duplicate bool
	err = u.tx.Do(ctx, func(ctx context.Context) error {
		if commands != nil {
			inserted, err := commands.RegisterCommand(ctx, commandID, entity.ID)
			if err != nil {
				return err
			}
			if !inserted {
				duplicate = true
				return nil
			}
		}

		if err := u.repository.CreateTrip(ctx, entity); err != nil {
			return fmt.Errorf("save trip: %w", err)
		}

		return u.repository.AddStatusHistory(ctx, entity.ID, nil, trip.StatusActive, "trip created")
	})
	if err != nil {
		return trip.Trip{}, false, fmt.Errorf("create trip: %w", err)
	}

	if duplicate {
		return trip.Trip{}, true, nil
	}

	u.observer.TripCreated(ctx)
	u.logger.InfoContext(ctx, "trip created", "trip_id", entity.ID)

	return entity, false, nil
}
