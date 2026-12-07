package convert_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/convert"
)

func TestTripRoundTripKeepsFields(t *testing.T) {
	finished := time.Date(2026, 8, 24, 12, 18, 0, 0, time.UTC)
	last := finished.Add(-time.Minute)
	original := sampleTrip(finished, &last)

	message := convert.ToGRPCTrip(original)
	if message.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
		t.Fatalf("status = %s", message.GetStatus())
	}
	restored, err := convert.ToDomainTrip(message)
	if err != nil {
		t.Fatal(err)
	}
	if restored.ID != original.ID || restored.UserID != original.UserID || restored.DriverID != original.DriverID {
		t.Fatalf("ids = %+v", restored)
	}
	if restored.Price != original.Price || restored.Status != original.Status {
		t.Fatalf("price/status = %d %s", restored.Price, restored.Status)
	}
	if restored.StartLatitude != original.StartLatitude || restored.EndLongitude != original.EndLongitude {
		t.Fatalf("coordinates = %+v", restored)
	}
	if !restored.StartedAt.Equal(original.StartedAt) || !restored.FinishedAt.Equal(*original.FinishedAt) {
		t.Fatalf("times = %s %s", restored.StartedAt, restored.FinishedAt)
	}
	if restored.LastPositionAt == nil || !restored.LastPositionAt.Equal(last) {
		t.Fatalf("last position = %v", restored.LastPositionAt)
	}
}

func TestTripNilAndZeroTimesStayEmpty(t *testing.T) {
	original := sampleTrip(time.Time{}, nil)
	original.Status = tripdomain.StatusActive
	original.FinishedAt = nil
	original.StartedAt = time.Time{}
	message := convert.ToGRPCTrip(original)
	if message.GetStartedAt() != nil || message.GetFinishedAt() != nil || message.GetLastPositionAt() != nil {
		t.Fatalf("zero times leaked into proto: %+v", message)
	}
	if message.GetStatus() != tripv1.TripStatus_TRIP_STATUS_ACTIVE {
		t.Fatalf("status = %s", message.GetStatus())
	}

	// Нулевой timestamp в proto — это не «время задано».
	message.StartedAt = timestamppb.New(time.Time{})
	message.FinishedAt = timestamppb.New(time.Time{})
	restored, err := convert.ToDomainTrip(message)
	if err != nil {
		t.Fatal(err)
	}
	if !restored.StartedAt.IsZero() {
		t.Fatalf("started_at = %s, want zero", restored.StartedAt)
	}
	if restored.FinishedAt != nil || restored.LastPositionAt != nil {
		t.Fatalf("optional times = %v %v", restored.FinishedAt, restored.LastPositionAt)
	}
}

func TestToDomainTripRejectsEmptyMessage(t *testing.T) {
	if _, err := convert.ToDomainTrip(nil); err == nil {
		t.Fatal("nil trip was accepted")
	}
	if _, err := convert.ToDomainTrip(&tripv1.Trip{Id: "not-a-uuid"}); err == nil {
		t.Fatal("bad id was accepted")
	}
}

func TestCreateInputAndPosition(t *testing.T) {
	recorded := time.Date(2026, 8, 24, 12, 5, 0, 0, time.UTC)
	request := &tripv1.CreateTripRequest{
		UserId:     "5cb72c04-7650-45c9-a79b-bcdba0631e0c",
		DriverId:   "8860b315-ec86-42eb-a17c-7c163d721ff5",
		StartPoint: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.31},
		EndPoint:   &tripv1.Coordinates{Latitude: 59.92, Longitude: 30.36},
		Price:      1450,
	}
	input, err := convert.CreateInput(request)
	if err != nil {
		t.Fatal(err)
	}
	if input.Price != 1450 || input.UserID == uuid.Nil || input.StartLatitude != 59.93 {
		t.Fatalf("input = %+v", input)
	}
	if _, err := convert.CreateInput(nil); err == nil {
		t.Fatal("nil create request was accepted")
	}
	request.StartPoint = nil
	if _, err := convert.CreateInput(request); err == nil {
		t.Fatal("missing start point was accepted")
	}

	added, err := convert.PositionFromAdd(&tripv1.AddPositionRequest{
		TripId:      "1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111",
		Coordinates: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.33},
		RecordedAt:  timestamppb.New(recorded),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !added.RecordedAt.Equal(recorded) || added.Latitude != 59.93 {
		t.Fatalf("position = %+v", added)
	}
	message := convert.ToPosition(tripdomain.Position{
		ID: 7, TripID: added.TripID, Latitude: 59.93, Longitude: 30.33, RecordedAt: time.Time{},
	})
	if message.GetId() != 7 || message.GetRecordedAt() != nil {
		t.Fatalf("proto position = %+v", message)
	}
	if _, err := convert.PositionFromAdd(nil); err == nil {
		t.Fatal("nil add request was accepted")
	}
	if _, err := convert.ParseTripID("nope"); err == nil {
		t.Fatal("bad trip id was accepted")
	}
}

func TestUnknownStatusBecomesUnspecified(t *testing.T) {
	trip := sampleTrip(time.Now().UTC(), nil)
	trip.Status = "weird"
	if convert.ToGRPCTrip(trip).GetStatus() != tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED {
		t.Fatal("unknown status was not unspecified")
	}
	restored, err := convert.ToDomainTrip(&tripv1.Trip{
		Id:         trip.ID.String(),
		UserId:     trip.UserID.String(),
		DriverId:   trip.DriverID.String(),
		StartPoint: &tripv1.Coordinates{},
		EndPoint:   &tripv1.Coordinates{},
		Status:     tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED,
	})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Status != "" {
		t.Fatalf("status = %q", restored.Status)
	}
}

func sampleTrip(started time.Time, last *time.Time) tripdomain.Trip {
	finished := started.Add(18 * time.Minute)
	return tripdomain.Trip{
		ID:             uuid.MustParse("1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111"),
		UserID:         uuid.MustParse("5cb72c04-7650-45c9-a79b-bcdba0631e0c"),
		DriverID:       uuid.MustParse("8860b315-ec86-42eb-a17c-7c163d721ff5"),
		StartLatitude:  59.9398,
		StartLongitude: 30.3146,
		EndLatitude:    59.9290,
		EndLongitude:   30.3626,
		Price:          1450,
		Status:         tripdomain.StatusCompleted,
		StartedAt:      started,
		FinishedAt:     &finished,
		LastPositionAt: last,
	}
}
