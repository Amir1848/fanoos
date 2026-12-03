# Device Simulator

Stands in for real ESP32 hardware. Speaks the MQTT topic/payload contract
documented in [`docs/architucture.md`](../../../docs/architucture.md) §8, so backend MQTT
integration can be developed and tested without hardware.

One process simulates one physical controller board: it reports its own
`press` events, and drives every light circuit wired to it — applying `cmd`
messages from the backend and reporting each circuit's resulting state.

Like the generic firmware, it identifies itself by a registered chip ID and
fetches its config from `GET /api/device/config` at startup — the same
provisioning path a physical board uses (see
[`docs/plans/config-driven-firmware.md`](../../../docs/plans/config-driven-firmware.md)). It never
touches the database directly.

## Run a local broker

```sh
docker compose up mosquitto
```

## Register a chip ID on a controller device

The simulator needs a controller `devices` row with a `chip_id` set. Do it
from the environment editor (controller details → chip id field) or via the
API:

```sh
curl -X POST localhost:3000/api/devices/update \
  -H 'Content-Type: application/json' \
  -d '{"id": <controller id>, "environmentId": <env id>, "deviceType": 2, "name": "کنترلر 1", "chipId": "AA:BB:CC:DD:EE:FF", "positionX": 0, "positionY": 0, "rotation": 0}'
```

Any MAC spelling works (`aabbccddeeff`, `aa-bb-…`); it is normalized to
uppercase colon-separated form.

## Wire a light to a controller

A light only gets simulated if there's a `device_links` row linking it to
the controller (`link_type=1` toggle). Create one from the environment
editor's link mode (click "حالت اتصال سیم", then click the controller and
the light) or via the API:

```sh
curl -X POST localhost:3000/api/device-links/create \
  -H 'Content-Type: application/json' \
  -d '{"sourceDeviceId": <controller id>, "targetDeviceId": <light id>, "linkType": 1}'
```

## Run a simulated controller

```sh
go run ./cmd/simulator -chip AA:BB:CC:DD:EE:FF
```

- `-chip` must match a registered controller device. The environment ID and
  every linked circuit come from the config endpoint automatically.
- `-backend` defaults to `http://localhost:3000`.
- `-broker` defaults to `tcp://localhost:1883`.
- Each linked light circuit gets its own `cmd`/`state` topics, exactly as if
  it were an independently connected light device (its own MQTT connection
  and Last Will, so it reports offline if the process dies uncleanly).

At the prompt, type:

- `press` + Enter — the controller's own momentary `pressed:true` →
  `pressed:false` transition.
- `<circuit-name> on` / `<circuit-name> off` + Enter — simulate a manual
  toggle at that circuit (`<circuit-name>` is the light's `devices.name`).

There is no backend-side mediation of `device_links` yet (e.g. turning a
`toggle`-linked controller's `press` into a `cmd` on its linked light) —
until that exists, drive it manually with `mosquitto_pub`/`mosquitto_sub`.
