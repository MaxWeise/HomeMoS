//go:build integration

package adapters

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"homemos/server/internal/domain/services"
)

// End-to-end test of the whole data path, wired like cmd/main.go:
//
//	MQTT client → MQTTAdapter → MeasurementService → TimescaleDB
//	HTTP client → WebAdapter  → MeasurementService → TimescaleDB
//
// Uses the database container of postgres_integration_test.go.
// Run with: go test -tags=integration ./adapters/ -count=1

func TestIntegrationE2E_PublishedMeasurementIsServedByHistoryEndpoint(t *testing.T) {
	reset(t)
	ctx := context.Background()
	if _, err := testAdapter.pool.Exec(ctx, "TRUNCATE devices"); err != nil {
		t.Fatalf("truncate devices: %v", err)
	}
	if _, err := testAdapter.pool.Exec(ctx,
		"INSERT INTO devices (device_id, room) VALUES ('e2e-sensor', 'kueche')"); err != nil {
		t.Fatalf("register device: %v", err)
	}

	httpAddr, mqttAddr := startServer(t)

	// The humidity sensor has failed: the value is sent as null.
	publishMeasurement(t, mqttAddr, `{
		"device_id":   "e2e-sensor",
		"sent_at":     "2026-12-01T12:10:00Z",
		"temperature": 21.5,
		"humidity":    null,
		"co2":         640
	}`)

	historyURL := fmt.Sprintf("http://%s/api/v1/rooms/kueche/measurements/history?%s", httpAddr, url.Values{
		"from":   {"2026-12-01T12:00:00Z"},
		"to":     {"2026-12-01T13:00:00Z"},
		"bucket": {"1h"},
	}.Encode())

	// Storing happens asynchronously to the publish, so poll the endpoint.
	var points []historyPointResponse
	waitUntil(t, 10*time.Second, func() bool {
		points = getHistory(t, historyURL)
		return len(points) > 0
	})

	if len(points) != 1 {
		t.Fatalf("want 1 point, got %d: %+v", len(points), points)
	}
	p := points[0]
	if want := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC); !p.Time.Equal(want) {
		t.Errorf("time: want %v, got %v", want, p.Time)
	}
	assertFloatPtr(t, "temperature", ptr(21.5), p.Temperature)
	assertFloatPtr(t, "humidity", nil, p.Humidity)
	assertFloatPtr(t, "co2", ptr(640.0), p.Co2)

	// The row itself carries the room of the device and both timestamps.
	row := fetchRow(t, "e2e-sensor", time.Date(2026, 12, 1, 12, 10, 0, 0, time.UTC))
	if row.Room != "kueche" {
		t.Errorf("room: want kueche, got %q", row.Room)
	}
	if time.Since(row.Received_at) > time.Minute {
		t.Errorf("received_at should be set by the server on receipt, got %v", row.Received_at)
	}
}

// startServer wires service and adapters like cmd/main.go, runs them with
// RunAll on free ports and returns the HTTP and MQTT addresses once both
// accept connections. The server is stopped when the test ends.
func startServer(t *testing.T) (httpAddr, mqttAddr string) {
	t.Helper()
	httpAddr, mqttAddr = freeAddr(t), freeAddr(t)

	svc := services.NewMeasurementService(testAdapter, testAdapter)
	web, err := NewWebAdapter(httpAddr, svc)
	if err != nil {
		t.Fatalf("NewWebAdapter: %v", err)
	}
	mq, err := NewMQTTAdapter(mqttAddr, svc, nil)
	if err != nil {
		t.Fatalf("NewMQTTAdapter: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		RunAll(ctx, nil, web, mq)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("server did not shut down")
		}
	})

	for _, addr := range []string{httpAddr, mqttAddr} {
		waitUntil(t, 5*time.Second, func() bool {
			conn, err := net.Dial("tcp", addr)
			if err != nil {
				return false
			}
			conn.Close()
			return true
		})
	}
	return httpAddr, mqttAddr
}

// freeAddr returns a currently unused local TCP address.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find free port: %v", err)
	}
	defer l.Close()
	return l.Addr().String()
}

// publishMeasurement sends payload to MeasurementTopic like a sensor unit
// and waits for the broker's acknowledgement (QoS 1).
func publishMeasurement(t *testing.T, mqttAddr, payload string) {
	t.Helper()
	opts := paho.NewClientOptions().
		AddBroker("tcp://" + mqttAddr).
		SetClientID("e2e-sensor").
		SetConnectTimeout(5 * time.Second)
	client := paho.NewClient(opts)

	if tok := client.Connect(); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatalf("mqtt connect: %v", tok.Error())
	}
	defer client.Disconnect(250)

	if tok := client.Publish(MeasurementTopic, 1, false, payload); !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		t.Fatalf("mqtt publish: %v", tok.Error())
	}
}

func getHistory(t *testing.T, historyURL string) []historyPointResponse {
	t.Helper()
	resp, err := http.Get(historyURL)
	if err != nil {
		t.Fatalf("GET history: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET history: status %d", resp.StatusCode)
	}
	var points []historyPointResponse
	if err := json.NewDecoder(resp.Body).Decode(&points); err != nil {
		t.Fatalf("decode history: %v", err)
	}
	return points
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within %s", timeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
