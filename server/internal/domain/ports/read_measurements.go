package ports

import (
	"context"
	"homemos/server/internal/domain/models"
	"time"
)

type ReadMeasurements interface {
	ReadRoomHistory(ctx context.Context, room string, from, to time.Time, bucket time.Duration) ([]models.HistoryPoint, error)
}
