package adapters

import (
	"context"
	"errors"
	"fmt"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"

	"homemos/server/internal/logging"
)

// MQTTAdapter is the MQTT broker for the IoT sensors.
type MQTTAdapter struct {
	addr string
}

var _ Adapter = (*MQTTAdapter)(nil)

// NewMQTTAdapter configures a broker that listens on addr (e.g. ":1883")
// once Start is called.
func NewMQTTAdapter(addr string) (*MQTTAdapter, error) {
	if addr == "" {
		return nil, errors.New("mqtt adapter: addr must not be empty")
	}
	return &MQTTAdapter{addr: addr}, nil
}

func (m *MQTTAdapter) Name() string { return "mqtt" }

// Start runs the broker and blocks until ctx is done or the broker cannot
// start. Each call builds a fresh broker, so Start can be called again
// after a failure.
func (m *MQTTAdapter) Start(ctx context.Context) error {
	broker, err := m.newBroker()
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

func (m *MQTTAdapter) newBroker() (*mqtt.Server, error) {
	broker := mqtt.New(nil)
	if err := broker.AddHook(new(auth.AllowHook), nil); err != nil {
		return nil, fmt.Errorf("mqtt add auth hook: %w", err)
	}
	if err := broker.AddHook(new(logging.LogHook), nil); err != nil {
		return nil, fmt.Errorf("mqtt add log hook: %w", err)
	}
	tcp := listeners.NewTCP(listeners.Config{ID: "tcp", Address: m.addr})
	if err := broker.AddListener(tcp); err != nil {
		return nil, fmt.Errorf("mqtt add listener: %w", err)
	}
	return broker, nil
}
