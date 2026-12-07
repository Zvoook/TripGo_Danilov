package grpc

import (
	"context"
	"fmt"
	"log/slog"
	"net"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	tripdomain "github.com/Zvoook/TripGo_Danilov/internal/domain/trip"
	tripv1 "github.com/Zvoook/TripGo_Danilov/internal/generated/trip/v1"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/domainerror"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/intercept"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/convert"
	createhandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/create"
	finishhandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/finish"
	gethandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/get"
	addhandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/position/add"
	listhandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/position/list"
	watchhandler "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/watch"
)

type Server struct {
	tripv1.UnimplementedTripServiceServer
	server *grpc.Server
	listen net.Listener
	health *health.Server

	get    *gethandler.Handler
	create *createhandler.Handler
	finish *finishhandler.Handler
	add    *addhandler.Handler
	list   *listhandler.Handler
	watch  *watchhandler.Handler
}

func NewServer(
	addr string,
	logger *slog.Logger,
	meter metric.Meter,
	provider trace.TracerProvider,
	get *gethandler.Handler,
	create *createhandler.Handler,
	finish *finishhandler.Handler,
	add *addhandler.Handler,
	list *listhandler.Handler,
	watch *watchhandler.Handler,
) (*Server, error) {
	unaryMetrics, streamMetrics, err := intercept.Metrics(meter)
	if err != nil {
		return nil, err
	}
	if provider == nil {
		provider = tracenoop.NewTracerProvider()
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen grpc %s: %w", addr, err)
	}
	healthServer := health.NewServer()
	server := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler(
			otelgrpc.WithTracerProvider(provider),
			otelgrpc.WithMeterProvider(noop.NewMeterProvider()),
			otelgrpc.WithPropagators(propagation.TraceContext{}),
		)),
		grpc.ChainUnaryInterceptor(
			intercept.Recover(logger),
			intercept.Logging(logger),
			unaryMetrics,
		),
		grpc.ChainStreamInterceptor(
			intercept.RecoverStream(logger),
			intercept.LoggingStream(logger),
			streamMetrics,
		),
	)
	service := &Server{
		server: server,
		listen: listener,
		health: healthServer,
		get:    get,
		create: create,
		finish: finish,
		add:    add,
		list:   list,
		watch:  watch,
	}
	tripv1.RegisterTripServiceServer(server, service)
	healthpb.RegisterHealthServer(server, healthServer)
	healthServer.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	reflection.Register(server)
	return service, nil
}

func (s *Server) Serve() error {
	return s.server.Serve(s.listen)
}

// GracefulStop перестаёт принимать вызовы и дожидается текущих.
// По истечении ctx соединение обрывается.
func (s *Server) GracefulStop(ctx context.Context) error {
	s.health.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
	stopped := make(chan struct{})
	go func() {
		s.server.GracefulStop()
		close(stopped)
	}()
	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		s.server.Stop()
		return ctx.Err()
	}
}

func (s *Server) Addr() string {
	return s.listen.Addr().String()
}

func (s *Server) GetTrip(ctx context.Context, request *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return s.get.GetTrip(ctx, request)
}

func (s *Server) CreateTrip(ctx context.Context, request *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return s.create.CreateTrip(ctx, request)
}

func (s *Server) FinishTrip(ctx context.Context, request *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return s.finish.FinishTrip(ctx, request)
}

func (s *Server) AddPosition(ctx context.Context, request *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return s.add.AddPosition(ctx, request)
}

func (s *Server) ListPositions(ctx context.Context, request *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return s.list.ListPositions(ctx, request)
}

func (s *Server) WatchTripPositions(request *tripv1.WatchTripPositionsRequest, stream tripv1.TripService_WatchTripPositionsServer) error {
	if request == nil {
		return domainerror.ToGRPC(tripdomain.ValidationError{Field: "request", Message: "must not be empty"})
	}
	tripID, err := convert.ParseTripID(request.GetTripId())
	if err != nil {
		return domainerror.ToGRPC(err)
	}
	return s.watch.Watch(stream, tripID)
}
