package finish_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/finish"
)

func TestFinishTripSuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	finisher := NewMockTripFinisher(ctrl)
	id := uuid.MustParse("1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111")
	finished := time.Date(2026, 8, 24, 12, 18, 0, 0, time.UTC)
	finisher.EXPECT().Finish(gomock.Any(), id).Return(tripdomain.Trip{
		ID: id, Status: tripdomain.StatusCompleted, FinishedAt: &finished, Price: 1450,
	}, nil)

	response, err := finish.NewHandler(finisher).FinishTrip(t.Context(), &tripv1.FinishTripRequest{TripId: id.String()})
	if err != nil {
		t.Fatal(err)
	}
	if response.GetId() != id.String() || response.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
		t.Fatalf("response = %+v", response)
	}
	if response.GetFinishedAt() == nil {
		t.Fatal("finished_at is empty")
	}
}

func TestFinishTripRejectsBadID(t *testing.T) {
	ctrl := gomock.NewController(t)
	handler := finish.NewHandler(NewMockTripFinisher(ctrl))
	for _, request := range []*tripv1.FinishTripRequest{nil, {TripId: "nope"}} {
		_, err := handler.FinishTrip(t.Context(), request)
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("code = %s", status.Code(err))
		}
	}
}

func TestFinishTripMapsUsecaseErrors(t *testing.T) {
	id := "1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111"
	cases := []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "not found", err: tripdomain.ErrTripNotFound, code: codes.NotFound},
		{name: "completed", err: tripdomain.ErrTripCompleted, code: codes.FailedPrecondition},
		{name: "driver busy", err: tripdomain.ErrDriverBusy, code: codes.AlreadyExists},
		{name: "internal", err: errors.New("database unavailable"), code: codes.Internal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			finisher := NewMockTripFinisher(ctrl)
			finisher.EXPECT().Finish(gomock.Any(), gomock.Any()).Return(tripdomain.Trip{}, tc.err)
			_, err := finish.NewHandler(finisher).FinishTrip(t.Context(), &tripv1.FinishTripRequest{TripId: id})
			if status.Code(err) != tc.code {
				t.Fatalf("code = %s, want %s", status.Code(err), tc.code)
			}
		})
	}
}
