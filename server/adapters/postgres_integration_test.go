//go:build integration

package adapters

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"homemos/server/internal/domain/models"
	"homemos/server/internal/ports"
)

// Integration tests against a real TimescaleDB in a container.
// Run with: go test -tags=integration ./adapters/ -count=1

const timescaleImage = "timescale/timescaledb:2.26.1-pg18"

var testAdapter *PostgresAdapter

func TestMain(m *testing.M) {
	os.Exit(runWithDatabase(m))
}

func runWithDatabase(m *testing.M) int {
	ctx := context.Background()

	container, err := postgres.Run(ctx, timescaleImage,
		postgres.WithDatabase("homemos_test"),
		postgres.WithUsername("homemos_test"),
		postgres.WithPassword("homemos_test"),
		postgres.BasicWaitStrategies(),
	)
	defer func() {
		if err := testcontainers.TerminateContainer(container); err != nil {
			log.Printf("terminate container: %v", err)
		}
	}()
	if err != nil {
		log.Printf("start container: %v", err)
		return 1
	}

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		log.Printf("connection string: %v", err)
		return 1
	}

	if err := migrate(dsn); err != nil {
		log.Printf("migrate: %v", err)
		return 1
	}

	testAdapter, err = NewPostgresAdapter(ctx, dsn, nil)
	if err != nil {
		log.Printf("create adapter: %v", err)
		return 1
	}
	defer testAdapter.Close()

	return m.Run()
}

// migrate applies the real goose migrations (Up only).
func migrate(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.Up(db, "../migrations")
}

// --- helpers for this file only ---

func reset(t *testing.T) {
	t.Helper()
	if _, err := testAdapter.pool.Exec(context.Background(), "TRUNCATE measurements"); err != nil {
		t.Fatalf("truncate: %v", err)
	}
}

func countRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := testAdapter.pool.QueryRow(context.Background(), "SELECT count(*) FROM measurements").Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func fetchRow(t *testing.T, deviceID string, measuredAt time.Time) models.Measurement {
	t.Helper()
	var m models.Measurement
	err := testAdapter.pool.QueryRow(context.Background(), `
		SELECT device_id, room, measured_at, received_at, temperature, humidity, co2
		FROM measurements WHERE device_id = $1 AND measured_at = $2`,
		deviceID, measuredAt,
	).Scan(&m.Device_id, &m.Room, &m.Measured_at, &m.Received_at, &m.Temperature, &m.Humidity, &m.Co2)
	if err != nil {
		t.Fatalf("fetch row %s@%s: %v", deviceID, measuredAt, err)
	}
	return m
}

func mustSave(t *testing.T, m models.Measurement) {
	t.Helper()
	if err := testAdapter.Save(context.Background(), m); err != nil {
		t.Fatalf("save %s@%s: %v", m.Device_id, m.Measured_at, err)
	}
}

// --- Save ---

func TestIntegrationSave_AllValues(t *testing.T) {
	reset(t)
	m := sampleMeasurement()
	mustSave(t, m)

	got := fetchRow(t, m.Device_id, m.Measured_at)
	if got.Room != "wohnzimmer" {
		t.Errorf("room: got %q", got.Room)
	}
	if !got.Measured_at.Equal(t0) {
		t.Errorf("measured_at: got %v", got.Measured_at)
	}
	if !got.Received_at.Equal(t0.Add(2 * time.Second)) {
		t.Errorf("received_at: got %v", got.Received_at)
	}
	if *got.Temperature != 21.3 { // exact: DOUBLE PRECISION, no float32 artefacts
		t.Errorf("temperature: got %v", *got.Temperature)
	}
	if *got.Humidity != 45.2 {
		t.Errorf("humidity: got %v", *got.Humidity)
	}
	if *got.Co2 != 612 {
		t.Errorf("co2: got %v", *got.Co2)
	}
}

