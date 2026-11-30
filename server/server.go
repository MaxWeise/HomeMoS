package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/gin-gonic/gin"
	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	// MQTT Broker for IoT Devices
	mq := mqtt.New(nil)
	_ = mq.AddHook(new(auth.AllowHook), nil)
	_ = mq.AddHook(new(LogHook), nil)
	_ = mq.AddListener(listeners.NewTCP(listeners.Config{ID: "tcp", Address: ":1883"}))
	go func() { _ = mq.Serve() }()

	// HTTP-Server for Web and Mobile
	r := gin.Default()
	setupLogging()

	r.GET("/health-check", func(c *gin.Context) {
		log.Println("Server has been pinged")
		c.JSON(http.StatusOK, gin.H{
			"message": "server is alive and healthy",
		})
	})

	srv := &http.Server{Addr: ":8080", Handler: r}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	// shutdown
	<-ctx.Done() // auf Strg+C warten
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	_ = mq.Close()
}

func setupLogging() {
	// The function is mostly empty for now
	// Use this to configure logging for future requirements
	log.SetPrefix("[HMS] ")
}
