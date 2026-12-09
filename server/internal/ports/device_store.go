package ports

import (
	"context"
	"errors"
)

// ErrUnknownDevice is returned when a device_id is not registered in the
// device store, i.e. no room is assigned to it.
var ErrUnknownDevice = errors.New("unknown device")

type DeviceStore interface {
	// RoomOf returns the room the device is assigned to, or ErrUnknownDevice.
	RoomOf(ctx context.Context, deviceID string) (string, error)
}