func TestIntegrationSave_NullValues(t *testing.T) {
	reset(t)
	m := sampleMeasurement()
	m.Humidity = nil
	m.Co2 = nil
	mustSave(t, m)

	got := fetchRow(t, m.Device_id, m.Measured_at)
	if got.Humidity != nil || got.Co2 != nil {
		t.Errorf("want NULL humidity and co2, got %v / %v", got.Humidity, got.Co2)
	}
}

func TestIntegrationSave_DefaultReceivedAt(t *testing.T) {
	reset(t)
	m := sampleMeasurement()
	m.Received_at = time.Time{}

	before := time.Now().Add(-time.Second)
	mustSave(t, m)
	after := time.Now().Add(time.Second)

	got := fetchRow(t, m.Device_id, m.Measured_at)
	if got.Received_at.Before(before) || got.Received_at.After(after) {
		t.Errorf("received_at %v not between %v and %v", got.Received_at, before, after)
	}
}

func TestIntegrationSave_MicrosecondPrecision(t *testing.T) {
	reset(t)
	m := sampleMeasurement()
	m.Measured_at = t0.Add(123456789 * time.Nanosecond)
	mustSave(t, m)

	want := m.Measured_at.Truncate(time.Microsecond)
	got := fetchRow(t, m.Device_id, want)
	if !got.Measured_at.Equal(want) {
		t.Errorf("measured_at: want %v, got %v", want, got.Measured_at)
	}
}

func TestIntegrationSave_DuplicateIgnored(t *testing.T) {
	reset(t)
	m := sampleMeasurement()
	mustSave(t, m)

	dup := m
	dup.Temperature = ptr(99.9)
	if err := testAdapter.Save(context.Background(), dup); err != nil {
		t.Fatalf("duplicate save: want nil error, got %v", err)
	}

	if n := countRows(t); n != 1 {
		t.Errorf("want 1 row, got %d", n)
	}
	if got := fetchRow(t, m.Device_id, m.Measured_at); *got.Temperature != 21.3 {
		t.Errorf("temperature: want original 21.3, got %v", *got.Temperature)
	}
}

func TestIntegrationSave_DuplicateLoggedEndToEnd(t *testing.T) {
	reset(t)
	logger, buf := newBufferLogger(slog.LevelDebug)
	p := &PostgresAdapter{pool: testAdapter.pool, logger: logger}
	m := sampleMeasurement()

	if err := p.Save(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("first save must not log, got %q", buf.String())
	}
	if err := p.Save(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "duplicate measurement ignored") {
		t.Errorf("want duplicate log, got %q", buf.String())
	}
}

func TestIntegrationSave_SameTimeDifferentDevices(t *testing.T) {
	reset(t)
	a := sampleMeasurement()
	b := sampleMeasurement()
	b.Device_id = "esp32-test-02"
	mustSave(t, a)
	mustSave(t, b)

	if n := countRows(t); n != 2 {
		t.Errorf("want 2 rows, got %d", n)
	}
}

func TestIntegrationSave_RejectsUnsyncedClock(t *testing.T) {
	reset(t)
	m := sampleMeasurement()
	m.Measured_at = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

	if err := testAdapter.Save(context.Background(), m); err == nil {
		t.Fatal("want CHECK constraint error, got nil")
	}
	if n := countRows(t); n != 0 {
		t.Errorf("want 0 rows, got %d", n)
	}
}

