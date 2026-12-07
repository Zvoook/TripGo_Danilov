package get_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	get "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/get"
)

func TestGetTripInvalidID(t *testing.T) {
	ctrl := gomock.NewController(t)
	getter := NewMockTripGetter(ctrl)
	handler := get.NewHandler(getter)

	result, err := handler.GetTrip(
		context.Background(),
		&tripv1.GetTripRequest{
			TripId: "invalid-uuid",
		},
	)

	if got := status.Code(err); got != codes.InvalidArgument {
		t.Fatalf("got code %v, want %v", got, codes.InvalidArgument)
	}
	if result != nil {
		t.Fatalf("got response %v, want nil", result)
	}
}

func TestGetTripErrTripNotFound(t *testing.T) {
	ctrl := gomock.NewController(t)
	getter := NewMockTripGetter(ctrl)
	handler := get.NewHandler(getter)

	tripID := "123e4567-e89b-12d3-a456-426614174000"
	getter.EXPECT().
		Get(gomock.Any(), gomock.Any()).
		Return(trip.Trip{}, trip.ErrTripNotFound)

	result, err := handler.GetTrip(
		t.Context(),
		&tripv1.GetTripRequest{TripId: tripID},
	)

	if got := status.Code(err); got != codes.NotFound {
		t.Fatalf("got code %v, want %v", got, codes.NotFound)
	}
	if result != nil {
		t.Fatalf("got response %v, want nil", result)
	}
}

func TestGetTripSuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	getter := NewMockTripGetter(ctrl)
	last := time.Date(2026, 8, 24, 12, 10, 0, 0, time.UTC)
	tripID := uuid.MustParse("123e4567-e89b-12d3-a456-426614174000")
	getter.EXPECT().Get(gomock.Any(), tripID).Return(trip.Trip{
		ID: tripID, Status: trip.StatusActive, Price: 500, LastPositionAt: &last,
	}, nil)

	result, err := get.NewHandler(getter).GetTrip(t.Context(), &tripv1.GetTripRequest{TripId: tripID.String()})
	if err != nil {
		t.Fatal(err)
	}
	if result.GetPrice() != 500 || result.GetStatus() != tripv1.TripStatus_TRIP_STATUS_ACTIVE {
		t.Fatalf("result = %+v", result)
	}
	if result.GetLastPositionAt() == nil || !result.GetLastPositionAt().AsTime().Equal(last) {
		t.Fatalf("last_position_at = %v", result.GetLastPositionAt())
	}
}

func TestGetTripNilRequest(t *testing.T) {
	ctrl := gomock.NewController(t)
	_, err := get.NewHandler(NewMockTripGetter(ctrl)).GetTrip(t.Context(), nil)
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got code %v, want %v", status.Code(err), codes.InvalidArgument)
	}
}

func TestGetTripMapsUsecaseErrors(t *testing.T) {
	request := &tripv1.GetTripRequest{TripId: "123e4567-e89b-12d3-a456-426614174000"}
	cases := []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "completed", err: trip.ErrTripCompleted, code: codes.FailedPrecondition},
		{name: "driver busy", err: trip.ErrDriverBusy, code: codes.AlreadyExists},
		{name: "internal", err: errors.New("database unavailable"), code: codes.Internal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			getter := NewMockTripGetter(ctrl)
			getter.EXPECT().Get(gomock.Any(), gomock.Any()).Return(trip.Trip{}, tc.err)
			_, err := get.NewHandler(getter).GetTrip(t.Context(), request)
			if status.Code(err) != tc.code {
				t.Fatalf("got code %v, want %v", status.Code(err), tc.code)
			}
		})
	}
}
