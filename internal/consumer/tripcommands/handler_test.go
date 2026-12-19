package tripcommands

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/kafka"
	"github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/command"
)

const (
	latitudeField  = "latitude"
	longitudeField = "longitude"
)

func TestHandleCommandResults(t *testing.T) {
	cases := []struct {
		name           string
		err            error
		result, reason string
	}{
		{"created", nil, resultOK, ""},
		{"duplicate", command.ErrDuplicate, resultDuplicate, ""},
		{"busy", tripdomain.ErrDriverBusy, resultDLQ, "driver_busy"},
		{"internal", errors.New("database unavailable"), resultDLQ, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			creator := NewMockCreator(gomock.NewController(t))
			id := uuid.New()
			creator.EXPECT().Execute(gomock.Any(), id, gomock.Any()).Return(tripdomain.Trip{}, tc.err)
			got := NewHandler(creator).Handle(t.Context(), kafka.Record{Value: commandPayload(t, id, 0)})
			if got.Result != tc.result || got.Reason != tc.reason {
				t.Fatalf("outcome = %+v", got)
			}
		})
	}
}

func TestHandleRejectsMissingAndNullFields(t *testing.T) {
	for _, field := range []string{"price", "start_point", "end_point", latitudeField, longitudeField, "issued_at"} {
		for _, null := range []bool{false, true} {
			t.Run(field+map[bool]string{false: " missing", true: " null"}[null], func(t *testing.T) {
				var body map[string]any
				if err := json.Unmarshal(commandPayload(t, uuid.New(), 0), &body); err != nil {
					t.Fatal(err)
				}
				fields := body
				if field == latitudeField || field == longitudeField {
					fields = body["start_point"].(map[string]any)
				}
				if null {
					fields[field] = nil
				} else {
					delete(fields, field)
				}
				payload, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				h := NewHandler(NewMockCreator(gomock.NewController(t)))
				if got := h.Handle(t.Context(), kafka.Record{Value: payload}); got.Result != resultDLQ {
					t.Fatalf("outcome = %+v", got)
				}
			})
		}
	}
}

func TestHandleRejectsInvalidJSONAndID(t *testing.T) {
	h := NewHandler(NewMockCreator(gomock.NewController(t)))
	for _, payload := range []string{"", "{", "null", `{"command_id":"nope"}`} {
		if got := h.Handle(t.Context(), kafka.Record{Value: []byte(payload)}); got.Result != resultDLQ {
			t.Fatalf("outcome = %+v", got)
		}
	}
}

func commandPayload(t *testing.T, id uuid.UUID, price int64) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"command_id": id.String(), "user_id": uuid.NewString(), "driver_id": uuid.NewString(),
		"start_point": map[string]float64{latitudeField: 0, longitudeField: 0},
		"end_point":   map[string]float64{latitudeField: 1, longitudeField: 2},
		"price":       price, "issued_at": "2026-08-24T12:00:00Z", "note": "ignored",
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}
