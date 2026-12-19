//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=list_test -mock_names=positionLister=MockPositionLister

package list

import (
	"context"

	"github.com/google/uuid"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

type positionLister interface {
	List(context.Context, uuid.UUID) ([]tripdomain.Position, error)
}
