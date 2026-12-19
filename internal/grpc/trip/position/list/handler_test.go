package list_test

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
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/position/list"
)

func TestListPositionsFiltersAfterUsecase(t *testing.T) {
	ctrl := gomock.NewController(t)
	lister := NewMockPositionLister(ctrl)
	tripID := uuid.MustParse("1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111")
	start := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	points := []tripdomain.Position{
		{ID: 1, TripID: tripID, RecordedAt: start},
		{ID: 2, TripID: tripID, RecordedAt: start.Add(time.Minute)},
		{ID: 3, TripID: tripID, RecordedAt: start.Add(2 * time.Minute)},
	}
	lister.EXPECT().List(gomock.Any(), tripID).Return(points, nil).Times(3)
	handler := list.NewHandler(lister)

	all, err := handler.ListPositions(t.Context(), &tripv1.ListPositionsRequest{TripId: tripID.String()})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.GetPositions()) != 3 {
		t.Fatalf("limit 0 returned %d positions", len(all.GetPositions()))
	}

	window, err := handler.ListPositions(t.Context(), &tripv1.ListPositionsRequest{
		TripId: tripID.String(),
		From:   timestamppb.New(start.Add(time.Minute)),
		To:     timestamppb.New(start.Add(time.Minute)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(window.GetPositions()) != 1 || window.GetPositions()[0].GetId() != 2 {
		t.Fatalf("window = %+v", window.GetPositions())
	}

	limited, err := handler.ListPositions(t.Context(), &tripv1.ListPositionsRequest{TripId: tripID.String(), Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited.GetPositions()) != 1 || limited.GetPositions()[0].GetId() != 1 {
		t.Fatalf("limited = %+v", limited.GetPositions())
	}
}

func TestListPositionsRejectsBadRequest(t *testing.T) {
	ctrl := gomock.NewController(t)
	handler := list.NewHandler(NewMockPositionLister(ctrl))
	for _, request := range []*tripv1.ListPositionsRequest{nil, {TripId: "nope"}, {TripId: "1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111", Limit: -1}} {
		_, err := handler.ListPositions(t.Context(), request)
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("code = %s for %+v", status.Code(err), request)
		}
	}
}

func TestListPositionsMapsUsecaseErrors(t *testing.T) {
	request := &tripv1.ListPositionsRequest{TripId: "1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111"}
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
			lister := NewMockPositionLister(ctrl)
			lister.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, tc.err)
			_, err := list.NewHandler(lister).ListPositions(t.Context(), request)
			if status.Code(err) != tc.code {
				t.Fatalf("code = %s, want %s", status.Code(err), tc.code)
			}
		})
	}
}

func TestListPositionsRejectsInvalidTimeFilters(t *testing.T) {
	for _, field := range []string{"from", "to"} {
		t.Run(field, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			handler := list.NewHandler(NewMockPositionLister(ctrl))
			request := &tripv1.ListPositionsRequest{TripId: uuid.NewString()}
			invalid := &timestamppb.Timestamp{Seconds: 1, Nanos: -1}
			if field == "from" {
				request.From = invalid
			} else {
				request.To = invalid
			}
			_, err := handler.ListPositions(t.Context(), request)
			if status.Code(err) != codes.InvalidArgument {
				t.Fatalf("code = %s", status.Code(err))
			}
		})
	}
}
