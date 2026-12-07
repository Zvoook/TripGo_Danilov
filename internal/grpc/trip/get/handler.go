package get

import (
	"context"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/domainerror"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/convert"
)

type Handler struct {
	getter tripGetter
}

func NewHandler(getter tripGetter) *Handler {
	return &Handler{getter: getter}
}

func (h *Handler) GetTrip(
	ctx context.Context,
	req *tripv1.GetTripRequest,
) (*tripv1.Trip, error) {
	if req == nil {
		return nil, domainerror.ToGRPC(tripdomain.ValidationError{Field: "request", Message: "must not be empty"})
	}
	id, err := convert.ParseTripID(req.GetTripId())
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}

	trip, err := h.getter.Get(ctx, id)
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}

	return convert.ToGRPCTrip(trip), nil
}
