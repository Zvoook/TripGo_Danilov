package convert

import (
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
)

const requiredMessage = "must not be empty"

func ToGRPCTrip(trip tripdomain.Trip) *tripv1.Trip {
	return &tripv1.Trip{
		Id:             trip.ID.String(),
		UserId:         trip.UserID.String(),
		DriverId:       trip.DriverID.String(),
		StartPoint:     coordinates(trip.StartLatitude, trip.StartLongitude),
		EndPoint:       coordinates(trip.EndLatitude, trip.EndLongitude),
		Price:          trip.Price,
		Status:         toStatus(trip.Status),
		StartedAt:      timestamp(trip.StartedAt),
		FinishedAt:     timestampPtr(trip.FinishedAt),
		LastPositionAt: timestampPtr(trip.LastPositionAt),
	}
}

func ToDomainTrip(message *tripv1.Trip) (tripdomain.Trip, error) {
	if message == nil {
		return tripdomain.Trip{}, tripdomain.ValidationError{Field: "trip", Message: requiredMessage}
	}
	id, err := parseID("id", message.GetId())
	if err != nil {
		return tripdomain.Trip{}, err
	}
	userID, err := parseID("user_id", message.GetUserId())
	if err != nil {
		return tripdomain.Trip{}, err
	}
	driverID, err := parseID("driver_id", message.GetDriverId())
	if err != nil {
		return tripdomain.Trip{}, err
	}
	startLat, startLon, err := readCoordinates("start_point", message.GetStartPoint())
	if err != nil {
		return tripdomain.Trip{}, err
	}
	endLat, endLon, err := readCoordinates("end_point", message.GetEndPoint())
	if err != nil {
		return tripdomain.Trip{}, err
	}
	return tripdomain.Trip{
		ID:             id,
		UserID:         userID,
		DriverID:       driverID,
		StartLatitude:  startLat,
		StartLongitude: startLon,
		EndLatitude:    endLat,
		EndLongitude:   endLon,
		Price:          message.GetPrice(),
		Status:         fromStatus(message.GetStatus()),
		StartedAt:      timeOf(message.GetStartedAt()),
		FinishedAt:     timePtr(message.GetFinishedAt()),
		LastPositionAt: timePtr(message.GetLastPositionAt()),
	}, nil
}

func CreateInput(request *tripv1.CreateTripRequest) (tripdomain.CreateInput, error) {
	if request == nil {
		return tripdomain.CreateInput{}, tripdomain.ValidationError{Field: "request", Message: requiredMessage}
	}
	userID, err := parseID("user_id", request.GetUserId())
	if err != nil {
		return tripdomain.CreateInput{}, err
	}
	driverID, err := parseID("driver_id", request.GetDriverId())
	if err != nil {
		return tripdomain.CreateInput{}, err
	}
	startLat, startLon, err := readCoordinates("start_point", request.GetStartPoint())
	if err != nil {
		return tripdomain.CreateInput{}, err
	}
	endLat, endLon, err := readCoordinates("end_point", request.GetEndPoint())
	if err != nil {
		return tripdomain.CreateInput{}, err
	}
	return tripdomain.CreateInput{
		UserID:         userID,
		DriverID:       driverID,
		StartLatitude:  startLat,
		StartLongitude: startLon,
		EndLatitude:    endLat,
		EndLongitude:   endLon,
		Price:          request.GetPrice(),
	}, nil
}

func ToPosition(position tripdomain.Position) *tripv1.Position {
	return &tripv1.Position{
		Id:          position.ID,
		TripId:      position.TripID.String(),
		Coordinates: coordinates(position.Latitude, position.Longitude),
		RecordedAt:  timestamp(position.RecordedAt),
	}
}

func PositionFromAdd(request *tripv1.AddPositionRequest) (tripdomain.Position, error) {
	if request == nil {
		return tripdomain.Position{}, tripdomain.ValidationError{Field: "request", Message: requiredMessage}
	}
	tripID, err := parseID("trip_id", request.GetTripId())
	if err != nil {
		return tripdomain.Position{}, err
	}
	latitude, longitude, err := readCoordinates("coordinates", request.GetCoordinates())
	if err != nil {
		return tripdomain.Position{}, err
	}
	if err := request.GetRecordedAt().CheckValid(); err != nil {
		return tripdomain.Position{}, tripdomain.ValidationError{Field: "recorded_at", Message: err.Error()}
	}
	return tripdomain.Position{
		TripID:     tripID,
		Latitude:   latitude,
		Longitude:  longitude,
		RecordedAt: timeOf(request.GetRecordedAt()),
	}, nil
}

func ParseTripID(raw string) (uuid.UUID, error) {
	return parseID("trip_id", raw)
}

func timestamp(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}
	return timestamppb.New(value)
}

func timestampPtr(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}
	return timestamp(*value)
}

func timeOf(value *timestamppb.Timestamp) time.Time {
	if value == nil {
		return time.Time{}
	}
	return value.AsTime().UTC()
}

func timePtr(value *timestamppb.Timestamp) *time.Time {
	if value == nil || value.AsTime().IsZero() {
		return nil
	}
	converted := value.AsTime().UTC()
	return &converted
}

func coordinates(latitude, longitude float64) *tripv1.Coordinates {
	return &tripv1.Coordinates{Latitude: latitude, Longitude: longitude}
}

func readCoordinates(field string, value *tripv1.Coordinates) (float64, float64, error) {
	if value == nil {
		return 0, 0, tripdomain.ValidationError{Field: field, Message: requiredMessage}
	}
	return value.GetLatitude(), value.GetLongitude(), nil
}

func parseID(field, raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, tripdomain.ValidationError{Field: field, Message: "must be a UUID"}
	}
	return id, nil
}

func toStatus(status tripdomain.Status) tripv1.TripStatus {
	switch status {
	case tripdomain.StatusActive:
		return tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case tripdomain.StatusCompleted:
		return tripv1.TripStatus_TRIP_STATUS_COMPLETED
	default:
		return tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	}
}

func fromStatus(status tripv1.TripStatus) tripdomain.Status {
	switch status {
	case tripv1.TripStatus_TRIP_STATUS_ACTIVE:
		return tripdomain.StatusActive
	case tripv1.TripStatus_TRIP_STATUS_COMPLETED:
		return tripdomain.StatusCompleted
	default:
		return ""
	}
}
