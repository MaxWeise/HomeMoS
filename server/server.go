package main

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

func main() {
	r := gin.Default()
	setupLogging()

	r.GET("/health-check", func(c *gin.Context) {
		log.Println("Server has been pinged")
		c.JSON(http.StatusOK, gin.H{
			"message": "server is alive and healthy",
		})
	})

	if err := r.Run(); err != nil {
		log.Fatalf("failed to run server: %v", err)
	}
}

func setupLogging() {
	// The function is mostly empty for now
	// Use this to configure logging for future requirements
	log.SetPrefix("[HMS] ")
}
