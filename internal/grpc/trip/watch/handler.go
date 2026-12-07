package watch

import (
	"context"

	"github.com/google/uuid"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/domainerror"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/convert"
)

type tripGetter interface {
	Get(context.Context, uuid.UUID) (tripdomain.Trip, error)
}

type Stream interface {
	Context() context.Context
	Send(*tripv1.Position) error
}

type Handler struct {
	getter tripGetter
	hub    *Hub
}

func NewHandler(getter tripGetter, hub *Hub) *Handler {
	return &Handler{getter: getter, hub: hub}
}

func (h *Handler) Watch(stream Stream, tripID uuid.UUID) error {
	positions, done, cancel := h.hub.Subscribe(tripID)
	defer cancel()
	trip, err := h.getter.Get(stream.Context(), tripID)
	if err != nil {
		return domainerror.ToGRPC(err)
	}
	if trip.Status == tripdomain.StatusCompleted {
		return nil
	}
	for {
		select {
		case <-stream.Context().Done():
			return nil
		case <-done:
			return nil
		case position, ok := <-positions:
			if !ok {
				return nil
			}
			// Одновременно выполняется только один Send. Возврат из gRPC-хендлера
			// закрывает transport context и разблокирует зависшую отправку.
			sent := make(chan error, 1)
			go func() { sent <- stream.Send(convert.ToPosition(position)) }()
			select {
			case err := <-sent:
				if err != nil {
					return err
				}
			case <-done:
				return nil
			case <-stream.Context().Done():
				return nil
			}
		}
	}
}
