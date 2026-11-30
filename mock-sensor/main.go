package main

import (
	"fmt"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"log"
)

// Create a Mock client that sends out messages for tests cases
func main() {
	client := ConnectToBroker("localhost", 1883)
	defer client.Disconnect(2500)

	message := "20 °C"
	topic := "temperature/living-room/"
	log.Printf("Sending message %s, to topic %s\n", message, topic)

	if err := Publish(topic, client, message, 1); err != nil {
		log.Fatal(err)
	}
}

func ConnectToBroker(broker string, port int) mqtt.Client {
	opts := mqtt.NewClientOptions()
	opts.AddBroker(fmt.Sprintf("mqtt://%s:%d", broker, port))

	// NOTE: Auth is not configured as of now
	// opts.SetClientID()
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
