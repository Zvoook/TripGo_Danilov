package list

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/domainerror"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/convert"
)

type Handler struct {
	lister positionLister
}

func NewHandler(lister positionLister) *Handler {
	return &Handler{lister: lister}
}

func (h *Handler) ListPositions(ctx context.Context, request *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	if request == nil {
		return nil, domainerror.ToGRPC(tripdomain.ValidationError{Field: "request", Message: "must not be empty"})
	}
	if request.GetLimit() < 0 {
		return nil, domainerror.ToGRPC(tripdomain.ValidationError{Field: "limit", Message: "must be nonnegative"})
	}
	for field, stamp := range map[string]*timestamppb.Timestamp{"from": request.GetFrom(), "to": request.GetTo()} {
		if stamp != nil {
			if err := stamp.CheckValid(); err != nil {
				return nil, domainerror.ToGRPC(tripdomain.ValidationError{Field: field, Message: err.Error()})
			}
		}
	}
	tripID, err := convert.ParseTripID(request.GetTripId())
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}
	positions, err := h.lister.List(ctx, tripID)
	if err != nil {
		return nil, domainerror.ToGRPC(err)
	}
	from, to, hasFrom, hasTo := timeOf(request)
	filtered := filterPositions(positions, from, to, hasFrom, hasTo, request.GetLimit())
	response := &tripv1.ListPositionsResponse{Positions: make([]*tripv1.Position, 0, len(filtered))}
	for _, position := range filtered {
		response.Positions = append(response.Positions, convert.ToPosition(position))
	}
	return response, nil
}

func filterPositions(positions []tripdomain.Position, from, to time.Time, hasFrom, hasTo bool, limit int32) []tripdomain.Position {
	result := make([]tripdomain.Position, 0, len(positions))
	for _, position := range positions {
		if hasFrom && position.RecordedAt.Before(from) {
			continue
		}
		if hasTo && position.RecordedAt.After(to) {
			continue
		}
		result = append(result, position)
		if limit > 0 && len(result) >= int(limit) {
			break
		}
	}
	return result
}

func timeOf(request *tripv1.ListPositionsRequest) (time.Time, time.Time, bool, bool) {
	var from, to time.Time
	hasFrom := request.GetFrom() != nil
	hasTo := request.GetTo() != nil
	if hasFrom {
		from = request.GetFrom().AsTime()
	}
	if hasTo {
		to = request.GetTo().AsTime()
	}
	return from, to, hasFrom, hasTo
}
