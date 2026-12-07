package adapters

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"homemos/server/internal/domain/models"
)

// Unit tests: no database, no Docker. Run with `go test ./adapters/`.

func TestValidateHistoryArgs(t *testing.T) {
	tests := []struct {
		name     string
		from, to time.Time
		bucket   time.Duration
		wantErr  bool
	}{
		{"valid", t0, t0.Add(time.Hour), time.Hour, false},
		{"bucket zero", t0, t0.Add(time.Hour), 0, true},
		{"bucket negative", t0, t0.Add(time.Hour), -time.Minute, true},
		{"bucket below 1µs", t0, t0.Add(time.Hour), 500 * time.Nanosecond, true},
		{"from equals to", t0, t0, time.Hour, true},
		{"from after to", t0.Add(time.Hour), t0, time.Hour, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateHistoryArgs(tc.from, tc.to, tc.bucket)
			if (err != nil) != tc.wantErr {
				t.Fatalf("wantErr=%v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestToInterval(t *testing.T) {
	tests := []struct {
		bucket time.Duration
		want   int64
	}{
		{time.Minute, 60_000_000},
		{time.Hour, 3_600_000_000},
		{24 * time.Hour, 86_400_000_000},
		{time.Microsecond, 1},
	}
	for _, tc := range tests {
		t.Run(tc.bucket.String(), func(t *testing.T) {
			got := toInterval(tc.bucket)
			if got.Microseconds != tc.want || got.Days != 0 || got.Months != 0 || !got.Valid {
				t.Fatalf("got %+v, want Microseconds=%d Days=0 Months=0 Valid=true", got, tc.want)
			}
		})
	}
}

func sampleMeasurement() models.Measurement {
	return models.Measurement{
		Device_id:   "esp32-test-01",
		Room:        "wohnzimmer",
		Measured_at: t0,
		Received_at: t0.Add(2 * time.Second),
		Temperature: ptr(21.3),
		Humidity:    ptr(45.2),
		Co2:         ptr(612),
	}
}

func TestInsertArgs_AllValues(t *testing.T) {
	m := sampleMeasurement()
	args := insertArgs(m)

	if len(args) != 7 {
		t.Fatalf("want 7 args, got %d", len(args))
	}
	if args[0] != "esp32-test-01" || args[1] != "wohnzimmer" {
		t.Errorf("device/room: got %v / %v", args[0], args[1])
	}
	if got, ok := args[2].(time.Time); !ok || !got.Equal(t0) {
		t.Errorf("measured_at: got %v", args[2])
	}
	if got, ok := args[3].(time.Time); !ok || !got.Equal(t0.Add(2*time.Second)) {
		t.Errorf("received_at: got %v", args[3])
	}
	if got := args[4].(*float64); *got != 21.3 {
		t.Errorf("temperature: got %v", *got)
	}
	if got := args[5].(*float64); *got != 45.2 {
		t.Errorf("humidity: got %v", *got)
	}
	if got := args[6].(*int); *got != 612 {
		t.Errorf("co2: got %v", *got)
	}
}

func TestInsertArgs_ZeroReceivedAt(t *testing.T) {
	m := sampleMeasurement()
	m.Received_at = time.Time{}

	if args := insertArgs(m); args[3] != nil {
		t.Fatalf("received_at: want nil so the DB sets now(), got %v", args[3])
	}
}

func TestInsertArgs_NilValues(t *testing.T) {
	m := sampleMeasurement()
	m.Humidity = nil
	m.Co2 = nil
	args := insertArgs(m)

	if got, ok := args[5].(*float64); !ok || got != nil {
		t.Errorf("humidity: want typed nil *float64, got %#v", args[5])
	}
	if got, ok := args[6].(*int); !ok || got != nil {
		t.Errorf("co2: want typed nil *int, got %#v", args[6])
	}
}

func TestLogIfDuplicate(t *testing.T) {
	tests := []struct {
		name    string
		level   slog.Level
		tag     string
		wantLog bool
	}{
		{"duplicate logged at debug", slog.LevelDebug, "INSERT 0 0", true},
		{"duplicate silenced at info", slog.LevelInfo, "INSERT 0 0", false},
		{"no duplicate", slog.LevelDebug, "INSERT 0 1", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logger, buf := newBufferLogger(tc.level)
			p := &PostgresAdapter{logger: logger}

			p.logIfDuplicate(context.Background(), pgconn.NewCommandTag(tc.tag), sampleMeasurement())

			out := buf.String()
			if !tc.wantLog {
				if out != "" {
					t.Fatalf("want no log output, got %q", out)
				}
				return
			}
			for _, want := range []string{"duplicate measurement ignored", "device_id=esp32-test-01", "measured_at="} {
				if !strings.Contains(out, want) {
					t.Errorf("log output %q does not contain %q", out, want)
				}
			}
		})
	}
}

func TestOrDiscard(t *testing.T) {
	if orDiscard(nil) == nil {
		t.Error("nil logger: want a discard logger, got nil")
	}
	own := slog.Default()
	if orDiscard(own) != own {
		t.Error("own logger: want the same logger back")
	}
}

func TestReadRoomHistory_InvalidArgsWithoutPool(t *testing.T) {
	// No pool: if validation did not run first, this would panic.
	p := &PostgresAdapter{}
	ctx := context.Background()

	if _, err := p.ReadRoomHistory(ctx, "wohnzimmer", t0, t0.Add(time.Hour), 0); err == nil {
		t.Error("bucket=0: want error")
	}
	if _, err := p.ReadRoomHistory(ctx, "wohnzimmer", t0.Add(time.Hour), t0, time.Hour); err == nil {
		t.Error("from > to: want error")
	}
}
