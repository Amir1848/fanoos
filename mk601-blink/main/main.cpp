#include <Arduino.h>
#include <WiFi.h>
#include <LynkTuya.h>
#include <sys/time.h>
#include "config.h"

LynkTuyaDevice<TUYA_V35> relay(target, localKey);

bool setAndCheck(bool desired) {
  bool acknowledged = relay.setDps("1", desired, false);
  delay(1500);
  bool actual;
  if (!acknowledged || !relay.getRelayState(actual, "1", false) || actual != desired)
    return false;
  Serial.println(actual ? "ON verified" : "OFF verified");
  return true;
}

void blink() {
  bool initial;
  if (!relay.getRelayState(initial, "1", false)) {
    Serial.println("Cannot read DPS 1. Check IP, key and hotspot. No switch command sent.");
    return;
  }
  Serial.printf("Starting %s\n", initial ? "ON" : "OFF");
  for (int i = 0; i < 3; ++i) {
    if (!setAndCheck(!initial) || !setAndCheck(initial)) {
      Serial.println("Test stopped. Attempting to restore original state.");
      relay.closeConnection();
      Serial.println(setAndCheck(initial) ? "Restored" : "State unknown! Check relay manually.");
      return;
    }
  }
  Serial.println("PASS: 3 cycles, original state verified");
}

void setup() {
  Serial.begin(115200);
  // Approximate clock for a freshly built test on an isolated hotspot.
  timeval now{configuredAt, 0};
  settimeofday(&now, nullptr);
  WiFi.mode(WIFI_STA);
  WiFi.begin(ssid, password);
  WiFi.setSleep(false);
  while (WiFi.status() != WL_CONNECTED) {
    delay(1000);
    Serial.print('.');
  }
  Serial.print("ESP32 IP: ");
  Serial.println(WiFi.localIP());
  Serial.print("K601 IP: ");
  Serial.println(target);
  Serial.println("Send s for status or b to cycle the physical relay three times.");
}

void loop() {
  const int command = Serial.read();
  if (command == 's') {
    bool on;
    if (relay.getRelayState(on)) {
      Serial.println(on ? "Relay: ON" : "Relay: OFF");
    } else {
      Serial.println("Cannot read relay status.");
    }
    relay.closeConnection();
  } else if (command == 'b') {
    blink();
    relay.closeConnection();
    while (Serial.available()) Serial.read();
    Serial.println("Send s for status or b to repeat.");
  }
  delay(25);
}
