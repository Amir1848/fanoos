# ESP32 Controller Firmware

The classic ESP32 bridges Fanoos to MK601 relays over Tuya LAN 3.5 (DPS 1).
Use a trusted private network. HTTP carries relay keys unencrypted,
and the development MQTT broker permits anonymous access. Keep the firmware
binary and main/settings.h private.

## Setup

1. Use a fresh PostgreSQL schema with the revised migration 000023. Start
   Fanoos on port 3000 and Mosquitto on 1883. Both must be reachable from
   the board. Put the board and relays on the same LAN. Reserve relay IPs.
2. In firmware/controller copy main/settings.example.h to main/settings.h.
   Set Wi-Fi, SERVER_HOST (host only, e.g. 10.42.0.1 for a laptop hotspot)
   and register the MAC printed at startup.
3. The application uses native ESP-IDF 5.4.2 C APIs. From firmware/controller
   run `source ~/esp/esp-idf/export.sh`, then `idf.py build`. Run
   `idf.py -p /dev/ttyUSB0 flash monitor` to flash and view serial logs.
   Exit the monitor with Ctrl+]. Run `tests/run.sh` for host protocol tests.
4. Copy the printed Wi-Fi MAC into the ESP32
   controller in the environment editor. The board retries until registered.
5. Link each MK601 to the controller. Select the controller and enter
   each relay's private IPv4 address and 16-byte local
   key. Save. Empty password fields keep existing credentials. Leave both
   fields empty for a new relay to skip it. Restart after changing assignments.
6. Verify the configured relay count and ON/OFF readbacks in the monitor.
   Toggle a safe load in Fanoos, then use its physical switch and check
   that the app follows. A failed read reports offline and preserves last state.

Configuration is fetched at boot and kept in RAM. The server supplies the
clock. The HTTP response limit is 16 KiB. Polling is sequential, approximately
every five seconds per relay, so unreachable devices can delay other reads.
MQTT reconnects resubscribe and refresh actual states. Commands are never
replayed from retained messages.

## Tuya implementation

[lynk_tuya.c](main/lynk_tuya.c) ports the Tuya 3.5 subset of
[LynkTuyaLocal](https://github.com/F1chter/LynkTuyaLocal/tree/43d18dae0499e11a5b4d664ead58f8ffc4187ad7)
from the [blink project's header](../../mk601-blink/main/lynk/LynkTuya.h).
The MIT license is in main/LICENSE.LynkTuyaLocal. No Arduino runtime is required.

The port follows handshake commands 3, 4 and 5, then starts session frames at
sequence 3. As in the blink test, a DPS 1 write waits for command 13's ACK
and queries command 16 on the same connection after 1.5 seconds. An intervening
push cannot confirm the write. Only the readback becomes MQTT state.

The port uses random challenges and per-frame IVs, checks GCM authentication
and the challenge proof, and parses Boolean DPS values with cJSON. Host tests
use a socket pair and a Python peer (cryptography) with synthetic keys. They
do not contact a relay. Verify on a safe test load before relying on the board.
