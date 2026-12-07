package create_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/create"
)

func TestCreateTripSuccess(t *testing.T) {
	ctrl := gomock.NewController(t)
	creator := NewMockTripCreator(ctrl)
	created := tripdomain.Trip{
		ID:       uuid.MustParse("1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111"),
		UserID:   uuid.MustParse("5cb72c04-7650-45c9-a79b-bcdba0631e0c"),
		DriverID: uuid.MustParse("8860b315-ec86-42eb-a17c-7c163d721ff5"),
		Price:    1450,
		Status:   tripdomain.StatusActive,
	}
	creator.EXPECT().Create(gomock.Any(), tripdomain.CreateInput{
		UserID:         created.UserID,
		DriverID:       created.DriverID,
		StartLatitude:  59.93,
		StartLongitude: 30.31,
		EndLatitude:    59.92,
		EndLongitude:   30.36,
		Price:          1450,
	}).Return(created, nil)

	response, err := create.NewHandler(creator).CreateTrip(t.Context(), validCreate())
	if err != nil {
		t.Fatal(err)
	}
	if response.GetId() != created.ID.String() || response.GetStatus() != tripv1.TripStatus_TRIP_STATUS_ACTIVE {
		t.Fatalf("response = %+v", response)
	}
}

func TestCreateTripRejectsBadRequestWithoutUsecase(t *testing.T) {
	ctrl := gomock.NewController(t)
	handler := create.NewHandler(NewMockTripCreator(ctrl))
	for _, request := range []*tripv1.CreateTripRequest{nil, {UserId: "nope"}} {
		_, err := handler.CreateTrip(t.Context(), request)
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("code = %s, want invalid argument", status.Code(err))
		}
	}
}

func TestCreateTripMapsUsecaseErrors(t *testing.T) {
	assertUsecaseCode(t, func(creator *MockTripCreator, err error) error {
		creator.EXPECT().Create(gomock.Any(), gomock.Any()).Return(tripdomain.Trip{}, err)
		_, callErr := create.NewHandler(creator).CreateTrip(t.Context(), validCreate())
		return callErr
	})
}

func validCreate() *tripv1.CreateTripRequest {
	return &tripv1.CreateTripRequest{
		UserId:     "5cb72c04-7650-45c9-a79b-bcdba0631e0c",
		DriverId:   "8860b315-ec86-42eb-a17c-7c163d721ff5",
		StartPoint: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.31},
		EndPoint:   &tripv1.Coordinates{Latitude: 59.92, Longitude: 30.36},
		Price:      1450,
	}
}

func assertUsecaseCode(t *testing.T, call func(*MockTripCreator, error) error) {
	t.Helper()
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
			err := call(NewMockTripCreator(ctrl), tc.err)
			if status.Code(err) != tc.code {
				t.Fatalf("code = %s, want %s", status.Code(err), tc.code)
			}
		})
	}
}
