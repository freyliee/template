package create

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/freyliee/template/internal/domain/trip"
	"github.com/freyliee/template/internal/model"
)

type Usecase struct {
	repository tripRepository
	commands   commandRepository
	tx         txManager
	clock      clock
	observer   observer
	logger     *slog.Logger
}

func New(repository tripRepository, commands commandRepository, tx txManager, clock clock, observer observer, logger *slog.Logger) *Usecase {
	return &Usecase{repository: repository, commands: commands, tx: tx, clock: clock, observer: observer, logger: logger}
}

func (u *Usecase) Execute(ctx context.Context, input model.CreateTripInput) (trip.Trip, error) {
	entity, _, err := u.execute(ctx, input, uuid.Nil)
	return entity, err
}

func (u *Usecase) ExecuteCommand(ctx context.Context, input model.CreateTripInput, commandID uuid.UUID) (bool, error) {
	if commandID == uuid.Nil {
		return false, &trip.ValidationError{Field: "command_id", Message: "must be a non-zero UUID"}
	}

	if u.commands == nil {
		return false, errors.New("command repository is required")
	}

	_, duplicate, err := u.execute(ctx, input, commandID)

	return duplicate, err
}

func (u *Usecase) execute(ctx context.Context, input model.CreateTripInput, commandID uuid.UUID) (trip.Trip, bool, error) {
	entity, err := trip.New(uuid.New(), input, u.clock.Now())
	if err != nil {
		return trip.Trip{}, false, err
	}

	var duplicate bool
	err = u.tx.Do(ctx, func(ctx context.Context) error {
		if commandID != uuid.Nil {
			inserted, err := u.commands.RegisterCommand(ctx, commandID, entity.ID)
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
