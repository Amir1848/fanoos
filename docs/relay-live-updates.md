# Live relay updates for Fanoos

Proposed implementation order. First prove that the MK601 reports physical changes to the ESP32 without repeated status queries. Then deliver confirmed state to the browser over Server-Sent Events (SSE). Keep the existing HTTP command API and MQTT topics.

Today a manual change can wait roughly five seconds for the ESP32 and another three seconds for the browser, plus network and processing time. A website command also has a fixed 1.5-second readback delay. Measure these paths separately.

## Phase 1 — MK601 to ESP32

### 1. Prove push support with one real relay

- [ ] Use the current pure C [LynkTuyaLocal port](../firmware/controller/main/lynk_tuya.c) and the [upstream StatusPush example](https://github.com/F1chter/LynkTuyaLocal/tree/43d18dae0499e11a5b4d664ead58f8ffc4187ad7/examples/StatusPush). Keep the existing MAC-based configuration, relay IP and local key. Leave the browser unchanged.
- [ ] Open TCP port 6668, complete the Tuya 3.5 handshake once and query DPS 1 once with command `0x10`. Keep the socket, session key and sequence counter. Send heartbeat `0x09` roughly every 10 seconds and check its reply.
- [ ] Disable periodic status requests during this experiment. Log monotonic timestamps, command IDs, Boolean DPS 1 changes, heartbeats and reconnects. Never log keys or decrypted frames.
- [ ] With a safe test load, toggle the physical switch 20 times, allowing each change to settle. Include changes after 10 minutes idle. Verify each transition in the ESP32 log and on the relay MQTT state topic. Check for unsolicited `0x08` frames carrying DPS 1. The website still polls in this phase.

**Decision point.** If the relay misses changes or sends only unrelated data points, capture the observed frame types and repeat the test with no other Tuya clients connected. Keep bounded status polling for incompatible devices. Do not remove the working fallback on the assumption that every firmware supports push.

### 2. Integrate persistent sessions into the gateway

- [ ] In `main/lynk_tuya.c` and its header, split the current single exchange into connect, receive, send, heartbeat and close operations. Replace the code that skips unexpected frames with a dispatcher that processes pushes even while awaiting a command reply. Handle partial and consecutive frames, reject failed authentication and ignore absent or non-Boolean DPS 1.
- [ ] In [main.c](../firmware/controller/main/main.c), give each relay an independent session and reconnect timer. Use a single socket owner with bounded waits and a command queue. Avoid blocking healthy relays while another connects or times out. Check free heap and socket use before increasing relay count. The current build allows 10 sockets total, including MQTT and other network activity.
- [ ] Keep non-retained MQTT commands and retained state. Publish a fresh snapshot after connection or MQTT recovery, then publish changes in power or availability. On session loss, publish offline without inventing an OFF state. Retry with capped exponential backoff and jitter. Discard expired commands and never replay a write on reconnect.
- [ ] Replace the blocking 1.5-second sleep with a confirmation deadline. A write ACK alone cannot confirm the relay state. Accept a matching post-command DPS report, otherwise query once at the deadline and publish the actual result. Handle a conflicting physical change without automatically forcing the requested state again.
- [ ] Extend the [host tests](../firmware/controller/tests/) for push before ACK, push during heartbeat, missing push, duplicate frames, fragmented reads, disconnects and reconnects. Run `tests/run.sh` and `./test.sh` from `firmware/controller`.

**Phase 1 exit test.** On the real MK601, verify both physical and MQTT-driven changes, an idle period, relay power loss, Wi-Fi loss and broker restart. Confirm recovery without reflashing, no unintended switching and no five-second status queries on a healthy push-capable relay. With two relays, disconnect one and verify that the other keeps responding. Record any untested cases.

## Phase 2 — Fanoos server to browser

### 3. Stream committed state from Go

- [ ] Add `GET /api/devices/events?environmentId=…` behind the existing device permissions and session checks. Validate environment access and filter every snapshot and event. Keep `POST /api/devices/command/light` for commands and the existing state GETs for fallback.
- [ ] In [device/service.go](../fanoos/internal/app/device/service.go), notify subscribers after successful PostgreSQL writes. Use the same effective state as the existing APIs, including the `relay_states` view. Controller disconnects and recovery must update linked relays even when they send no new messages.
- [ ] For the current single Go instance, use bounded per-client queues. Subscribe before loading the snapshot, buffer changes during loading and reconcile affected devices from PostgreSQL before streaming live events. Disconnect slow consumers so they reconnect to a fresh snapshot. Never block the MQTT handler on browser writes.
- [ ] Send a `snapshot` on every connection and `state` events thereafter. Include environment ID, device ID, device type, known, online, timestamp and relay on/off when known. Exclude credentials. Use stream ordering rather than second-resolution device timestamps to resolve rapid changes.
- [ ] Reuse the assistant SSE flushing pattern. Disable response buffering and caching, send keepalive comments, and release subscriptions on disconnect or session expiry. Test proxy behavior, concurrent browsers, reconnects and cross-environment isolation.

### 4. Switch both Angular views to SSE

- [ ] Build one shared Angular service using same-origin EventSource with the session cookie. Share one active stream per environment per tab. Close it on logout, environment change or last unsubscribe. Refresh the snapshot on resume and reconnect. Handle expired sessions explicitly because EventSource bypasses Angular's HTTP interceptor.
- [ ] Replace the three-second timers in the environment editor and mobile home. Apply snapshots and changes by device ID. Keep pending commands visually distinct from confirmed state. Do not let a late HTTP success overwrite a newer physical change.
- [ ] Only enable fallback polling during a sustained stream outage. Stop it and cancel stale requests as soon as a fresh snapshot arrives. Preserve manual refresh.

**Phase 2 exit test.** Open admin and mobile views simultaneously. Toggle physically and from each browser. Both should converge to the actual relay state without recurring status GETs. Test a sleeping phone, a server restart, environment switching, a failed command and a disconnected gateway.

## Pilot measurements

Record physical-switch-to-MQTT, MQTT-to-browser and end-to-end delay separately. Use one observer clock or video for end-to-end timing. An optimistic toggle is not confirmation. Compare median and 95th percentile over at least 50 changes against the original build. Target under one second at the 95th percentile for physical changes on a healthy LAN, with zero missed final states or unintended activations. Report fallback and reconnect timings separately.
