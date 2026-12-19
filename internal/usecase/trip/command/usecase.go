package command

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

// ErrDuplicate значит, что command_id уже обработан. Это не ошибка доставки:
// поездку второй раз не создаём и сообщение не отправляем в DLQ.
var ErrDuplicate = errors.New("command already processed")

type Usecase struct {
	creator  tripCreator
	commands commandStore
	tx       txManager
	timeout  time.Duration
}

func New(creator tripCreator, commands commandStore, tx txManager, timeout time.Duration) *Usecase {
	return &Usecase{creator: creator, commands: commands, tx: tx, timeout: timeout}
}

func (u *Usecase) Execute(ctx context.Context, commandID uuid.UUID, input tripdomain.CreateInput) (tripdomain.Trip, error) {
	if commandID == uuid.Nil {
		return tripdomain.Trip{}, tripdomain.ValidationError{Field: "command_id", Message: "must not be empty"}
	}
	if err := input.Validate(); err != nil {
		return tripdomain.Trip{}, err
	}

	operationCtx, cancel := context.WithTimeout(ctx, u.timeout)
	defer cancel()

	var created tripdomain.Trip
	err := u.tx.Do(operationCtx, func(txCtx context.Context) error {
		// Сначала смотрим inbox. Иначе повтор упрётся в уникальный индекс
		// активного водителя и уедет в DLQ как будто это новая команда.
		exists, err := u.commands.CommandExists(txCtx, commandID)
		if err != nil {
			return err
		}
		if exists {
			return ErrDuplicate
		}

		created, err = u.creator.Create(txCtx, input)
		if err != nil {
			return err
		}
		inserted, err := u.commands.SaveCommand(txCtx, commandID, created.ID)
		if err != nil {
			return err
		}
		if !inserted {
			return ErrDuplicate
		}
		return nil
	})
	if err != nil {
		return tripdomain.Trip{}, err
	}
	return created, nil
}
