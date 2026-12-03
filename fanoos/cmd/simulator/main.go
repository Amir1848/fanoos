// Command simulator stands in for real ESP32 firmware during development.
// It speaks the same MQTT topic/payload contract as /firmware/controller
// (see docs/architucture.md §8), so backend MQTT integration can be built
// and tested without physical hardware. It always plays the role of one
// ESP32 controller board: reporting its own press events, plus driving
// every light circuit wired to it by applying `cmd` messages from the
// backend and reporting each circuit's resulting state.
//
// Like the real generic firmware (never the old database-reading behavior),
// it identifies itself by its registered chip ID and fetches its config
// from GET /api/device/config at startup — exercising the exact
// provisioning path a physical board uses (see
// docs/plans/config-driven-firmware.md).
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/google/uuid"
)

type circuitConfig struct {
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	OutputPin  int    `json:"outputPin"`
	ButtonPin  int    `json:"buttonPin"`
	ActiveHigh bool   `json:"activeHigh"`
}

// controllerConfig mirrors the GET /api/device/config response.
type controllerConfig struct {
	EnvironmentID       int64           `json:"environmentId"`
	ControllerGUID      string          `json:"controllerGuid"`
	Circuits            []circuitConfig `json:"circuits"`
	ControllerButtonPin int             `json:"controllerButtonPin"`
}

type controllerState struct {
	Type    string `json:"type"`
	Pressed bool   `json:"pressed"`
	Online  bool   `json:"online"`
	Ts      int64  `json:"ts"`
}

type lightState struct {
	Type   string `json:"type"`
	On     bool   `json:"on"`
	Online bool   `json:"online"`
	Ts     int64  `json:"ts"`
}

type lightCmd struct {
	On bool `json:"on"`
}

// circuit is one light wired to the simulated controller. Each circuit gets
// its own MQTT connection (and thus its own Last Will), matching the
// per-device contract in docs/architucture.md §8 exactly as if it were an
// independently connected light device.
type circuit struct {
	name       string
	guid       uuid.UUID
	outputPin  int
	buttonPin  int
	cmdTopic   string
	stateTopic string

	client mqtt.Client
	mu     sync.Mutex
	on     bool
}

func main() {
	broker := flag.String("broker", "tcp://localhost:1883", "MQTT broker address")
	backend := flag.String("backend", "http://localhost:3000", "backend base URL (serves /api/device/config)")
	chip := flag.String("chip", "", "this board's registered chip ID (WiFi STA MAC, e.g. AA:BB:CC:DD:EE:FF)")
	flag.Parse()

	if *chip == "" {
		log.Fatal("-chip is required (register it on a controller device in the UI, or via POST /api/devices/update)")
	}

	cfg, err := fetchConfig(*backend, *chip)
	if err != nil {
		log.Fatalf("fetching config for chip %s: %v", *chip, err)
	}

	controllerGUID, err := uuid.Parse(cfg.ControllerGUID)
	if err != nil {
		log.Fatalf("config has invalid controller GUID %q: %v", cfg.ControllerGUID, err)
	}

	envID := cfg.EnvironmentID
	circuits := make([]*circuit, 0, len(cfg.Circuits))
	for _, cc := range cfg.Circuits {
		g, err := uuid.Parse(cc.GUID)
		if err != nil {
			log.Fatalf("circuit %q has invalid GUID %q: %v", cc.Name, cc.GUID, err)
		}
		circuits = append(circuits, &circuit{
			name:       cc.Name,
			guid:       g,
			outputPin:  cc.OutputPin,
			buttonPin:  cc.ButtonPin,
			cmdTopic:   fmt.Sprintf("home/%d/device/%s/cmd", envID, g),
			stateTopic: fmt.Sprintf("home/%d/device/%s/state", envID, g),
		})
	}

	log.Printf("controller %s, env=%d, %d circuit(s):", controllerGUID, envID, len(circuits))
	for _, c := range circuits {
		log.Printf("  - %s (%s) out=GPIO%d btn=GPIO%d", c.name, c.guid, c.outputPin, c.buttonPin)
	}

	controllerClient, controllerStateTopic := connectController(*broker, envID, controllerGUID)
	byName := make(map[string]*circuit, len(circuits))
	for _, c := range circuits {
		connectCircuit(*broker, c)
		byName[c.name] = c
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	log.Println(`type "press" to simulate the controller's button, or "<circuit-name> on|off" to toggle a circuit (Ctrl+C to quit)`)
	go readCommands(controllerClient, controllerStateTopic, byName)

	<-sigCh
	log.Println("shutting down")

	offlinePayload, _ := json.Marshal(map[string]any{"online": false, "ts": nowUnix()})
	publishRetained(controllerClient, controllerStateTopic, offlinePayload)
	controllerClient.Disconnect(250)
	for _, c := range circuits {
		publishRetained(c.client, c.stateTopic, offlinePayload)
		c.client.Disconnect(250)
	}
}

// fetchConfig hits GET /api/device/config?chip=..., the same endpoint the
// generic firmware polls in claim mode.
func fetchConfig(backend, chip string) (*controllerConfig, error) {
	u, err := url.Parse(strings.TrimRight(backend, "/") + "/api/device/config")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("chip", chip)
	u.RawQuery = q.Encode()

	resp, err := http.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var cfg controllerConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return nil, fmt.Errorf("parsing response: %w", err)
	}
	return &cfg, nil
}

