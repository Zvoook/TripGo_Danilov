//go:generate go tool mockgen -source=contract.go -destination=mocks_test.go -package=add_test -mock_names=positionSaver=MockPositionSaver

package add

import (
	"context"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

type positionSaver interface {
	Save(context.Context, tripdomain.Position) (tripdomain.Position, error)
}
