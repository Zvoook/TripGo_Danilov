package trip

import (
	"time"

	"github.com/google/uuid"
)

type StaleTrip struct {
	ID             uuid.UUID
	DriverID       uuid.UUID
	LastActivityAt time.Time
}

// StaleCursor хранит ключ последней строки, прочитанной на текущем тике.
type StaleCursor struct {
	LastActivityAt time.Time
	ID             uuid.UUID
}
