package ports

import (
	"context"
	"time"

	"homemos/server/internal/domain/models"
)

type MeasurementStore interface {
	Save(ctx context.Context, m models.Measurement) error
	// ReadRoomHistory returns averaged values per bucket for the half-open range [from, to).
	ReadRoomHistory(ctx context.Context, room string, from, to time.Time, bucket time.Duration) ([]models.HistoryPoint, error)
}
