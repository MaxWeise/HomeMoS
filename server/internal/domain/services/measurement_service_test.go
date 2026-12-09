package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"homemos/server/internal/domain/models"
	"homemos/server/internal/ports"
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// fakeStore implements ports.MeasurementStore and records saved measurements.
type fakeStore struct {
	saved []models.Measurement
	err   error
}

func (f *fakeStore) Save(_ context.Context, m models.Measurement) error {
	f.saved = append(f.saved, m)
	return f.err
}

func (f *fakeStore) ReadRoomHistory(context.Context, string, time.Time, time.Time, time.Duration) ([]models.HistoryPoint, error) {
	return nil, nil
}

// fakeDevices implements ports.DeviceStore with a fixed device → room map.
type fakeDevices map[string]string

func (f fakeDevices) RoomOf(_ context.Context, deviceID string) (string, error) {
	room, ok := f[deviceID]
	if !ok {
		return "", ports.ErrUnknownDevice
	}
	return room, nil
}

func TestRecordMeasurement_AssignsRoomOfDevice(t *testing.T) {
	store := &fakeStore{}
	svc := NewMeasurementService(store, fakeDevices{"sensor-01": "wohnzimmer"})

	err := svc.RecordMeasurement(context.Background(), models.Measurement{
		Device_id:   " sensor-01 ",
		Room:        "ignored",
		Measured_at: t0,
	})
	if err != nil {
		t.Fatalf("RecordMeasurement: %v", err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved %d measurements, want 1", len(store.saved))
	}
	if got := store.saved[0]; got.Room != "wohnzimmer" || got.Device_id != "sensor-01" {
		t.Errorf("saved %+v, want room wohnzimmer and trimmed device_id", got)
	}
}

func TestRecordMeasurement_UnknownDevice(t *testing.T) {
	store := &fakeStore{}
	svc := NewMeasurementService(store, fakeDevices{})

	err := svc.RecordMeasurement(context.Background(), models.Measurement{Device_id: "ghost", Measured_at: t0})
	if !errors.Is(err, ports.ErrUnknownDevice) {
		t.Fatalf("want ErrUnknownDevice, got %v", err)
	}
	if len(store.saved) != 0 {
		t.Errorf("must not save a measurement of an unknown device")
	}
}

func TestRecordMeasurement_Invalid(t *testing.T) {
	svc := NewMeasurementService(&fakeStore{}, fakeDevices{"s": "r"})
	for name, m := range map[string]models.Measurement{
		"empty device_id":  {Device_id: " ", Measured_at: t0},
		"zero measured_at": {Device_id: "s"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := svc.RecordMeasurement(context.Background(), m); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestRecordMeasurement_StoreError(t *testing.T) {
	wantErr := errors.New("db down")
	svc := NewMeasurementService(&fakeStore{err: wantErr}, fakeDevices{"s": "r"})

	if err := svc.RecordMeasurement(context.Background(), models.Measurement{Device_id: "s", Measured_at: t0}); !errors.Is(err, wantErr) {
		t.Fatalf("want %v, got %v", wantErr, err)
	}
}
