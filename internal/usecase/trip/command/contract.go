//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test -mock_names tripCreator=MockTripCreator,commandStore=MockCommandStore,txManager=MockTxManager

package command

import (
	"context"

	"github.com/google/uuid"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

type tripCreator interface {
	Create(context.Context, tripdomain.CreateInput) (tripdomain.Trip, error)
}

type commandStore interface {
	CommandExists(context.Context, uuid.UUID) (bool, error)
	SaveCommand(context.Context, uuid.UUID, uuid.UUID) (bool, error)
}

type txManager interface {
	Do(context.Context, func(context.Context) error) error
}
