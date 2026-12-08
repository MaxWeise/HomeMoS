package adapters

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"homemos/server/internal/domain/models"
)

// Unit tests for the web adapter: no port, no database. The routes are called
// through WebAdapter.Handler() with httptest, the service is replaced by
// fakeMeasurements.

// No TestMain here: postgres_integration_test.go already defines one under the
// integration build tag.
func init() { gin.SetMode(gin.TestMode) }

const historyPath = "/api/v1/rooms/wohnzimmer/measurements/history"

// fakeMeasurements implements ports.ReadMeasurements. It records the arguments
// of the last call and returns points and err.
type fakeMeasurements struct {
	points []models.HistoryPoint
	err    error

	calls  int
	room   string
	from   time.Time
	to     time.Time
	bucket time.Duration
}

func (f *fakeMeasurements) ReadRoomHistory(_ context.Context, room string, from, to time.Time, bucket time.Duration) ([]models.HistoryPoint, error) {
	f.calls++
	f.room, f.from, f.to, f.bucket = room, from, to, bucket
	return f.points, f.err
}

func newTestAdapter(t *testing.T, fake *fakeMeasurements) *WebAdapter {
	t.Helper()
	w, err := NewWebAdapter(":0", fake)
	if err != nil {
		t.Fatalf("NewWebAdapter: %v", err)
	}
	return w
}

// get sends a GET request to the adapter's router and returns the recorded response.
func get(t *testing.T, w *WebAdapter, path string, query url.Values) *httptest.ResponseRecorder {
	t.Helper()
	target := path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	rec := httptest.NewRecorder()
	w.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return v
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status: want %d, got %d (body %s)", want, rec.Code, rec.Body.String())
	}
}

func assertErrorCode(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	if got := decode[errorResponse](t, rec).Error.Code; got != want {
		t.Fatalf("error code: want %q, got %q", want, got)
	}
}

// --- constructor ---

func TestNewWebAdapter_NilMeasurements(t *testing.T) {
	if _, err := NewWebAdapter(":0", nil); err == nil {
		t.Fatal("want error for nil measurements, got nil")
	}
}

// --- health check ---

func TestHealthCheck(t *testing.T) {
	rec := get(t, newTestAdapter(t, &fakeMeasurements{}), "/health-check", nil)

	assertStatus(t, rec, http.StatusOK)
	if got := decode[map[string]string](t, rec)["message"]; got != "Server is healthy" {
		t.Fatalf("message: got %q", got)
	}
}

// --- room history: success ---

func TestGetRoomHistory_PassesArgumentsAndReturnsPoints(t *testing.T) {
	fake := &fakeMeasurements{points: []models.HistoryPoint{
		{Time: t0, Temperature: ptr(21.5), Humidity: ptr(45.0), Co2: ptr(612.5)},
		{Time: t0.Add(time.Hour), Temperature: nil, Humidity: ptr(46.0), Co2: nil},
	}}
	w := newTestAdapter(t, fake)

	rec := get(t, w, historyPath, url.Values{
		"from":   {"2026-12-01T13:00:00+01:00"}, // = t0, must arrive as UTC
		"to":     {"2026-12-01T14:00:00Z"},
		"bucket": {"1h"},
	})

	assertStatus(t, rec, http.StatusOK)

	if fake.calls != 1 {
		t.Fatalf("service calls: want 1, got %d", fake.calls)
	}
	if fake.room != "wohnzimmer" {
		t.Errorf("room: want %q, got %q", "wohnzimmer", fake.room)
	}
	if !fake.from.Equal(t0) || fake.from.Location() != time.UTC {
		t.Errorf("from: want %v in UTC, got %v", t0, fake.from)
	}
	if want := t0.Add(2 * time.Hour); !fake.to.Equal(want) || fake.to.Location() != time.UTC {
		t.Errorf("to: want %v in UTC, got %v", want, fake.to)
	}
	if fake.bucket != time.Hour {
		t.Errorf("bucket: want 1h, got %s", fake.bucket)
	}

	// Check the raw JSON: field names and null for missing values.
	got := decode[[]map[string]any](t, rec)
	if len(got) != 2 {
		t.Fatalf("points: want 2, got %d (%s)", len(got), rec.Body.String())
	}
	if got[0]["time"] != "2026-12-01T12:00:00Z" || got[0]["temperature"] != 21.5 ||
		got[0]["humidity"] != 45.0 || got[0]["co2"] != 612.5 {
		t.Errorf("point 0: got %v", got[0])
	}
	for _, field := range []string{"temperature", "co2"} {
		v, ok := got[1][field]
		if !ok || v != nil {
			t.Errorf("point 1 %s: want null, got %v (present=%v)", field, v, ok)
		}
	}
}

