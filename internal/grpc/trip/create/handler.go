package create

import (
	"context"

	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/domainerror"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/convert"
)

type Handler struct {
	creator tripCreator
}

func NewHandler(creator tripCreator) *Handler {
	return &Handler{creator: creator}
}

func (h *Handler) CreateTrip(ctx context.Context, request *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	input, err := convert.CreateInput(request)
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}
	trip, err := h.creator.Create(ctx, input)
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}
	return convert.ToGRPCTrip(trip), nil
}
