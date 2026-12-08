package main

import (
	"context"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"time"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"

	"homemos/server/adapters"
	"homemos/server/internal/domain/services"
	"homemos/server/internal/logging"
)

const (
	httpAddr = ":8080"
	mqttAddr = ":1883"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// Init Repos
	// e.g. postgres://user:pass@localhost:5433/homemos?sslmode=disable
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is not set")
	}

	initCtx, cancelInit := context.WithTimeout(ctx, 10*time.Second)
	measurementStore, err := adapters.NewPostgresAdapter(initCtx, dsn, logger)
	cancelInit()
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer measurementStore.Close()

	// Service Setup
	measurementService := services.NewMeasurementService(measurementStore)

	// HTTP Server for Web and Mobile
	web, err := adapters.NewWebAdapter(httpAddr, measurementService)
	if err != nil {
		log.Fatalf("create web adapter: %v", err)
	}
	webErr := web.Start()

	// TODO: Move message broker to seperate adapter file
	// MQTT Broker for IoT Devices
	mq := mqtt.New(nil)
	_ = mq.AddHook(new(auth.AllowHook), nil)
	_ = mq.AddHook(new(logging.LogHook), nil)
	if err := mq.AddListener(listeners.NewTCP(listeners.Config{ID: "tcp", Address: mqttAddr})); err != nil {
		log.Fatalf("add mqtt listener: %v", err)
	}
	go func() {
		if err := mq.Serve(); err != nil {
			logger.Error("mqtt broker stopped", "err", err)
		}
	}()

	// Shutdown: wait for Ctrl+C or a failing HTTP server
	select {
	case <-ctx.Done():
	case err := <-webErr:
		logger.Error("http server stopped", "err", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := web.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown", "err", err)
	}
	_ = mq.Close()
}
