package finish

import (
	"context"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/domainerror"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/convert"
)

type Handler struct {
	finisher tripFinisher
}

func NewHandler(finisher tripFinisher) *Handler {
	return &Handler{finisher: finisher}
}

func (h *Handler) FinishTrip(ctx context.Context, request *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	if request == nil {
		return nil, domainerror.ToGRPC(tripdomain.ValidationError{Field: "request", Message: "must not be empty"})
	}
	id, err := convert.ParseTripID(request.GetTripId())
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}
	trip, err := h.finisher.Finish(ctx, id)
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}
	return convert.ToGRPCTrip(trip), nil
}
