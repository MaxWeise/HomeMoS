package adapters

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"

	"homemos/server/internal/domain/models"
	"homemos/server/internal/ports"
)

// Unit tests for the MQTT adapter: message parsing and the measurement hook.
// No broker connection and no database; the service is replaced by fakeRecorder.

// fakeRecorder implements domainports.RecordMeasurement. It records every
// measurement it receives and returns err.
type fakeRecorder struct {
	mu       sync.Mutex
	err      error
	recorded []models.Measurement
}

func (f *fakeRecorder) RecordMeasurement(_ context.Context, m models.Measurement) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recorded = append(f.recorded, m)
	return f.err
}

func TestNewMQTTAdapter_Validation(t *testing.T) {
	if _, err := NewMQTTAdapter("", &fakeRecorder{}, nil); err == nil {
		t.Error("want error for empty addr")
	}
	if _, err := NewMQTTAdapter(":1883", nil, nil); err == nil {
		t.Error("want error for nil measurements")
	}
}

func TestParseMeasurement_AllValues(t *testing.T) {
	payload := `{"device_id":" sensor-01 ","sent_at":"2026-12-01T13:00:00+01:00",
		"temperature":21.4,"humidity":45.2,"co2":612}`
	received := t0.Add(2 * time.Second)

	m, err := parseMeasurement([]byte(payload), received)
	if err != nil {
		t.Fatalf("parseMeasurement: %v", err)
	}
	if m.Device_id != "sensor-01" {
		t.Errorf("device_id: got %q", m.Device_id)
	}
	if !m.Measured_at.Equal(t0) || m.Measured_at.Location() != time.UTC {
		t.Errorf("measured_at: want %v in UTC, got %v", t0, m.Measured_at)
	}
	if !m.Received_at.Equal(received) {
		t.Errorf("received_at: got %v", m.Received_at)
	}
	if m.Room != "" {
		t.Errorf("room must be left to the service, got %q", m.Room)
	}
	assertFloatPtr(t, "temperature", ptr(21.4), m.Temperature)
	assertFloatPtr(t, "humidity", ptr(45.2), m.Humidity)
	if m.Co2 == nil || *m.Co2 != 612 {
		t.Errorf("co2: got %v", m.Co2)
	}
}

func TestParseMeasurement_FailedSensors(t *testing.T) {
	// humidity is null, co2 is missing: both mean "sensor failed".
	payload := `{"device_id":"sensor-01","sent_at":"2026-12-01T12:00:00Z","temperature":21.4,"humidity":null}`

	m, err := parseMeasurement([]byte(payload), t0)
	if err != nil {
		t.Fatalf("parseMeasurement: %v", err)
	}
	assertFloatPtr(t, "temperature", ptr(21.4), m.Temperature)
	assertFloatPtr(t, "humidity", nil, m.Humidity)
	if m.Co2 != nil {
		t.Errorf("co2: want nil, got %v", *m.Co2)
	}
}

func TestParseMeasurement_Invalid(t *testing.T) {
	tests := []struct {
		name, payload, wantErr string
	}{
		{"no json", `20 °C`, "decode json"},
		{"empty", ``, "decode json"},
		{"trailing data", `{"device_id":"s","sent_at":"2026-12-01T12:00:00Z"} {}`, "unexpected data"},
		{"missing device_id", `{"sent_at":"2026-12-01T12:00:00Z"}`, "device_id is missing"},
		{"blank device_id", `{"device_id":"  ","sent_at":"2026-12-01T12:00:00Z"}`, "device_id is missing"},
		{"missing sent_at", `{"device_id":"s"}`, "sent_at is missing"},
		{"sent_at not RFC 3339", `{"device_id":"s","sent_at":"01.12.2026 12:00"}`, "decode json"},
		{"temperature as string", `{"device_id":"s","sent_at":"2026-12-01T12:00:00Z","temperature":"21.4"}`, "decode json"},
		{"co2 not an integer", `{"device_id":"s","sent_at":"2026-12-01T12:00:00Z","co2":612.5}`, "decode json"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseMeasurement([]byte(tc.payload), t0)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

// publish sends a packet through the hook as the broker would after delivery.
func publish(h *measurementHook, topic, payload string) {
	h.OnPublished(&mqtt.Client{ID: "client-1"}, packets.Packet{TopicName: topic, Payload: []byte(payload)})
}

func newTestHook(rec *fakeRecorder, logger *slog.Logger) *measurementHook {
	a, _ := NewMQTTAdapter(":0", rec, logger)
	h := a.newMeasurementHook(context.Background())
	h.now = func() time.Time { return t0.Add(time.Second) }
	return h
}

const validPayload = `{"device_id":"sensor-01","sent_at":"2026-12-01T12:00:00Z","temperature":21.4}`

func TestMeasurementHook_RecordsMessage(t *testing.T) {
	rec := &fakeRecorder{}
	publish(newTestHook(rec, nil), MeasurementTopic, validPayload)

	if len(rec.recorded) != 1 {
		t.Fatalf("recorded %d measurements, want 1", len(rec.recorded))
	}
	if got := rec.recorded[0]; got.Device_id != "sensor-01" || !got.Received_at.Equal(t0.Add(time.Second)) {
		t.Errorf("unexpected measurement %+v", got)
	}
}

func TestMeasurementHook_IgnoresOtherTopics(t *testing.T) {
	rec := &fakeRecorder{}
	publish(newTestHook(rec, nil), "temperature/living-room/", validPayload)

	if len(rec.recorded) != 0 {
		t.Fatalf("recorded %d measurements, want 0", len(rec.recorded))
	}
}

func TestMeasurementHook_LogsProblems(t *testing.T) {
	tests := []struct {
		name      string
		payload   string
		storeErr  error
		wantLevel string
		wantMsg   string
	}{
		{"invalid message", `{"device_id":""}`, nil, "WARN", "invalid measurement message dropped"},
		{"unknown device", validPayload, fmt.Errorf("record: %w", ports.ErrUnknownDevice), "WARN", "unregistered device"},
		{"store fails", validPayload, errors.New("db down"), "ERROR", "store measurement failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			logger, buf := newBufferLogger(slog.LevelDebug)
			publish(newTestHook(&fakeRecorder{err: tc.storeErr}, logger), MeasurementTopic, tc.payload)

			out := buf.String()
			if !strings.Contains(out, "level="+tc.wantLevel) || !strings.Contains(out, tc.wantMsg) {
				t.Errorf("want %s log containing %q, got:\n%s", tc.wantLevel, tc.wantMsg, out)
			}
		})
	}
}
