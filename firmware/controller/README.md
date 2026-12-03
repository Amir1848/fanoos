# ESP32 Controller Firmware — generic build

One firmware for every controller board. There is no per-device code and no
generated sketch anymore: the board fetches its configuration (environment
ID, controller GUID, light circuits, GPIO pins) from the backend at boot and
caches it in flash (NVS). Implements the MQTT contract documented in
[`docs/architucture.md`](../../docs/architucture.md) §8 — the backend talks to real
hardware exactly as it talks to `cmd/simulator`.

Provisioning design: [`docs/plans/config-driven-firmware.md`](../../docs/plans/config-driven-firmware.md).

## How a board gets configured (first boot)

1. Open `controller.ino`, edit the **USER CONFIGURATION** block (WiFi SSID +
   password, MQTT broker host/port, backend URL), and flash it — this is the
   only edit ever needed.
2. Open the serial monitor at 115200. With no stored config the board enters
   **claim mode**: it prints its own MAC ("chip id"), blinks the built-in
   LED, and polls `GET /api/device/config` every 10 s.
3. Register that MAC on a controller device in the Fanoos UI (environment
   editor → controller details → chip id), or via
   `POST /api/devices/update` with `chipId` set.
4. Within one poll the board fetches its config, saves it to NVS, and
   reboots into normal operation.

## Factory reset

Hold the controller button (GPIO 4) while powering the board for ~5 s: the
stored config is wiped and the board re-enters claim mode. Releasing earlier
keeps the config. A normal boot (button released at power-on) skips the wait
entirely.

## Hardware

- ESP32 dev board (any variant with enough free GPIOs).
- One momentary pushbutton for the controller (pin comes from the config;
  default GPIO 4, INPUT\_PULLUP, active LOW).
- Per light circuit (pins come from the config's deterministic pin plan):
  - One push-to-toggle button — optional, leave unwired if unused.
  - One light output.

Default pin plan (served by the backend, stable per circuit order — see the
wiring view in the UI):

| Circuit | Output GPIO | Button GPIO | Notes                          |
| ------- | ----------- | ----------- | ------------------------------ |
| 1       | 2           | 5           | Output = built-in LED (test with no wiring) |
| 2       | 25          | 26          |                                |
| 3       | 27          | 14          |                                |
| 4       | 13          | 23          |                                |
| 5       | 22          | 21          |                                |
| 6       | 19          | 18          |                                |
| 7       | 17          | 16          |                                |
| 8       | 33          | 32          | Max 8 circuits per board       |

Controller button: GPIO 4. Buttons idle HIGH (internal pull-up); a press
pulls them LOW.

Each circuit carries its own polarity in `activeHigh`: `true` for LEDs
(HIGH = on), `false` for active-LOW relay modules (LOW = on). Circuit 1 on
the built-in LED is active-HIGH.

## Configuration (USER CONFIGURATION block)

```cpp
static const char* WIFI_SSID     = "YOUR_WIFI_SSID";
static const char* WIFI_PASSWORD = "YOUR_WIFI_PASSWORD";
static const char* MQTT_BROKER_HOST = "192.168.1.10";  // broker's LAN IP
static const uint16_t MQTT_BROKER_PORT = 1883;
static const char* BACKEND_URL = "http://192.168.1.10:3000";
```

Use the **LAN IP of the machine running Mosquitto and the backend** (`docker
compose up`), not `localhost` — that would resolve to the ESP32 itself.

## Flash

1. Install [Arduino IDE](https://www.arduino.cc/en/software) or use
   `arduino-cli`.
2. Add ESP32 board support (Boards Manager → search "esp32").
3. Install via Library Manager: **PubSubClient** (Nick O'Leary) and
   **ArduinoJson** (Benoit Blanchon, 7.x).
4. Open `controller.ino`, select your ESP32 board + port, upload.

## Behavior

- On boot: loads config from NVS. If absent → claim mode (see above).
- Connects WiFi, then MQTT with a Last Will of `{"online":false}` on the
  controller's state topic. Once connected, publishes `online:true` for the
  controller and every light (retained), and subscribes to each light's
  `cmd` topic.
- Controller button press → emits the momentary `pressed:true` →
  `pressed:false` transition (150 ms pulse, same as `cmd/simulator`).
- Light toggle button → flips the light locally and publishes the new
  state. Local action always wins and works even with the network down
  (per project principle: manual control has priority). The cached NVS
  config means the board also keeps running offline.
- Light `cmd` `{"on":bool}` from the backend → drives the light and
  publishes the resulting state.
- Config changes made in the UI apply on the next reboot (v1).

## Time source

`ts` in payloads uses NTP (`pool.ntp.org`) with a fallback to
seconds-since-boot if NTP hasn't synced. The backend treats `ts` as a freshness
hint, not a validated value, so either is acceptable.
