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
clock. The HTTP response limit is 16 KiB. Each configured relay gets a
FreeRTOS task, a one-entry desired-state queue and a persistent TCP socket.
Check free heap and socket capacity before scaling up. The default 10 sockets
are shared with MQTT and other network services.

## Check physical switch updates

1. After boot, expect `QUERY 0x10 ON` or `QUERY 0x10 OFF` and a connection
   message. A broker reconnect also triggers a snapshot. Watch for
   `heartbeat 0x09 OK` approximately every ten seconds.
2. With no browser commands in flight, operate the wall switch. Look for
   `Relay 1 PUSH 0x08 ON` and `Relay 1 PUSH 0x08 OFF`. These lines identify
   unsolicited reports. An initial query or a website toggle alone does not
   prove that the relay supports manual push notifications.
3. Repeat after ten minutes idle. Test a relay restart and a broker restart.
   Expect a new snapshot without repeating a previous command. Compare
   serial timestamps with the retained MQTT state and the visible browser.
4. If manual changes never reach the log, record the firmware version and
   heartbeat behavior. To enable fallback queries for this test board, add
   `#define RELAY_FALLBACK_MS 5000` to main/settings.h and reflash.
   The default is zero so periodic queries cannot mask missing pushes.

## Tuya implementation

[lynk_tuya.c](main/lynk_tuya.c) ports the Tuya 3.5 subset of
[LynkTuyaLocal](https://github.com/F1chter/LynkTuyaLocal/tree/43d18dae0499e11a5b4d664ead58f8ffc4187ad7)
from the [blink project's header](../../mk601-blink/main/lynk/LynkTuya.h).
The MIT license is in main/LICENSE.LynkTuyaLocal. No Arduino runtime is required.

The port follows handshake commands 3, 4 and 5, then starts session frames at
sequence 3. Like LynkTuyaLocal's StatusPush example it handles command 8 while
idle and while waiting for replies. A matching push confirms a DPS 1 write.
Without one, a single status query runs after 1.5 seconds. An ACK alone never
sets state. Reconnects use jittered backoff and discard queued commands.
MQTT reports state changes and availability, plus snapshots after reconnect.

The port uses random challenges and per-frame IVs, checks GCM authentication
and the challenge proof, and parses Boolean DPS values with cJSON. Host tests
use a socket pair and a Python peer (cryptography) with synthetic keys. They
do not contact a relay. Verify on a safe test load before relying on the board.