// connectController opens the controller's own MQTT connection and
// publishes its initial (unpressed) state. Controllers don't accept a cmd
// (see docs/architucture.md §8), so there's nothing to subscribe to.
func connectController(broker string, envID int64, guid uuid.UUID) (mqtt.Client, string) {
	stateTopic := fmt.Sprintf("home/%d/device/%s/state", envID, guid)
	offlinePayload, _ := json.Marshal(map[string]any{"online": false, "ts": nowUnix()})

	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID(fmt.Sprintf("sim-device-%s", guid)).
		SetAutoReconnect(true).
		SetWill(stateTopic, string(offlinePayload), 1, true).
		SetConnectRetry(true)

	client := mqtt.NewClient(opts)
	if token := client.Connect(); token.Wait() && token.Error() != nil {
		log.Fatalf("controller: connect failed: %v", token.Error())
	}
	log.Printf("controller: state topic: %s", stateTopic)

	publishControllerState(client, stateTopic, false)
	return client, stateTopic
}

func publishControllerState(client mqtt.Client, stateTopic string, pressed bool) {
	payload, _ := json.Marshal(controllerState{Type: "controller", Pressed: pressed, Online: true, Ts: nowUnix()})
	publishRetained(client, stateTopic, payload)
}

// connectCircuit opens a light circuit's own MQTT connection, publishes its
// initial state, and subscribes to its cmd topic.
func connectCircuit(broker string, c *circuit) {
	offlinePayload, _ := json.Marshal(map[string]any{"online": false, "ts": nowUnix()})

	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID(fmt.Sprintf("sim-device-%s", c.guid)).
		SetAutoReconnect(true).
		SetWill(c.stateTopic, string(offlinePayload), 1, true).
		SetConnectRetry(true)

	c.client = mqtt.NewClient(opts)
	if token := c.client.Connect(); token.Wait() && token.Error() != nil {
		log.Fatalf("circuit %s: connect failed: %v", c.name, token.Error())
	}
	log.Printf("%s: cmd topic:   %s", c.name, c.cmdTopic)
	log.Printf("%s: state topic: %s", c.name, c.stateTopic)

	c.publish()

	token := c.client.Subscribe(c.cmdTopic, 1, func(_ mqtt.Client, msg mqtt.Message) {
		var cmd lightCmd
		if err := json.Unmarshal(msg.Payload(), &cmd); err != nil {
			log.Printf("%s: ignoring malformed cmd on %s: %v", c.name, msg.Topic(), err)
			return
		}
		log.Printf("%s: received cmd: on=%v", c.name, cmd.On)
		c.setOn(cmd.On)
	})
	if token.Wait() && token.Error() != nil {
		log.Fatalf("circuit %s: subscribe to %s failed: %v", c.name, c.cmdTopic, token.Error())
	}
}

func (c *circuit) setOn(on bool) {
	c.mu.Lock()
	c.on = on
	c.mu.Unlock()
	c.publish()
}

func (c *circuit) publish() {
	c.mu.Lock()
	on := c.on
	c.mu.Unlock()
	payload, _ := json.Marshal(lightState{Type: "light", On: on, Online: true, Ts: nowUnix()})
	publishRetained(c.client, c.stateTopic, payload)
}

// readCommands lets the operator drive the simulated hardware by hand from
// stdin: "press" for the controller's own button, or "<circuit-name>
// on|off" to simulate a manual/physical toggle at that circuit.
func readCommands(controllerClient mqtt.Client, controllerStateTopic string, byName map[string]*circuit) {
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())

		if len(fields) == 1 && fields[0] == "press" {
			publishControllerState(controllerClient, controllerStateTopic, true)
			time.Sleep(150 * time.Millisecond)
			publishControllerState(controllerClient, controllerStateTopic, false)
			continue
		}

		if len(fields) >= 2 {
			name := strings.Join(fields[:len(fields)-1], " ")
			state := fields[len(fields)-1]
			c, ok := byName[name]
			if !ok {
				log.Printf("unknown circuit %q", name)
				continue
			}
			switch state {
			case "on":
				c.setOn(true)
				continue
			case "off":
				c.setOn(false)
				continue
			}
		}

		log.Println(`commands: "press", or "<circuit-name> on|off"`)
	}
	if err := scanner.Err(); err != nil {
		log.Printf("stdin scan error: %v", err)
	}
}

func publishRetained(client mqtt.Client, topic string, payload []byte) {
	token := client.Publish(topic, 1, true, payload)
	token.Wait()
	if err := token.Error(); err != nil {
		log.Printf("publish to %s failed: %v", topic, err)
	}
}

func nowUnix() int64 {
	return time.Now().Unix()
}
