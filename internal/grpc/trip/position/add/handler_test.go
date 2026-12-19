package add_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/position/add"
)

func TestAddPositionSuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	saver := NewMockPositionSaver(ctrl)
	tripID := uuid.MustParse("1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111")
	recorded := time.Date(2026, 8, 24, 12, 5, 0, 0, time.UTC)
	saver.EXPECT().Save(gomock.Any(), tripdomain.Position{
		TripID: tripID, Latitude: 59.93, Longitude: 30.33, RecordedAt: recorded,
	}).Return(tripdomain.Position{
		ID: 4, TripID: tripID, Latitude: 59.93, Longitude: 30.33, RecordedAt: recorded,
	}, nil)

	response, err := add.NewHandler(saver).AddPosition(t.Context(), &tripv1.AddPositionRequest{
		TripId:      tripID.String(),
		Coordinates: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.33},
		RecordedAt:  timestamppb.New(recorded),
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.GetId() != 4 || response.GetTripId() != tripID.String() {
		t.Fatalf("response = %+v", response)
	}
}

func TestAddPositionRejectsBadRequest(t *testing.T) {
	ctrl := gomock.NewController(t)
	handler := add.NewHandler(NewMockPositionSaver(ctrl))
	_, err := handler.AddPosition(t.Context(), nil)
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s", status.Code(err))
	}
	_, err = handler.AddPosition(t.Context(), &tripv1.AddPositionRequest{TripId: "nope"})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %s", status.Code(err))
	}
}

func TestAddPositionMapsUsecaseErrors(t *testing.T) {
	request := &tripv1.AddPositionRequest{
		TripId:      "1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111",
		Coordinates: &tripv1.Coordinates{Latitude: 1, Longitude: 2},
		RecordedAt:  timestamppb.New(time.Date(2026, 8, 24, 12, 5, 0, 0, time.UTC)),
	}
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
			saver := NewMockPositionSaver(ctrl)
			saver.EXPECT().Save(gomock.Any(), gomock.Any()).Return(tripdomain.Position{}, tc.err)
			_, err := add.NewHandler(saver).AddPosition(t.Context(), request)
			if status.Code(err) != tc.code {
				t.Fatalf("code = %s, want %s", status.Code(err), tc.code)
			}
		})
	}
}

func TestAddPositionRejectsInvalidTimestamp(t *testing.T) {
	for _, stamp := range []*timestamppb.Timestamp{
		nil,
		{Seconds: 1, Nanos: -1},
		{Seconds: 1, Nanos: 1_000_000_000},
		{Seconds: 253402300800},
	} {
		t.Run(stamp.String(), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			handler := add.NewHandler(NewMockPositionSaver(ctrl))
			_, err := handler.AddPosition(t.Context(), &tripv1.AddPositionRequest{
				TripId:      "1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111",
				Coordinates: &tripv1.Coordinates{Latitude: 1, Longitude: 2},
				RecordedAt:  stamp,
			})
			if status.Code(err) != codes.InvalidArgument {
				t.Fatalf("code = %s", status.Code(err))
			}
		})
	}
}
