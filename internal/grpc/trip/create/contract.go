//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=create_test -mock_names=tripCreator=MockTripCreator

package create

import (
	"context"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

type tripCreator interface {
	Create(context.Context, tripdomain.CreateInput) (tripdomain.Trip, error)
}
