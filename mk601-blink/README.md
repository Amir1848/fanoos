# K601 relay test

For a classic ESP32 Dev Module and the Tuya 3.5 Mini switch K601.
Use a lamp or another load safe to cycle. A lost connection can leave the relay on.
Send lowercase s to print Relay: ON or Relay: OFF without switching.
Send lowercase b to blink. Each run toggles DPS 1 six times,
with a 1.5 second pause before each readback. A failure stops the sequence
and attempts to restore the initial state. Check the physical load if recovery fails.

1. Connect the ESP32 and identify its serial port with ls /dev/serial/by-id/.
2. From this folder, run ./test.sh /dev/ttyUSB0 with the correct port.
   This flashes the board and opens a 115200 baud monitor. No internet is required.
3. In a second terminal run nmcli connection up MK601-Hotspot. This may replace
   the laptop's Wi-Fi connection. Both devices must join the laptop hotspot.
   Disable any other access point broadcasting the same SSID.
4. Reset the ESP32 if needed. Wait for its IP, then send b. Look for
   "PASS: 3 cycles, original state verified". Exit with Ctrl+C.

The default IP comes from ~/devices.json. If the lease changed, pass the
new IP as a second argument to test.sh and reflash. The script reads credentials
from NetworkManager and ~/devices.json. Keep main/config.h and the firmware private.
The board uses configuration time as an approximate clock.

Run ./test.sh without arguments for an offline build with ~/esp/esp-idf v5.4.2.
The local components/arduino symlink points at the existing Arduino ESP32 3.2.1
core in ~/.platformio/packages/framework-arduinoespressif32. Keep that folder.
The vendored header and MIT license in main/lynk are from F1chter/LynkTuyaLocal
commit 43d18dae0499e11a5b4d664ead58f8ffc4187ad7.
