package main

import (
	"context"
	"homemos/server/adapters"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	WebAdapter, err := adapters.NewWebApi()
	if err != nil {
		log.Fatal(err)
	}

	go func() {
		if err := WebAdapter.Srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	// MQTT Broker for IoT Devices
	mq := mqtt.New(nil)
	_ = mq.AddHook(new(auth.AllowHook), nil)
	_ = mq.AddHook(new(LogHook), nil)
	_ = mq.AddListener(listeners.NewTCP(listeners.Config{ID: "tcp", Address: ":1883"}))
	go func() { _ = mq.Serve() }()

	// shutdown
	<-ctx.Done() // auf Strg+C warten
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	_ = mq.Close()
}
