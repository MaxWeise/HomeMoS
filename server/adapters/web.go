package adapters

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"homemos/server/internal/domain/models"
	"homemos/server/internal/domain/ports"
)

// --- Define the Web Adapter ---

// WebAdapter is the HTTP server for web and mobile clients. It owns the
// router, registers all routes and controls the server's lifecycle.
type WebAdapter struct {
	srv *http.Server
}

// NewWebAdapter builds the router with all routes. The server listens on
// addr (e.g. ":8080") once Start is called.
func NewWebAdapter(addr string, measurements ports.ReadMeasurements) (*WebAdapter, error) {
	if measurements == nil {
		return nil, errors.New("web adapter: measurements must not be nil")
	}

	d := NewDefaultHandler()
	m := NewMeasurementHandler(measurements)

	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())

	router.GET("/health-check", d.CheckHealth)

	v1 := router.Group("/api/v1")
	v1.GET("/rooms/:room/measurements/history", m.GetRoomHistory)

	return &WebAdapter{srv: &http.Server{Addr: addr, Handler: router}}, nil
}

// Start runs the server in the background. The returned channel receives an
// error if the server stops for any reason other than Shutdown.
func (w *WebAdapter) Start() <-chan error {
	errCh := make(chan error, 1)
	go func() {
		if err := w.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	return errCh
}

// Shutdown stops the server gracefully, waiting for open requests until ctx expires.
func (w *WebAdapter) Shutdown(ctx context.Context) error {
	return w.srv.Shutdown(ctx)
}

// Handler returns the router, e.g. to test the routes with httptest
// without opening a port.
func (w *WebAdapter) Handler() http.Handler {
	return w.srv.Handler
}

// --- Default Handler ---

// DefaultHandler handles the health check and other functions that do not
// require domain logic.
type DefaultHandler struct{}

func NewDefaultHandler() *DefaultHandler { return &DefaultHandler{} }

func (d *DefaultHandler) CheckHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"message": "Server is healthy"})
}

// --- Measurement Handler ---

const (
	defaultHistoryRange  = 24 * time.Hour
	defaultHistoryBucket = 15 * time.Minute
	// maxHistoryPoints caps the number of buckets per request, so that a
	// request like bucket=1s over a whole year cannot overload the database.
	maxHistoryPoints = 10_000
)

// MeasurementHandler serves the measurements of rooms over HTTP.
type MeasurementHandler struct {
	svc ports.ReadMeasurements
}

func NewMeasurementHandler(svc ports.ReadMeasurements) *MeasurementHandler {
	return &MeasurementHandler{svc: svc}
}

// GetRoomHistory returns the averaged measurements of a room per time bucket.
//
//	GET /api/v1/rooms/:room/measurements/history?from=<RFC3339>&to=<RFC3339>&bucket=<duration>
//
// All query parameters are optional: to defaults to now, from to 24h before
// to, and bucket to 15m. The range is half-open: [from, to).
func (h *MeasurementHandler) GetRoomHistory(c *gin.Context) {
	room := strings.TrimSpace(c.Param("room"))
	if room == "" {
		writeError(c, http.StatusBadRequest, "invalid_room", "room must not be empty")
		return
	}

	q, err := parseHistoryQuery(c, time.Now().UTC())
	if err != nil {
		writeError(c, http.StatusBadRequest, "invalid_query", err.Error())
		return
	}

	points, err := h.svc.ReadRoomHistory(c.Request.Context(), room, q.from, q.to, q.bucket)
	if err != nil {
		writeInternalError(c, err)
		return
	}

	c.JSON(http.StatusOK, toHistoryResponse(points))
}

type historyQuery struct {
	from, to time.Time
	bucket   time.Duration
}

// parseHistoryQuery reads from, to and bucket from the query string and fills
// in defaults relative to now.
func parseHistoryQuery(c *gin.Context, now time.Time) (historyQuery, error) {
	q := historyQuery{to: now, bucket: defaultHistoryBucket}

	var err error
	if v := c.Query("to"); v != "" {
		if q.to, err = time.Parse(time.RFC3339, v); err != nil {
			return q, fmt.Errorf("to must be an RFC 3339 timestamp, got %q", v)
		}
	}

	q.from = q.to.Add(-defaultHistoryRange)
	if v := c.Query("from"); v != "" {
		if q.from, err = time.Parse(time.RFC3339, v); err != nil {
			return q, fmt.Errorf("from must be an RFC 3339 timestamp, got %q", v)
		}
	}

	if v := c.Query("bucket"); v != "" {
		if q.bucket, err = time.ParseDuration(v); err != nil {
			return q, fmt.Errorf("bucket must be a duration like 15m or 1h, got %q", v)
		}
	}

	q.from, q.to = q.from.UTC(), q.to.UTC()
	return q, q.validate()
}

func (q historyQuery) validate() error {
	if q.bucket < time.Second {
		return fmt.Errorf("bucket must be at least 1s, got %s", q.bucket)
	}
	if !q.from.Before(q.to) {
		return fmt.Errorf("from must be before to")
	}
	if n := q.to.Sub(q.from) / q.bucket; n > maxHistoryPoints {
		return fmt.Errorf("range/bucket yields %d points, at most %d are allowed", n, maxHistoryPoints)
	}
	return nil
}

// historyPointResponse is the JSON form of models.HistoryPoint. It decouples
// the API format from the domain model. A null value means the bucket held
// no value for that quantity.
type historyPointResponse struct {
	Time        time.Time `json:"time"`
	Temperature *float64  `json:"temperature"`
	Humidity    *float64  `json:"humidity"`
	Co2         *float64  `json:"co2"`
}

func toHistoryResponse(points []models.HistoryPoint) []historyPointResponse {
	out := make([]historyPointResponse, 0, len(points))
	for _, p := range points {
		out = append(out, historyPointResponse{
			Time:        p.Time.UTC(),
			Temperature: p.Temperature,
			Humidity:    p.Humidity,
			Co2:         p.Co2,
		})
	}
	return out
}

// --- Error Responses ---

// errorResponse is the uniform JSON shape of every API error:
//
//	{"error": {"code": "invalid_query", "message": "..."}}
type errorResponse struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, errorResponse{Error: errorBody{Code: code, Message: message}})
}

// writeInternalError logs err and answers with a generic 500, so that no
// internal details (SQL, hostnames, ...) reach the client.
func writeInternalError(c *gin.Context, err error) {
	slog.ErrorContext(c.Request.Context(), "request failed",
		"method", c.Request.Method,
		"path", c.FullPath(),
		"err", err,
	)
	writeError(c, http.StatusInternalServerError, "internal", "internal server error")
}