func TestIntegrationSave_CancelledContext(t *testing.T) {
	reset(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := testAdapter.Save(ctx, sampleMeasurement()); err == nil {
		t.Fatal("want error for cancelled context, got nil")
	}
}

// --- ReadRoomHistory ---

func seedHistory(t *testing.T) {
	t.Helper()
	save := func(device, room string, at time.Time, temp, hum *float64, co2 *int) {
		mustSave(t, models.Measurement{
			Device_id: device, Room: room, Measured_at: at, Received_at: at,
			Temperature: temp, Humidity: hum, Co2: co2,
		})
	}

	// wohnzimmer, 12:00–12:59: alternating values, 13:00–13:59: constant
	for i := 0; i < 60; i++ {
		temp, co2 := 20.0, 500
		if i%2 == 1 {
			temp, co2 = 21.0, 501
		}
		save("esp32-test-01", "wohnzimmer", t0.Add(time.Duration(i)*time.Minute), ptr(temp), ptr(40.0), ptr(co2))
		save("esp32-test-01", "wohnzimmer", t0.Add(time.Hour+time.Duration(i)*time.Minute), ptr(22.0), ptr(50.0), ptr(700))
	}
	// outliers just outside 12:00–14:00
	save("esp32-test-01", "wohnzimmer", t0.Add(-time.Minute), ptr(99.0), ptr(99.0), ptr(9999))
	save("esp32-test-01", "wohnzimmer", t0.Add(2*time.Hour), ptr(99.0), ptr(99.0), ptr(9999))

	// schlafzimmer, 12:00–13:59
	for i := 0; i < 120; i++ {
		save("esp32-test-02", "schlafzimmer", t0.Add(time.Duration(i)*time.Minute), ptr(18.0), ptr(55.0), ptr(450))
	}

	// room change: esp32-test-03 moves from buero to kueche on 2026-12-02 at 11:00
	day2 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 60; i++ {
		save("esp32-test-03", "buero", day2.Add(time.Duration(i)*time.Minute), ptr(19.0), nil, nil)
		save("esp32-test-03", "kueche", day2.Add(time.Hour+time.Duration(i)*time.Minute), ptr(23.0), nil, nil)
	}

	// NULL window in flur on 2026-12-03
	day3 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	save("esp32-test-04", "flur", day3, ptr(20.0), nil, nil)
	save("esp32-test-04", "flur", day3.Add(time.Minute), ptr(22.0), nil, ptr(600))
}

type wantPoint struct {
	time           time.Time
	temp, hum, co2 *float64
}

func assertPoints(t *testing.T, got []models.HistoryPoint, want []wantPoint) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("want %d points, got %d: %+v", len(want), len(got), got)
	}
	for i, w := range want {
		g := got[i]
		if !g.Time.Equal(w.time) {
			t.Errorf("point %d: time want %v, got %v", i, w.time, g.Time)
		}
		assertFloatPtr(t, fmt.Sprintf("point %d temperature", i), w.temp, g.Temperature)
		assertFloatPtr(t, fmt.Sprintf("point %d humidity", i), w.hum, g.Humidity)
		assertFloatPtr(t, fmt.Sprintf("point %d co2", i), w.co2, g.Co2)
	}
}

