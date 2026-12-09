package adapters

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"

	"homemos/server/internal/domain/models"
	domainports "homemos/server/internal/domain/ports"
	"homemos/server/internal/logging"
	"homemos/server/internal/ports"
)

// MeasurementTopic is the MQTT topic all sensor units publish their
// measurements to. The payload is a measurementMessage as JSON:
//
//	{
//	  "device_id":   "sensor-01",
//	  "sent_at":     "2026-12-09T14:30:00Z",
//	  "temperature": 21.4,   // °C
//	  "humidity":    null,   // % rH; null or missing = sensor failed
//	  "co2":         612     // ppm, integer
//	}
const MeasurementTopic = "homemos/measurements"

// recordTimeout limits how long storing a single measurement may take.
const recordTimeout = 5 * time.Second

// MQTTAdapter is the MQTT broker for the IoT sensors. It stores every
// message on MeasurementTopic through the RecordMeasurement port.
type MQTTAdapter struct {
	addr         string
	measurements domainports.RecordMeasurement
	logger       *slog.Logger
}

var _ Adapter = (*MQTTAdapter)(nil)

// NewMQTTAdapter configures a broker that listens on addr (e.g. ":1883")
// once Start is called. A nil logger discards all log output.
func NewMQTTAdapter(addr string, measurements domainports.RecordMeasurement, logger *slog.Logger) (*MQTTAdapter, error) {
	if addr == "" {
		return nil, errors.New("mqtt adapter: addr must not be empty")
	}
	if measurements == nil {
		return nil, errors.New("mqtt adapter: measurements must not be nil")
	}
	return &MQTTAdapter{addr: addr, measurements: measurements, logger: orDiscard(logger)}, nil
}

func (m *MQTTAdapter) Name() string { return "mqtt" }

// Start runs the broker and blocks until ctx is done or the broker cannot
// start. Each call builds a fresh broker, so Start can be called again
// after a failure.
func (m *MQTTAdapter) Start(ctx context.Context) error {
	broker, err := m.newBroker(ctx)
	if err != nil {
		return err
	}

	// Serve starts the listeners and returns; the broker runs in the background.
	if err := broker.Serve(); err != nil {
		_ = broker.Close()
		return fmt.Errorf("mqtt serve: %w", err)
	}

	<-ctx.Done()
	if err := broker.Close(); err != nil {
		return fmt.Errorf("mqtt close: %w", err)
	}
	return nil
}

func (m *MQTTAdapter) newBroker(ctx context.Context) (*mqtt.Server, error) {
	broker := mqtt.New(nil)
	if err := broker.AddHook(new(auth.AllowHook), nil); err != nil {
		return nil, fmt.Errorf("mqtt add auth hook: %w", err)
	}
	if err := broker.AddHook(new(logging.LogHook), nil); err != nil {
		return nil, fmt.Errorf("mqtt add log hook: %w", err)
	}
	if err := broker.AddHook(m.newMeasurementHook(ctx), nil); err != nil {
		return nil, fmt.Errorf("mqtt add measurement hook: %w", err)
	}
	tcp := listeners.NewTCP(listeners.Config{ID: "tcp", Address: m.addr})
	if err := broker.AddListener(tcp); err != nil {
		return nil, fmt.Errorf("mqtt add listener: %w", err)
	}
	return broker, nil
}

// --- Measurement Hook ---

// measurementHook stores the messages published on MeasurementTopic.
// Invalid messages and failed writes are logged and dropped; they never
// affect the broker or the publishing client.
type measurementHook struct {
	mqtt.HookBase
	ctx          context.Context // lifetime of the broker, cancels pending writes
	measurements domainports.RecordMeasurement
	logger       *slog.Logger
	now          func() time.Time
}

func (m *MQTTAdapter) newMeasurementHook(ctx context.Context) *measurementHook {
	return &measurementHook{ctx: ctx, measurements: m.measurements, logger: m.logger, now: time.Now}
}

func (h *measurementHook) ID() string { return "measurement-hook" }

func (h *measurementHook) Provides(b byte) bool { return b == mqtt.OnPublished }

func (h *measurementHook) OnPublished(cl *mqtt.Client, pk packets.Packet) {
	if pk.TopicName != MeasurementTopic {
		return
	}
	h.handle(cl.ID, pk.Payload)
}

func (h *measurementHook) handle(clientID string, payload []byte) {
	m, err := parseMeasurement(payload, h.now().UTC())
	if err != nil {
		h.logger.Warn("invalid measurement message dropped",
			"client", clientID, "err", err, "payload", string(payload))
		return
	}

	ctx, cancel := context.WithTimeout(h.ctx, recordTimeout)
	defer cancel()

	err = h.measurements.RecordMeasurement(ctx, m)
	switch {
	case errors.Is(err, ports.ErrUnknownDevice):
		h.logger.Warn("measurement of unregistered device dropped, add it to the devices table",
			"device_id", m.Device_id, "client", clientID)
	case err != nil:
		h.logger.Error("store measurement failed",
			"device_id", m.Device_id, "client", clientID, "err", err)
	}
}

// measurementMessage is the JSON payload a sensor unit sends. A nil value
// means the sensor for that quantity failed (null or field missing).
type measurementMessage struct {
	DeviceID    string    `json:"device_id"`
	SentAt      time.Time `json:"sent_at"` // RFC 3339
	Temperature *float64  `json:"temperature"`
	Humidity    *float64  `json:"humidity"`
	Co2         *int      `json:"co2"`
}

// parseMeasurement decodes and validates a message. sent_at becomes
// Measured_at, receivedAt becomes Received_at. The room is left empty; the
// service looks it up from the device_id.
func parseMeasurement(payload []byte, receivedAt time.Time) (models.Measurement, error) {
	var msg measurementMessage
	dec := json.NewDecoder(bytes.NewReader(payload))
	if err := dec.Decode(&msg); err != nil {
		return models.Measurement{}, fmt.Errorf("decode json: %w", err)
	}
	if dec.More() {
		return models.Measurement{}, errors.New("decode json: unexpected data after the object")
	}

	msg.DeviceID = strings.TrimSpace(msg.DeviceID)
	if msg.DeviceID == "" {
		return models.Measurement{}, errors.New("device_id is missing")
	}
	if msg.SentAt.IsZero() {
		return models.Measurement{}, errors.New("sent_at is missing")
	}

	return models.Measurement{
		Device_id:   msg.DeviceID,
		Measured_at: msg.SentAt.UTC(),
		Received_at: receivedAt,
		Temperature: msg.Temperature,
		Humidity:    msg.Humidity,
		Co2:         msg.Co2,
	}, nil
}
