package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"homemos/server/internal/domain/models"
	domainports "homemos/server/internal/domain/ports"
	"homemos/server/internal/ports"
)

type MeasurementService struct {
	store   ports.MeasurementStore
	devices ports.DeviceStore
}

var (
	_ domainports.ReadMeasurements  = (*MeasurementService)(nil)
	_ domainports.RecordMeasurement = (*MeasurementService)(nil)
)

func NewMeasurementService(s ports.MeasurementStore, d ports.DeviceStore) *MeasurementService {
	return &MeasurementService{store: s, devices: d}
}

// ReadRoomHistory returns averaged values per bucket for the half-open range [from, to).
func (s *MeasurementService) ReadRoomHistory(ctx context.Context, room string, from, to time.Time, bucket time.Duration) ([]models.HistoryPoint, error) {
	return s.store.ReadRoomHistory(ctx, room, from, to, bucket)
}

// RecordMeasurement assigns the measurement to the room of its device and
// stores it. It returns an error wrapping ports.ErrUnknownDevice if the
// device is not registered. Missing values (nil) are stored as NULL.
func (s *MeasurementService) RecordMeasurement(ctx context.Context, m models.Measurement) error {
	m.Device_id = strings.TrimSpace(m.Device_id)
	if m.Device_id == "" {
		return errors.New("record measurement: device_id must not be empty")
	}
	if m.Measured_at.IsZero() {
		return errors.New("record measurement: measured_at must be set")
	}

	room, err := s.devices.RoomOf(ctx, m.Device_id)
	if err != nil {
		return fmt.Errorf("record measurement of %q: %w", m.Device_id, err)
	}
	m.Room = room

	return s.store.Save(ctx, m)
}
