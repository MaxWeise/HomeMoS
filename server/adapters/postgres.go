package adapters

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"homemos/server/internal/domain/models"
	"homemos/server/internal/ports"
)

// PostgresAdapter implements ports.MeasurementStore and ports.DeviceStore on
// top of TimescaleDB.
type PostgresAdapter struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
}

var (
	_ ports.MeasurementStore = (*PostgresAdapter)(nil)
	_ ports.DeviceStore      = (*PostgresAdapter)(nil)
)

// NewPostgresAdapter opens a connection pool and verifies it with a ping.
// A nil logger discards all log output.
func NewPostgresAdapter(ctx context.Context, dsn string, logger *slog.Logger) (*PostgresAdapter, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("create connection pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &PostgresAdapter{pool: pool, logger: orDiscard(logger)}, nil
}

// Close releases all connections of the pool.
func (p *PostgresAdapter) Close() {
	if p.pool != nil {
		p.pool.Close()
	}
}

const insertMeasurementSQL = `
INSERT INTO measurements
    (device_id, room, measured_at, received_at, temperature, humidity, co2)
VALUES ($1, $2, $3, COALESCE($4, now()), $5, $6, $7)
ON CONFLICT (device_id, measured_at) DO NOTHING`

// Save stores a measurement. Duplicates (same device and measured_at) are
// ignored and logged at debug level.
func (p *PostgresAdapter) Save(ctx context.Context, m models.Measurement) error {
	tag, err := p.pool.Exec(ctx, insertMeasurementSQL, insertArgs(m)...)
	if err != nil {
		return fmt.Errorf("insert measurement: %w", err)
	}
	p.logIfDuplicate(ctx, tag, m)
	return nil
}

const roomHistorySQL = `
SELECT time_bucket($1::interval, measured_at) AS bucket,
       avg(temperature)                       AS temperature,
       avg(humidity)                          AS humidity,
       avg(co2)::double precision             AS co2
FROM measurements
WHERE room = $2 AND measured_at >= $3 AND measured_at < $4
GROUP BY bucket
ORDER BY bucket`

// ReadRoomHistory returns averaged values per bucket for the half-open range [from, to).
func (p *PostgresAdapter) ReadRoomHistory(ctx context.Context, room string, from, to time.Time, bucket time.Duration) ([]models.HistoryPoint, error) {
	if err := validateHistoryArgs(from, to, bucket); err != nil {
		return nil, err
	}

	rows, err := p.pool.Query(ctx, roomHistorySQL, toInterval(bucket), room, from, to)
	if err != nil {
		return nil, fmt.Errorf("query room history: %w", err)
	}

	points, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (models.HistoryPoint, error) {
		var hp models.HistoryPoint
		err := row.Scan(&hp.Time, &hp.Temperature, &hp.Humidity, &hp.Co2)
		hp.Time = hp.Time.UTC()
		return hp, err
	})
	if err != nil {
		return nil, fmt.Errorf("scan room history: %w", err)
	}
	if points == nil {
		points = []models.HistoryPoint{}
	}
	return points, nil
}

// RoomOf returns the room the device is assigned to, or ports.ErrUnknownDevice.
func (p *PostgresAdapter) RoomOf(ctx context.Context, deviceID string) (string, error) {
	var room string
	err := p.pool.QueryRow(ctx, `SELECT room FROM devices WHERE device_id = $1`, deviceID).Scan(&room)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ports.ErrUnknownDevice
	}
	if err != nil {
		return "", fmt.Errorf("query room of device: %w", err)
	}
	return room, nil
}

// --- pure helpers (unit-tested without a database) ---

func validateHistoryArgs(from, to time.Time, bucket time.Duration) error {
	if bucket < time.Microsecond {
		return fmt.Errorf("bucket must be at least 1µs, got %s", bucket)
	}
	if !from.Before(to) {
		return errors.New("from must be before to")
	}
	return nil
}

func toInterval(bucket time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: bucket.Microseconds(), Valid: true}
}

// insertArgs returns the parameters for insertMeasurementSQL in column order.
// A zero Received_at becomes nil so that the database sets now().
func insertArgs(m models.Measurement) []any {
	var receivedAt any
	if !m.Received_at.IsZero() {
		receivedAt = m.Received_at
	}
	return []any{m.Device_id, m.Room, m.Measured_at, receivedAt, m.Temperature, m.Humidity, m.Co2}
}

func (p *PostgresAdapter) logIfDuplicate(ctx context.Context, tag pgconn.CommandTag, m models.Measurement) {
	if tag.RowsAffected() == 0 {
		p.logger.DebugContext(ctx, "duplicate measurement ignored",
			"device_id", m.Device_id,
			"measured_at", m.Measured_at,
		)
	}
}

func orDiscard(logger *slog.Logger) *slog.Logger {
	if logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return logger
}
