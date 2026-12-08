package logging

import (
	"bytes"
	"log"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"
)

type LogHook struct{ mqtt.HookBase }

func (h *LogHook) ID() string { return "log-hook" }

func (h *LogHook) Provides(b byte) bool {
	return bytes.Contains([]byte{mqtt.OnPublish, mqtt.OnConnect}, []byte{b})
}

func (h *LogHook) OnConnect(cl *mqtt.Client, pk packets.Packet) error {
	log.Printf("Client verbunden: %s", cl.ID)
	return nil
}

func (h *LogHook) OnPublish(cl *mqtt.Client, pk packets.Packet) (packets.Packet, error) {
	log.Printf("[%s] %s: %s", cl.ID, pk.TopicName, string(pk.Payload))
	return pk, nil
}
