//go:generate go tool mockgen -source=handler.go -destination=handler_mock_test.go -package=tripcommands -mock_names=creator=MockCreator

package tripcommands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/kafka"
	"github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/command"
)

const (
	resultOK         = "ok"
	resultDuplicate  = "duplicate"
	resultDLQ        = "dlq"
	reasonValidation = "validation"
)

type creator interface {
	Execute(context.Context, uuid.UUID, tripdomain.CreateInput) (tripdomain.Trip, error)
}

type Outcome struct {
	Result string
	Reason string
	Cause  error
}

type Handler struct {
	commands creator
}

func NewHandler(commands creator) *Handler {
	return &Handler{commands: commands}
}

type commandBody struct {
	CommandID  string    `json:"command_id"`
	UserID     string    `json:"user_id"`
	DriverID   string    `json:"driver_id"`
	StartPoint *point    `json:"start_point"`
	EndPoint   *point    `json:"end_point"`
	Price      *int64    `json:"price"`
	IssuedAt   time.Time `json:"issued_at"`
}

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func (h *Handler) Handle(ctx context.Context, record kafka.Record) Outcome {
	body, err := decodeCommand(record.Value)
	if err != nil {
		return Outcome{Result: resultDLQ, Reason: "invalid_json", Cause: err}
	}
	commandID, err := uuid.Parse(body.CommandID)
	if err != nil {
		return Outcome{Result: resultDLQ, Reason: reasonValidation, Cause: tripdomain.ValidationError{Field: "command_id", Message: "must be a UUID"}}
	}
	if body.IssuedAt.IsZero() {
		return Outcome{Result: resultDLQ, Reason: reasonValidation, Cause: tripdomain.ValidationError{Field: "issued_at", Message: "must not be empty"}}
	}
	if body.StartPoint == nil || body.EndPoint == nil {
		return Outcome{Result: resultDLQ, Reason: reasonValidation, Cause: tripdomain.ValidationError{Field: "point", Message: "must not be empty"}}
	}
	if body.Price == nil || body.StartPoint.Latitude == nil || body.StartPoint.Longitude == nil ||
		body.EndPoint.Latitude == nil || body.EndPoint.Longitude == nil {
		return Outcome{Result: resultDLQ, Reason: reasonValidation, Cause: tripdomain.ErrInvalidRequest}
	}
	input := tripdomain.CreateInput{
		UserID:         parseOrNil(body.UserID),
		DriverID:       parseOrNil(body.DriverID),
		StartLatitude:  *body.StartPoint.Latitude,
		StartLongitude: *body.StartPoint.Longitude,
		EndLatitude:    *body.EndPoint.Latitude,
		EndLongitude:   *body.EndPoint.Longitude,
		Price:          *body.Price,
	}
	_, err = h.commands.Execute(ctx, commandID, input)
	if err == nil {
		return Outcome{Result: resultOK}
	}
	if errors.Is(err, command.ErrDuplicate) {
		return Outcome{Result: resultDuplicate}
	}
	return Outcome{Result: resultDLQ, Reason: reasonOf(err), Cause: err}
}

func decodeCommand(payload []byte) (commandBody, error) {
	if len(bytes.TrimSpace(payload)) == 0 {
		return commandBody{}, fmt.Errorf("empty command")
	}
	var body commandBody
	if err := json.Unmarshal(payload, &body); err != nil {
		return commandBody{}, fmt.Errorf("decode command: %w", err)
	}
	return body, nil
}

func parseOrNil(raw string) uuid.UUID {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil
	}
	return id
}

func reasonOf(err error) string {
	var validation tripdomain.ValidationError
	switch {
	case errors.As(err, &validation), errors.Is(err, tripdomain.ErrInvalidRequest):
		return reasonValidation
	case errors.Is(err, tripdomain.ErrDriverBusy):
		return "driver_busy"
	default:
		return "internal"
	}
}
