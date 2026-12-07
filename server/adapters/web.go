package adapters

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
)

type WebApi struct {
	Srv *http.Server
}

// TODO: Implemente constructor
func NewWebApi() (*WebApi, error) {
	// HTTP-Server for Web and Mobile
	r := gin.Default()
	log.SetPrefix("[HMS] ")

	srv := &http.Server{Addr: ":8080", Handler: r}
	return &WebApi{Srv: srv}, nil
}

func (w *WebApi) RegisterEndpoints() {
	w.Srv.Handler.GET("/health-check", func(c *gin.Context) {
		log.Println("Server has been pinged")
		c.JSON(http.StatusOK, gin.H{
			"message": "server is alive and healthy",
		})
	})

	// NOTE: Construct endpoint like this:
	/*
		r.METHOD("/endpoint", service.FunctionToCall)
	*/
}

// TODO: Start the router asynchronously
func Start() {}
