# Later decisions

## Android pairing and local key retrieval for Tuya relays

**Status — Deferred.** Revisit after testing one representative relay on the intended Wi-Fi network. No Android implementation has been approved.

### Goal

Let a user provision a stock Tuya relay from a phone and register it with Fanoos without requiring a VPN on the Fanoos server. The existing dashboard lookup remains separate.

### Proposed workflow

1. Open **Add Tuya Relay** in a native Android app and put the relay into pairing mode.
2. Use the Tuya Smart App SDK to authenticate and request a cloud pairing token. Use the phone's VPN if needed.
3. Enter the home Wi-Fi credentials on the phone. Provision the relay over its Wi-Fi access point or via Bluetooth if the model supports it. Keep the Wi-Fi password out of Fanoos and logs.
4. Wait for the relay to join Wi-Fi and activate with Tuya Cloud. The phone's VPN does not automatically route the relay's traffic.
5. Check whether the Android SDK returns a usable device ID and local key for this model and account.
6. Ask the user to confirm the target Fanoos environment. Send the device details over authenticated HTTPS to a proposed Go registration endpoint. Never log the key.

### Proof of concept and decision criteria

Try Kotlin and Jetpack Compose with a registered Tuya SDK app. Record the relay model, firmware, SDK version and pairing method. Test phone access to Tuya, the relay and Fanoos while the VPN is active. Verify the relay can activate on the target network independently.

Confirm the key works with a read-only LAN status request while internet access is disconnected. Repeat after re-pairing to check whether the key changes. Record outcomes without credentials. If activation or key retrieval fails, document the blocker before investing in a full app.

### Decisions to revisit

- Which relay models, pairing modes and Tuya account types should Fanoos support?
- Are the SDK registration, licensing and account requirements acceptable?
- How should Fanoos authorize registration, protect keys in PostgreSQL and handle replacement or removal? If phone storage is needed, use Android Keystore to protect encryption keys.
- How would local relay control integrate with the existing MQTT architecture while preserving manual operation and offline reliability?

### References

See Tuya's [Wi-Fi AP pairing guide](https://developer.tuya.com/en/docs/app-development/extension-activator-ap?id=Kcy3878yku80y) and [device management reference](https://developer.tuya.com/en/docs/app-development/devicemanage?id=Ka6ki8r2rfiuu).
