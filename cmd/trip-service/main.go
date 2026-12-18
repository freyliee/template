package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"

	"github.com/freyliee/template/internal/config"
	"github.com/freyliee/template/internal/container"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx := context.Background()

	app, err := container.New(ctx, cfg)
	if err != nil {
		return fmt.Errorf("initialize application: %w", err)
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.GRPCAddr)
	if err != nil {
		return errors.Join(fmt.Errorf("listen gRPC: %w", err), app.Close(ctx))
	}
	app.Start(ctx)

	signalCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	failures := make(chan error, 2)

	go func() {
		app.Logger.InfoContext(ctx, "service started", "address", cfg.HTTPAddr)
		failures <- app.Server.ListenAndServe()
	}()

	go func() {
		app.Logger.InfoContext(ctx, "gRPC service started", "address", cfg.GRPCAddr)
		failures <- app.GRPC.Serve(listener)
	}()

	var result error

	select {
	case <-signalCtx.Done():
		stop()
	case err := <-failures:
		if !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, grpc.ErrServerStopped) {
			result = err
		}
	}

	shutdownCtx, cancel := context.WithTimeout(ctx, cfg.ShutdownTimeout)
	defer cancel()

	watchdog := time.AfterFunc(cfg.ShutdownTimeout, func() { app.Logger.ErrorContext(ctx, "shutdown timeout exceeded"); os.Exit(1) })
	defer watchdog.Stop()

	app.Logger.InfoContext(ctx, "service stopping")

	app.GRPCHealth.Shutdown()
	grpcDone := make(chan struct{})
	go func() {
		defer close(grpcDone)
		app.GRPC.GracefulStop()
	}()

	if err := app.Server.Shutdown(shutdownCtx); err != nil {
		result = errors.Join(result, err, app.Server.Close())
	}

	select {
	case <-grpcDone:
	case <-shutdownCtx.Done():
		app.GRPC.Stop()
		result = errors.Join(result, shutdownCtx.Err())
	}

	result = errors.Join(result, app.Close(shutdownCtx))
	app.Logger.InfoContext(ctx, "service stopped")

	return result
}
