package domainerror

import (
	"errors"
	"fmt"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
)

func TestToGRPCWrappedError(t *testing.T) {
	cases := []struct {
		name            string
		error           error
		expectedCode    codes.Code
		expectedMessage string
	}{
		{
			name:            "wrapped trip not found",
			error:           fmt.Errorf("some context: %w", tripdomain.ErrTripNotFound),
			expectedCode:    codes.NotFound,
			expectedMessage: "trip not found",
		},
		{
			name:            "wrapped trip completed",
			error:           fmt.Errorf("some context: %w", tripdomain.ErrTripCompleted),
			expectedCode:    codes.FailedPrecondition,
			expectedMessage: "trip already completed",
		},
		{
			name:            "wrapped driver busy",
			error:           fmt.Errorf("some context: %w", tripdomain.ErrDriverBusy),
			expectedCode:    codes.AlreadyExists,
			expectedMessage: "driver is busy",
		},
		{
			name:            "wrapped invalid request",
			error:           fmt.Errorf("some context: %w", tripdomain.ErrInvalidRequest),
			expectedCode:    codes.InvalidArgument,
			expectedMessage: "invalid request",
		},
		{
			name:            "wrapped validation error",
			error:           fmt.Errorf("some context: %w", tripdomain.ValidationError{Field: "field", Message: "message"}),
			expectedCode:    codes.InvalidArgument,
			expectedMessage: "invalid request",
		},
		{
			name:            "wrapped unknown error",
			error:           fmt.Errorf("some context: %w", errors.New("unknown error")),
			expectedCode:    codes.Internal,
			expectedMessage: "internal error",
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			grpcErr := ToGRPC(tt.error)
			st, ok := status.FromError(grpcErr)
			if !ok {
				t.Fatalf("expected a gRPC status error, got: %v", grpcErr)
			}

			if st.Code() != tt.expectedCode {
				t.Errorf("expected code %v, got %v", tt.expectedCode, st.Code())
			}

			if st.Message() != tt.expectedMessage {
				t.Errorf("expected message %q, got %q", tt.expectedMessage, st.Message())
			}
		})
	}
}

func TestToGRPCNil(t *testing.T) {
	if got := ToGRPC(nil); got != nil {
		t.Errorf("expected nil, got %v", got)
	}
}

func TestInternalErrorKeepsCauseForLog(t *testing.T) {
	cause := errors.New("database password must stay private")
	err := ToGRPC(cause)
	if !errors.Is(err, cause) {
		t.Fatal("original error lost")
	}
	if status.Convert(err).Message() != "internal error" {
		t.Fatal("internal details leaked to client")
	}
}
