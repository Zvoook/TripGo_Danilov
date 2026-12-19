package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/Zvoook/TripGo_Danilov/internal/config"
	"github.com/Zvoook/TripGo_Danilov/internal/consumer/tripcommands"
	"github.com/Zvoook/TripGo_Danilov/internal/gateway/push"
	generated "github.com/Zvoook/TripGo_Danilov/internal/generated"
	grpcserver "github.com/Zvoook/TripGo_Danilov/internal/grpc"
	grpccreate "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/create"
	grpcfinish "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/finish"
	grpcget "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/get"
	grpcadd "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/position/add"
	grpclist "github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/position/list"
	"github.com/Zvoook/TripGo_Danilov/internal/grpc/trip/watch"
	httptransport "github.com/Zvoook/TripGo_Danilov/internal/http"
	"github.com/Zvoook/TripGo_Danilov/internal/http/domainerror"
	"github.com/Zvoook/TripGo_Danilov/internal/http/middleware"
	httpcreate "github.com/Zvoook/TripGo_Danilov/internal/http/trip/create"
	httpfinish "github.com/Zvoook/TripGo_Danilov/internal/http/trip/finish"
	httpget "github.com/Zvoook/TripGo_Danilov/internal/http/trip/get"
	httplist "github.com/Zvoook/TripGo_Danilov/internal/http/trip/position/list"
	httpsave "github.com/Zvoook/TripGo_Danilov/internal/http/trip/position/save"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/kafka"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/postgres"
	"github.com/Zvoook/TripGo_Danilov/internal/infra/telemetry"
	"github.com/Zvoook/TripGo_Danilov/internal/repository/trip"
	commanduc "github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/command"
	create "github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/create"
	finish "github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/finish"
	get "github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/get"
	list "github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/position/list"
	save "github.com/Zvoook/TripGo_Danilov/internal/usecase/trip/position/save"
	"github.com/Zvoook/TripGo_Danilov/internal/worker/positions"
)

type App struct {
	Logger            *slog.Logger
	Server            *http.Server
	grpcServer        *grpcserver.Server
	commands          *tripcommands.Service
	pool              *pgxpool.Pool
	positionService   *positions.Service
	pushClient        *push.Client
	producer          *kafka.Producer
	group             *kafka.Group
	positionsHub      *watch.Hub
	shutdownTelemetry func(context.Context) error
}

// NewStartupLogger нужен для ошибок, которые могут произойти до сборки App.
func NewStartupLogger() *slog.Logger {
	return telemetry.NewLogger("info", os.Stdout)
}

func (a *App) ShutdownTelemetry(ctx context.Context) error {
	return a.shutdownTelemetry(ctx)
}

func New(cfg config.Config, signalCtx context.Context) (*App, error) {
	logger := telemetry.NewLogger(cfg.Loglevel, os.Stdout)

	provider, err := telemetry.NewTracerProvider(signalCtx)
	if err != nil {
		return nil, err
	}

	meterProvider, err := telemetry.NewMeterProvider(signalCtx)
	if err != nil {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(signalCtx), cfg.ShutdownTimeout)
		defer cancel()
		return nil, errors.Join(err, provider.Shutdown(shutdownCtx))
	}
	shutdown := func(ctx context.Context) error {
		return errors.Join(provider.Shutdown(ctx), meterProvider.Shutdown(ctx))
	}
	app, err := newApp(cfg, signalCtx, logger, provider, meterProvider, shutdown)
	if err != nil {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(signalCtx), cfg.ShutdownTimeout)
		defer cancel()
		return nil, errors.Join(err, shutdown(shutdownCtx))
	}
	return app, nil
}

