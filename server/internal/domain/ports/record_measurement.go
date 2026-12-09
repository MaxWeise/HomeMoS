package ports

import (
	"context"

	"homemos/server/internal/domain/models"
)

type RecordMeasurement interface {
	// RecordMeasurement stores a measurement sent by a device. The room is
	// looked up from the device_id, m.Room is ignored.
	RecordMeasurement(ctx context.Context, m models.Measurement) error
}
