package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// measurementTopic must match adapters.MeasurementTopic in the server.
const measurementTopic = "homemos/measurements"

// measurementMessage is the JSON payload of a sensor unit. A nil value is
// sent as null and means the sensor for that quantity failed.
type measurementMessage struct {
	DeviceID    string    `json:"device_id"`
	SentAt      time.Time `json:"sent_at"`
	Temperature *float64  `json:"temperature"`
	Humidity    *float64  `json:"humidity"`
	Co2         *int      `json:"co2"`
}

// Create a Mock client that sends out messages for tests cases.
//
//	go run . -device mock-sensor-01 -fail humidity,co2
func main() {
	deviceID := flag.String("device", "mock-sensor-01", "device_id sent in the message (must exist in the devices table)")
	fail := flag.String("fail", "", "comma-separated sensors to report as failed (null): temperature,humidity,co2")
	flag.Parse()
	failed := strings.Split(*fail, ",")

	msg := measurementMessage{
		DeviceID:    *deviceID,
		SentAt:      time.Now().UTC(),
		Temperature: valueOrNil(21.4, failed, "temperature"),
		Humidity:    valueOrNil(45.2, failed, "humidity"),
		Co2:         valueOrNil(612, failed, "co2"),
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		log.Fatal(err)
	}

	client := ConnectToBroker("localhost", 1883, *deviceID)
	defer client.Disconnect(2500)

	log.Printf("Sending message %s, to topic %s\n", payload, measurementTopic)
	if err := Publish(measurementTopic, client, payload, 1); err != nil {
		log.Fatal(err)
	}
}

// valueOrNil returns nil if the sensor name is listed in failed.
func valueOrNil[T any](v T, failed []string, name string) *T {
	if slices.Contains(failed, name) {
		return nil
	}
	return &v
}

func ConnectToBroker(broker string, port int, clientID string) mqtt.Client {
	opts := mqtt.NewClientOptions()
	opts.AddBroker(fmt.Sprintf("mqtt://%s:%d", broker, port))

	opts.SetClientID(clientID)

	// NOTE: Auth is not configured as of now
	// opts.SetUsername()
	// opts.SetPassword()

	opts.SetAutoReconnect(true)
	opts.SetConnectRetry(true)

	opts.SetKeepAlive(20 * time.Second)
	opts.SetCleanSession(true)
	opts.SetConnectTimeout(2 * time.Second)

	opts.SetWill("/disconnect", "Broker Disconnected", opts.WillQos, false)

	opts.OnConnect = MqttOnConnectHandler
	opts.OnConnectionLost = MqttConnectionLostHandler
	opts.SetDefaultPublishHandler(MessagePubHandler)

	client := mqtt.NewClient(opts)

	if token := client.Connect(); token.Wait() && token.Error() != nil {
		panic(token.Error())
	}

	return client
}

var MqttOnConnectHandler mqtt.OnConnectHandler = func(client mqtt.Client) {

	fmt.Println("MQTT Broker Connected")
	Subscribe("devices/#", client, 2)
}

var MqttConnectionLostHandler mqtt.ConnectionLostHandler = func(client mqtt.Client, err error) {

	fmt.Printf("\nConnection to host lost: %v\n", err)

}

var MessagePubHandler mqtt.MessageHandler = func(client mqtt.Client, msg mqtt.Message) {

	fmt.Printf("Received message: %s from topic: %s\n", msg.Payload(), msg.Topic())

}

func Subscribe(topic string, client mqtt.Client, qos byte) error {

	token := client.Subscribe(topic, qos, nil)
	token.Wait()

	if token.Error() != nil {
		return token.Error()
	}
	return nil
}

func Publish(topic string, client mqtt.Client, message interface{}, qos byte) error {

	token := client.Publish(topic, qos, false, message)
	if token.Wait() && token.Error() != nil {
		return token.Error()
	}
	return nil
}
