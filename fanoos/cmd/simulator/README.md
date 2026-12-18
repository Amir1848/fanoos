# Device simulator

One process simulates an ESP32 and its configured MK601 relays without
contacting Tuya devices. Use a separate test environment and test keys.
Running the simulator alongside a real board on the same topics can
overwrite hardware state reports.

1. Run Mosquitto and the Go backend with the current schema.
2. Register a controller MAC in the environment editor. Link MK601 devices
   to it. Save a private address and a dummy 16-byte key for each.
3. From fanoos run `go run ./cmd/simulator -chip AA:BB:CC:DD:EE:FF` using
   that MAC. Override -backend and -broker if needed.
4. Toggle a relay in the UI or enter `<circuit-name> on` or
   `<circuit-name> off` on stdin. The UI should reflect the reported state.
   Ctrl+C publishes offline states and exits.
