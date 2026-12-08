package services

import (
	"context"
	"time"

	"homemos/server/internal/domain/models"
	domainports "homemos/server/internal/domain/ports"
	"homemos/server/internal/ports"
)

type MeasurementService struct {
	store ports.MeasurementStore
}

var _ domainports.ReadMeasurements = (*MeasurementService)(nil)

func NewMeasurementService(s ports.MeasurementStore) *MeasurementService {
	return &MeasurementService{store: s}
}

// ReadRoomHistory returns averaged values per bucket for the half-open range [from, to).
func (s *MeasurementService) ReadRoomHistory(ctx context.Context, room string, from, to time.Time, bucket time.Duration) ([]models.HistoryPoint, error) {
	return s.store.ReadRoomHistory(ctx, room, from, to, bucket)
}