func TestIntegrationReadRoomHistory(t *testing.T) {
	reset(t)
	seedHistory(t)
	ctx := context.Background()

	read := func(t *testing.T, room string, from, to time.Time, bucket time.Duration) []models.HistoryPoint {
		t.Helper()
		got, err := testAdapter.ReadRoomHistory(ctx, room, from, to, bucket)
		if err != nil {
			t.Fatalf("ReadRoomHistory: %v", err)
		}
		return got
	}

	hourly := []wantPoint{
		{t0, ptr(20.5), ptr(40.0), ptr(500.5)},
		{t0.Add(time.Hour), ptr(22.0), ptr(50.0), ptr(700.0)},
	}

	t.Run("HourlyBuckets", func(t *testing.T) {
		assertPoints(t, read(t, "wohnzimmer", t0, t0.Add(2*time.Hour), time.Hour), hourly)
	})

	t.Run("HalfOpenRange", func(t *testing.T) {
		got := read(t, "wohnzimmer", t0, t0.Add(time.Minute), time.Minute)
		assertPoints(t, got, []wantPoint{{t0, ptr(20.0), ptr(40.0), ptr(500.0)}})
	})

	t.Run("MinuteResolution", func(t *testing.T) {
		got := read(t, "wohnzimmer", t0, t0.Add(10*time.Minute), time.Minute)
		if len(got) != 10 {
			t.Fatalf("want 10 points, got %d", len(got))
		}
		for i, p := range got {
			if want := t0.Add(time.Duration(i) * time.Minute); !p.Time.Equal(want) {
				t.Errorf("point %d: want %v, got %v", i, want, p.Time)
			}
		}
	})

	t.Run("BucketAlignment", func(t *testing.T) {
		got := read(t, "wohnzimmer", t0.Add(30*time.Minute), t0.Add(90*time.Minute), time.Hour)
		if len(got) != 2 || !got[0].Time.Equal(t0) || !got[1].Time.Equal(t0.Add(time.Hour)) {
			t.Fatalf("want buckets at 12:00 and 13:00, got %+v", got)
		}
	})

	t.Run("FiltersByRoom", func(t *testing.T) {
		got := read(t, "schlafzimmer", t0, t0.Add(2*time.Hour), time.Hour)
		assertPoints(t, got, []wantPoint{
			{t0, ptr(18.0), ptr(55.0), ptr(450.0)},
			{t0.Add(time.Hour), ptr(18.0), ptr(55.0), ptr(450.0)},
		})
	})

	t.Run("RoomHistoryPreserved", func(t *testing.T) {
		from := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
		to := from.Add(2 * time.Hour)
		assertPoints(t, read(t, "buero", from, to, time.Hour), []wantPoint{{from, ptr(19.0), nil, nil}})
		assertPoints(t, read(t, "kueche", from, to, time.Hour), []wantPoint{{from.Add(time.Hour), ptr(23.0), nil, nil}})
	})

	t.Run("NullAggregation", func(t *testing.T) {
		from := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		got := read(t, "flur", from, from.Add(5*time.Minute), time.Hour)
		assertPoints(t, got, []wantPoint{{from, ptr(21.0), nil, ptr(600.0)}})
	})

	t.Run("UnknownRoom", func(t *testing.T) {
		got := read(t, "dachboden", t0, t0.Add(2*time.Hour), time.Hour)
		if got == nil || len(got) != 0 {
			t.Fatalf("want empty non-nil slice, got %#v", got)
		}
	})

	t.Run("NoDataInRange", func(t *testing.T) {
		from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		got := read(t, "wohnzimmer", from, from.Add(24*time.Hour), time.Hour)
		if got == nil || len(got) != 0 {
			t.Fatalf("want empty non-nil slice, got %#v", got)
		}
	})

	t.Run("NonUTCInput", func(t *testing.T) {
		berlin, err := time.LoadLocation("Europe/Berlin")
		if err != nil {
			t.Fatal(err)
		}
		from := time.Date(2026, 12, 1, 13, 0, 0, 0, berlin) // = 12:00 UTC (CET)
		got := read(t, "wohnzimmer", from, from.Add(2*time.Hour), time.Hour)
		assertPoints(t, got, hourly)
		for i, p := range got {
			if p.Time.Location() != time.UTC {
				t.Errorf("point %d: want UTC location, got %v", i, p.Time.Location())
			}
		}
	})
}

// --- RoomOf ---

func TestIntegrationRoomOf(t *testing.T) {
	ctx := context.Background()
	if _, err := testAdapter.pool.Exec(ctx, "TRUNCATE devices"); err != nil {
		t.Fatalf("truncate devices: %v", err)
	}
	if _, err := testAdapter.pool.Exec(ctx,
		"INSERT INTO devices (device_id, room) VALUES ('esp32-test-01', 'wohnzimmer')"); err != nil {
		t.Fatalf("insert device: %v", err)
	}

	t.Run("KnownDevice", func(t *testing.T) {
		room, err := testAdapter.RoomOf(ctx, "esp32-test-01")
		if err != nil {
			t.Fatalf("RoomOf: %v", err)
		}
		if room != "wohnzimmer" {
			t.Errorf("room: got %q, want wohnzimmer", room)
		}
	})

	t.Run("UnknownDevice", func(t *testing.T) {
		_, err := testAdapter.RoomOf(ctx, "ghost")
		if !errors.Is(err, ports.ErrUnknownDevice) {
			t.Fatalf("want ports.ErrUnknownDevice, got %v", err)
		}
	})
}
