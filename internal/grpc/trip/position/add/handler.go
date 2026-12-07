package add

import (
	"context"

	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/domainerror"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/convert"
)

type Handler struct {
	saver positionSaver
}

func NewHandler(saver positionSaver) *Handler {
	return &Handler{saver: saver}
}

func (h *Handler) AddPosition(ctx context.Context, request *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	position, err := convert.PositionFromAdd(request)
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}
	saved, err := h.saver.Save(ctx, position)
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}
	return convert.ToPosition(saved), nil
}