func newApp(
	cfg config.Config, ctx context.Context, logger *slog.Logger, provider trace.TracerProvider,
	meterProvider *sdkmetric.MeterProvider, shutdown func(context.Context) error,
) (*App, error) {
	var cleanup []func()
	ready := false
	defer func() {
		if !ready {
			for i := len(cleanup) - 1; i >= 0; i-- {
				cleanup[i]()
			}
		}
	}()
	meter := meterProvider.Meter("trip-service")
	router := chi.NewRouter()
	httpMetrics, err := middleware.Metrics(router, meter)
	if err != nil {
		return nil, err
	}
	created, err := newTripEvent(meter, logger, "tripgo.trips.created", "trip created")
	if err != nil {
		return nil, err
	}
	completed, err := newTripEvent(meter, logger, "tripgo.trips.completed", "trip completed")
	if err != nil {
		return nil, err
	}
	dbTracer, err := postgres.NewQueryTracer(provider, meter)
	if err != nil {
		return nil, err
	}
	pool, err := postgres.NewPool(ctx, cfg, dbTracer)
	if err != nil {
		return nil, fmt.Errorf("postgres connection: %w", err)
	}

	cleanup = append(cleanup, pool.Close)
	logger.InfoContext(ctx, "postgres connected")
	repository := trip.NewRepository(pool, cfg.DatabaseQueryTimeout)
	if err := observeActiveTrips(meter, repository.CountActive); err != nil {
		return nil, err
	}

	transactions := postgres.NewTxManager(pool, cfg.DatabaseQueryTimeout, logger)

	getUC := get.New(repository, cfg.OperationTimeout)
	createUC := create.New(repository, transactions, cfg.OperationTimeout)
	finishUC := finish.New(repository, transactions, cfg.OperationTimeout)
	saveUC := save.New(repository, transactions, cfg.OperationTimeout)
	listUC := list.New(repository, cfg.OperationTimeout)

	positionsHub := watch.NewHub(16)
	producer, err := kafka.NewProducer(
		cfg.BrokerBrokers, cfg.TripEventsTopic, cfg.BrokerTimeout, logger, meter, provider,
	)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, producer.Close)
	createObserved := observedCreate{run: createUC.Create, event: created}
	finishObserved := observedFinish{
		run:       finishUC.Finish,
		event:     completed,
		publish:   producer.PublishTripCompleted,
		closeTrip: positionsHub.CloseTrip,
	}
	getHandler := httpget.NewHandler(getUC)
	createHandler := httpcreate.NewHandler(createObserved)
	finishHandler := httpfinish.NewHandler(finishObserved)

	pushClient, err := push.New(cfg.PushGRPCAddr, cfg.PushRequestTimeout, meter, provider)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, func() { _ = pushClient.Close() })
	saved, err := meter.Int64Counter("tripgo.positions.saved")
	if err != nil {
		return nil, err
	}
	positionService, err := positions.Start(
		context.WithoutCancel(ctx),
		positions.Settings{
			CheckInterval:  cfg.PositionCheckInterval,
			StaleAfter:     cfg.PositionStaleAfter,
			RequestTimeout: cfg.PushRequestTimeout,
			Workers:        int(cfg.PositionWorkers),
			QueueSize:      int(cfg.PositionQueueSize),
			ScanBatchSize:  int(cfg.PositionScanBatchSize),
		},
		repository,
		pushClient,
		logger,
		meter,
		provider.Tracer("trip-service"),
	)
	if err != nil {
		return nil, fmt.Errorf("start position workers: %w", err)
	}
	cleanup = append(cleanup, func() {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
		defer cancel()
		_ = positionService.Shutdown(stopCtx)
	})
	saveObserved := observedSave{
		run:     saveUC.Save,
		cancel:  positionService.Cancel,
		saved:   saved,
		publish: positionsHub.Publish,
	}
	saveHandler := httpsave.NewHandler(saveObserved)
	listHandler := httplist.NewHandler(listUC)

	handler := httptransport.NewHandler(
		pool,
		cfg.DatabaseQueryTimeout,
		getHandler,
		createHandler,
		finishHandler,
		saveHandler,
		listHandler,
	)

	router.Use(middleware.Recover(logger))
	router.Use(middleware.Tracing(provider))
	router.Use(middleware.Logging(logger))
	router.Use(httpMetrics)
	apiHandler := generated.HandlerWithOptions(
		handler,
		generated.ChiServerOptions{
			BaseRouter:       router,
			ErrorHandlerFunc: domainerror.HandleParameterError,
		},
	)

	commandUC := commanduc.New(createUC, repository, transactions, cfg.OperationTimeout)
	group, err := kafka.NewGroup(cfg.BrokerBrokers, cfg.ConsumerGroup, cfg.TripCommandsTopic, cfg.BrokerTimeout)
	if err != nil {
		return nil, err
	}
	cleanup = append(cleanup, group.Close)
	if _, err := meter.Int64ObservableGauge("tripgo.consumer.lag", metric.WithUnit("{message}"),
		metric.WithInt64Callback(func(ctx context.Context, observer metric.Int64Observer) error {
			lag, err := group.Lag(ctx)
			if err != nil {
				return err
			}
			observer.Observe(lag)
			return nil
		})); err != nil {
		return nil, err
	}
	commandService, err := tripcommands.NewService(
		group, producer, tripcommands.NewHandler(observedCommand{run: commandUC.Execute, event: created}), cfg.TripCommandsDLQTopic, logger, meter, provider, cfg.ShutdownTimeout,
	)
	if err != nil {
		return nil, err
	}
	grpcServer, err := grpcserver.NewServer(
		cfg.GRPCAddr, logger, meter, provider,
		grpcget.NewHandler(getUC),
		grpccreate.NewHandler(createObserved),
		grpcfinish.NewHandler(finishObserved),
		grpcadd.NewHandler(saveObserved),
		grpclist.NewHandler(listUC),
		watch.NewHandler(getUC, positionsHub),
	)
	if err != nil {
		return nil, err
	}

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           apiHandler,
		ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
		ReadTimeout:       cfg.HTTPReadTimeout,
		WriteTimeout:      cfg.HTTPWriteTimeout,
		IdleTimeout:       cfg.HTTPIdleTimeout,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	ready = true
	return &App{
		Logger:            logger,
		Server:            server,
		grpcServer:        grpcServer,
		commands:          commandService,
		pool:              pool,
		positionService:   positionService,
		pushClient:        pushClient,
		producer:          producer,
		group:             group,
		positionsHub:      positionsHub,
		shutdownTelemetry: shutdown,
	}, nil
}

func (a *App) ServeGRPC() error {
	return a.grpcServer.Serve()
}

func (a *App) RunCommands(ctx context.Context) {
	a.commands.Run(ctx)
}

func (a *App) ShutdownGRPC(ctx context.Context) error {
	a.positionsHub.Close()
	return a.grpcServer.GracefulStop(ctx)
}

func (a *App) CloseBroker() {
	a.group.Close()
	a.producer.Close()
}

func (a *App) ShutdownPositions(ctx context.Context) error {
	defer func() { _ = a.pushClient.Close() }()
	return a.positionService.Shutdown(ctx)
}

func (a *App) CloseConnection() {
	a.pool.Close()
}

func (a *App) CloseServer() error {
	return a.Server.Close()
}
