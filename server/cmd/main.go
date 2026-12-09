package main

import (
	"context"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"homemos/server/adapters"
	"homemos/server/internal/domain/services"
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
	measurementService := services.NewMeasurementService(measurementStore, measurementStore)

	// Inbound Adapters: each one only gets the ports it needs.
	web, err := adapters.NewWebAdapter(httpAddr, measurementService)
	if err != nil {
		log.Fatalf("create web adapter: %v", err)
	}
	mq, err := adapters.NewMQTTAdapter(mqttAddr, measurementService, logger)
	if err != nil {
		log.Fatalf("create mqtt adapter: %v", err)
	}

	// Runs all adapters concurrently until Ctrl+C. A failing adapter is
	// logged and restarted without affecting the others.
	adapters.RunAll(ctx, logger, web, mq)
}