func TestGetRoomHistory_EmptyResultIsEmptyArray(t *testing.T) {
	for _, points := range [][]models.HistoryPoint{nil, {}} {
		rec := get(t, newTestAdapter(t, &fakeMeasurements{points: points}), historyPath, nil)

		assertStatus(t, rec, http.StatusOK)
		if body := strings.TrimSpace(rec.Body.String()); body != "[]" {
			t.Fatalf("body: want [], got %s", body)
		}
	}
}

func TestGetRoomHistory_Defaults(t *testing.T) {
	fake := &fakeMeasurements{}
	w := newTestAdapter(t, fake)

	before := time.Now().UTC()
	rec := get(t, w, historyPath, nil)
	after := time.Now().UTC()

	assertStatus(t, rec, http.StatusOK)
	if fake.to.Before(before) || fake.to.After(after) {
		t.Errorf("to: want now (between %v and %v), got %v", before, after, fake.to)
	}
	if got := fake.to.Sub(fake.from); got != defaultHistoryRange {
		t.Errorf("to - from: want %s, got %s", defaultHistoryRange, got)
	}
	if fake.bucket != defaultHistoryBucket {
		t.Errorf("bucket: want %s, got %s", defaultHistoryBucket, fake.bucket)
	}
}

func TestGetRoomHistory_DefaultFromIsRelativeToGivenTo(t *testing.T) {
	fake := &fakeMeasurements{}
	rec := get(t, newTestAdapter(t, fake), historyPath, url.Values{"to": {"2026-12-01T12:00:00Z"}})

	assertStatus(t, rec, http.StatusOK)
	if want := t0.Add(-defaultHistoryRange); !fake.from.Equal(want) {
		t.Fatalf("from: want %v, got %v", want, fake.from)
	}
}

func TestGetRoomHistory_MaxPointsAllowed(t *testing.T) {
	to := t0.Add(maxHistoryPoints * time.Second)
	rec := get(t, newTestAdapter(t, &fakeMeasurements{}), historyPath, url.Values{
		"from":   {t0.Format(time.RFC3339)},
		"to":     {to.Format(time.RFC3339)},
		"bucket": {"1s"},
	})

	assertStatus(t, rec, http.StatusOK)
}

// --- room history: invalid input ---

func TestGetRoomHistory_InvalidInput(t *testing.T) {
	from := t0.Format(time.RFC3339)
	to := t0.Add(time.Hour).Format(time.RFC3339)

	tests := []struct {
		name     string
		path     string
		query    url.Values
		wantCode string
	}{
		{"room only whitespace", "/api/v1/rooms/%20/measurements/history", nil, "invalid_room"},
		{"from not RFC 3339", historyPath, url.Values{"from": {"2026-12-01"}}, "invalid_query"},
		{"to not RFC 3339", historyPath, url.Values{"to": {"yesterday"}}, "invalid_query"},
		{"bucket not a duration", historyPath, url.Values{"bucket": {"15"}}, "invalid_query"},
		{"bucket below 1s", historyPath, url.Values{"bucket": {"500ms"}}, "invalid_query"},
		{"bucket negative", historyPath, url.Values{"bucket": {"-1h"}}, "invalid_query"},
		{"from equals to", historyPath, url.Values{"from": {from}, "to": {from}}, "invalid_query"},
		{"from after to", historyPath, url.Values{"from": {to}, "to": {from}}, "invalid_query"},
		{"too many points", historyPath, url.Values{
			"from":   {from},
			"to":     {t0.Add((maxHistoryPoints + 1) * time.Second).Format(time.RFC3339)},
			"bucket": {"1s"},
		}, "invalid_query"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeMeasurements{}
			rec := get(t, newTestAdapter(t, fake), tc.path, tc.query)

			assertStatus(t, rec, http.StatusBadRequest)
			assertErrorCode(t, rec, tc.wantCode)
			if fake.calls != 0 {
				t.Fatalf("service must not be called for invalid input, got %d calls", fake.calls)
			}
		})
	}
}

// --- room history: service error ---

func TestGetRoomHistory_ServiceErrorIsHidden(t *testing.T) {
	// writeInternalError logs via the default logger: capture it for this test.
	logger, logs := newBufferLogger(slog.LevelInfo)
	prev := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(prev) })

	const secret = "dial tcp 10.0.0.5:5432: connection refused"
	rec := get(t, newTestAdapter(t, &fakeMeasurements{err: errors.New(secret)}), historyPath, nil)

	assertStatus(t, rec, http.StatusInternalServerError)
	assertErrorCode(t, rec, "internal")
	if strings.Contains(rec.Body.String(), secret) {
		t.Errorf("response leaks internal error: %s", rec.Body.String())
	}
	if !strings.Contains(logs.String(), secret) {
		t.Errorf("internal error was not logged, logs: %s", logs.String())
	}
}
