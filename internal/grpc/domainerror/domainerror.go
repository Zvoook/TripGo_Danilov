package domainerror

import (
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

func ToGRPC(err error) error {
	if err == nil {
		return nil
	}

	var validationErr tripdomain.ValidationError
	switch {
	case errors.Is(err, tripdomain.ErrTripNotFound):
		return status.Error(codes.NotFound, "trip not found")
	case errors.Is(err, tripdomain.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, "trip already completed")
	case errors.Is(err, tripdomain.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, "driver is busy")
	case errors.As(err, &validationErr),
		errors.Is(err, tripdomain.ErrInvalidRequest):
		return status.Error(codes.InvalidArgument, "invalid request")
	default:
		return internalError{cause: err}
	}
}

// Исходная ошибка остаётся для серверного лога, клиенту уходит безопасный статус.
type internalError struct{ cause error }

func (e internalError) Error() string { return e.cause.Error() }
func (e internalError) Unwrap() error { return e.cause }
func (e internalError) GRPCStatus() *status.Status {
	return status.New(codes.Internal, "internal error")
}
