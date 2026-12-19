//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=finish_test -mock_names=tripFinisher=MockTripFinisher

package finish

import (
	"context"

	"github.com/google/uuid"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

type tripFinisher interface {
	Finish(context.Context, uuid.UUID) (tripdomain.Trip, error)
}
