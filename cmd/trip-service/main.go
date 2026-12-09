package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"

	config "github.com/Zvoook/TripGo_Danilov/internal/config"
	"github.com/Zvoook/TripGo_Danilov/internal/container"
)

func main() {
	if err := run(); err != nil {
		container.NewStartupLogger().Error("service failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	app, err := container.New(cfg, signalCtx)
	if err != nil {
		return fmt.Errorf("create app: %w", err)
	}
	app.Logger.InfoContext(signalCtx, "service starting", "http", cfg.HTTPAddr, "grpc", cfg.GRPCAddr)
	defer app.Logger.Info("service stopped")
	defer app.CloseConnection()
	defer app.CloseBroker()

	serverErr := make(chan error, 2)
	go func() {
		serverErr <- app.Server.ListenAndServe()
	}()
	go func() {
		serverErr <- app.ServeGRPC()
	}()
	consumerDone := make(chan struct{})
	go func() {
		defer close(consumerDone)
		app.RunCommands(signalCtx)
	}()

	var runErr error
	select {
	case err := <-serverErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, grpc.ErrServerStopped) {
			runErr = fmt.Errorf("serve: %w", err)
		}
	case <-signalCtx.Done():
	}

	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	shutdownErr := app.Server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, app.CloseServer())
	}
	shutdownErr = errors.Join(shutdownErr, app.ShutdownGRPC(shutdownCtx))
	select {
	case <-consumerDone:
	case <-shutdownCtx.Done():
		app.Logger.ErrorContext(shutdownCtx, "command consumer shutdown timed out")
		shutdownErr = errors.Join(shutdownErr, shutdownCtx.Err())
	}
	shutdownErr = errors.Join(shutdownErr, app.ShutdownPositions(shutdownCtx))
	if err := app.ShutdownTelemetry(shutdownCtx); err != nil {
		app.Logger.ErrorContext(shutdownCtx, "shutdown telemetry failed", "error", err)
	}
	return errors.Join(runErr, shutdownErr)
}
