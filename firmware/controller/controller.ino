/*
 * Fanoos ESP32 controller firmware — generic build.
 *
 * There is ONE firmware for every controller board. No device identity is
 * hardcoded: at boot the board loads its configuration (environment ID,
 * controller GUID, light circuits, GPIO pins) from NVS. If nothing is
 * stored yet it enters CLAIM MODE: it prints its own MAC on the serial
 * monitor and polls the backend's device-config API until the installer
 * registers that MAC on a controller device in the Fanoos UI. The fetched
 * config is saved and the board reboots into normal operation.
 *
 * Register the MAC shown on serial in the environment editor (controller
 * details → chip id). See docs/architucture.md §7.
 *
 * After configuration, one board plays two roles over a single MQTT
 * connection:
 *   - the controller itself (reports momentary button "press" events)
 *   - every light circuit wired to it (drives its light, accepts cmd, reports state)
 *
 * Speak exactly the contract in docs/architucture.md §8:
 *   state: home/{env}/device/{guid}/state  (retained, QoS 1)
 *   cmd:    home/{env}/device/{guid}/cmd
 * Last Will on the controller's state topic reports the whole board offline.
 *
 * Local control (physical buttons, relay outputs) keeps working when the
 * network is down — manual operation always has priority, and the cached
 * NVS config means the board keeps running offline.
 *
 * Libraries (Arduino Library Manager):
 *   - PubSubClient by Nick O'Leary
 *   - ArduinoJson by Benoit Blanchon (7.x)
 */

#include <WiFi.h>
#include <PubSubClient.h>
#include <HTTPClient.h>
#include <Preferences.h>
#include <ArduinoJson.h>
#include <esp_mac.h>
#include <time.h>

// ============================================================================
//  USER CONFIGURATION — edit these to match your network
// ============================================================================
static const char* WIFI_SSID     = "YOUR_WIFI_SSID";
static const char* WIFI_PASSWORD = "YOUR_WIFI_PASSWORD";

// Address of the Mosquitto broker the backend talks to.
// For a local docker-compose broker on the same machine, use the host PC's
// LAN IP (not "localhost" — that's the ESP32 itself).
static const char* MQTT_BROKER_HOST = "192.168.1.10";
static const uint16_t MQTT_BROKER_PORT = 1883;

// Address of the Fanoos backend serving GET /api/device/config
// (the same host:port you open the web UI on).
static const char* BACKEND_URL = "http://192.168.1.10:3000";
// ============================================================================

// Max circuits must match the backend pin plan (deviceconfig.MaxCircuits).
static const uint8_t MAX_CIRCUITS = 8;
static const uint32_t CFG_VERSION = 1;

// ---------------------------------------------------------------------------
//  Runtime configuration (filled from NVS / the device-config API)
// ---------------------------------------------------------------------------
struct Circuit {
  String guid;
  String name;
  uint8_t lightPin;     // output that drives the light
  bool    activeHigh;   // true: HIGH = on (LED); false: LOW = on (relay)
  uint8_t buttonPin;    // local toggle button (INPUT_PULLUP)
  bool    on;
  bool    lastPublishedOn;
};

static Circuit CIRCUITS[MAX_CIRCUITS];
static uint8_t CIRCUIT_COUNT = 0;

static String ENVIRONMENT_ID;
static String CONTROLLER_GUID;
static uint8_t CONTROLLER_BUTTON_PIN = 4;

static const char* WIFI_HOSTNAME = "fanoos-controller";

static const uint32_t DEBOUNCE_MS         = 50;
static const uint32_t CONTROLLER_PULSE_MS = 150;   // matches cmd/simulator
static const uint32_t MQTT_RECONNECT_MS   = 2000;
static const uint32_t CLAIM_POLL_MS       = 10000; // config poll while claiming

// ---------------------------------------------------------------------------
//  NVS-backed config storage
// ---------------------------------------------------------------------------
static Preferences prefs;
static const char* CFG_NS  = "fanoos";
static const char* CFG_KEY = "cfg";
static const char* CFG_VER_KEY = "cfgv";

static WiFiClient   net;
static PubSubClient mqtt(net);

// Cached time so NTP failure doesn't break reporting.
static uint32_t nowUnix() {
  return (uint32_t)time(nullptr);
}

static uint32_t bootEpochOverride() {
  // Fallback when NTP hasn't synced yet: pretend boot was unix 0 + elapsed.
  return millis() / 1000;
}

static uint32_t tsNow() {
  uint32_t t = nowUnix();
  return t > 1700000000 ? t : bootEpochOverride();
}

// ---------------------------------------------------------------------------
//  Config parsing: one JSON document from the backend fills the globals.
//  Shape (deviceconfig.ControllerConfigDTO):
//    {"environmentId":4,"controllerGuid":"...","controllerButtonPin":4,
//     "circuits":[{"guid":"...","name":"...","outputPin":2,
//                  "buttonPin":5,"activeHigh":true}, ...]}
// ---------------------------------------------------------------------------
static bool parseConfig(const String& body) {
  JsonDocument doc;
  DeserializationError err = deserializeJson(doc, body);
  if (err) {
    Serial.printf("[cfg] JSON parse failed: %s\n", err.c_str());
    return false;
  }

  long envId      = doc["environmentId"] | 0L;
  String ctrlGuid = doc["controllerGuid"] | String("");
  uint8_t btnPin  = doc["controllerButtonPin"] | (uint8_t)CONTROLLER_BUTTON_PIN;

  if (envId <= 0 || ctrlGuid.length() != 36) {
    Serial.println("[cfg] config rejected: bad environmentId or controllerGuid");
    return false;
  }

  JsonArray arr = doc["circuits"].as<JsonArray>();
  if (arr.isNull()) {
    Serial.println("[cfg] config rejected: missing circuits array");
    return false;
  }
  if (arr.size() > MAX_CIRCUITS) {
    Serial.printf("[cfg] config rejected: %u circuits > max %u\n",
                  (unsigned)arr.size(), (unsigned)MAX_CIRCUITS);
    return false;
  }

  uint8_t i = 0;
  for (JsonObject c : arr) {
    String guid = c["guid"] | String("");
    if (guid.length() != 36) {
      Serial.printf("[cfg] config rejected: circuit %u has bad guid\n", (unsigned)i);
      return false;
    }
    CIRCUITS[i].guid       = guid;
    CIRCUITS[i].name       = c["name"] | String("");
    CIRCUITS[i].lightPin   = c["outputPin"] | (uint8_t)255;
    CIRCUITS[i].buttonPin  = c["buttonPin"] | (uint8_t)255;
    CIRCUITS[i].activeHigh = c["activeHigh"] | false;
    CIRCUITS[i].on         = false;
    CIRCUITS[i].lastPublishedOn = false;
    if (CIRCUITS[i].lightPin > 39 || CIRCUITS[i].buttonPin > 39) {
      Serial.printf("[cfg] config rejected: circuit %u has invalid pin\n", (unsigned)i);
      return false;
    }
    i++;
  }

  ENVIRONMENT_ID  = String(envId);
  CONTROLLER_GUID = ctrlGuid;
  CONTROLLER_BUTTON_PIN = btnPin;
  CIRCUIT_COUNT   = i;
  return true;
}

static bool loadStoredConfig() {
  prefs.begin(CFG_NS, true);
  String ver = prefs.getString(CFG_VER_KEY, "");
  String cfg = prefs.getString(CFG_KEY, "");
  prefs.end();

  if (ver != String(CFG_VERSION) || cfg.isEmpty()) {
    return false;
  }
  if (!parseConfig(cfg)) {
    Serial.println("[cfg] stored config is corrupt — clearing it");
    prefs.begin(CFG_NS, false);
    prefs.clear();
    prefs.end();
    return false;
  }
  return true;
}

// ---------------------------------------------------------------------------
//  MQTT payloads are tiny; snprintf keeps the runtime dependency-light.
// ---------------------------------------------------------------------------
static void sendControllerState(bool pressed) {
  char topic[96];
  char payload[160];
  snprintf(topic, sizeof(topic), "home/%s/device/%s/state",
           ENVIRONMENT_ID.c_str(), CONTROLLER_GUID.c_str());
  snprintf(payload, sizeof(payload),
           "{\"type\":\"controller\",\"pressed\":%s,\"online\":true,\"ts\":%lu}",
           pressed ? "true" : "false",
           (unsigned long)tsNow());
  mqtt.publish(topic, payload, true);   // retained
}

static void sendCircuitState(Circuit& c) {
  char topic[96];
  char payload[160];
  snprintf(topic, sizeof(topic), "home/%s/device/%s/state",
           ENVIRONMENT_ID.c_str(), c.guid.c_str());
  snprintf(payload, sizeof(payload),
           "{\"type\":\"light\",\"on\":%s,\"online\":true,\"ts\":%lu}",
           c.on ? "true" : "false",
           (unsigned long)tsNow());
  mqtt.publish(topic, payload, true);   // retained
  c.lastPublishedOn = c.on;
}

static void applyLight(Circuit& c) {
  // active-HIGH:  on -> HIGH   (LED)
  // active-LOW :  on -> LOW    (most relay modules)
  digitalWrite(c.lightPin, (c.on == c.activeHigh) ? HIGH : LOW);
}

// ---------------------------------------------------------------------------
//  MQTT
// ---------------------------------------------------------------------------
static void onMqttMessage(char* topic, byte* payload, unsigned int len) {
  // Look for the light's GUID inside the cmd topic it subscribed to.
  for (uint8_t i = 0; i < CIRCUIT_COUNT; i++) {
    Circuit& c = CIRCUITS[i];

    char cmdTopic[96];
    snprintf(cmdTopic, sizeof(cmdTopic),
             "home/%s/device/%s/cmd", ENVIRONMENT_ID.c_str(), c.guid.c_str());
    if (strcmp(topic, cmdTopic) != 0) continue;

    // Body looks like:  {"on":true}   or   {"on":false}
    // Find "on" then read the next token after ':'.
    char buf[64];
    if (len >= sizeof(buf)) len = sizeof(buf) - 1;
    memcpy(buf, payload, len);
    buf[len] = '\0';

    char* p = strstr(buf, "\"on\"");
    if (!p) return;
    p = strchr(p + 4, ':');
    if (!p) return;
    p++;
    while (*p == ' ' || *p == '\t') p++;

    bool target = (*p == 't');   // "true"
    c.on = target;
    applyLight(c);
    Serial.printf("[cmd] %s -> on=%s\n", c.name.c_str(), c.on ? "true" : "false");
    sendCircuitState(c);
    return;
  }
}

static void subscribeCircuits() {
  for (uint8_t i = 0; i < CIRCUIT_COUNT; i++) {
    Circuit& c = CIRCUITS[i];
    char cmdTopic[96];
    snprintf(cmdTopic, sizeof(cmdTopic),
             "home/%s/device/%s/cmd", ENVIRONMENT_ID.c_str(), c.guid.c_str());
    mqtt.subscribe(cmdTopic);
  }
}

static void announceAllOnline() {
  sendControllerState(false);
  for (uint8_t i = 0; i < CIRCUIT_COUNT; i++) {
    sendCircuitState(CIRCUITS[i]);
  }
}

static bool connectMqtt() {
  // Unique client id from the controller GUID's first token
  // ("esp32-e1095eea" for "e1095eea-0c1f-...").
  String clientId = String("esp32-") + CONTROLLER_GUID.substring(0, CONTROLLER_GUID.indexOf('-'));

  char willTopic[96];
  char willPayload[64];
  snprintf(willTopic, sizeof(willTopic),
           "home/%s/device/%s/state", ENVIRONMENT_ID.c_str(), CONTROLLER_GUID.c_str());
  snprintf(willPayload, sizeof(willPayload),
           "{\"online\":false,\"ts\":%lu}", (unsigned long)tsNow());

  Serial.printf("[mqtt] connecting to %s:%u as %s ...\n",
                MQTT_BROKER_HOST, MQTT_BROKER_PORT, clientId.c_str());
  bool ok = mqtt.connect(clientId.c_str(),
                         nullptr, nullptr,       // no user/pass (broker allows anonymous)
                         willTopic, 1, true, willPayload);
  if (ok) {
    Serial.println("[mqtt] connected");
  } else {
    Serial.printf("[mqtt] connect failed, state=%d\n", mqtt.state());
  }
  return ok;
}

// ---------------------------------------------------------------------------
//  Buttons
// ---------------------------------------------------------------------------
static bool edgeLow(bool& last, bool reading) {
  bool fell = (last && !reading);
  last = reading;
  return fell;
}

// Controller button = momentary: edge -> publish pressed:true, pulse, then false.
static bool controllerBtnLast = true;       // pull-up: idle = HIGH
static bool controllerPulsing = false;
static uint32_t controllerPulseStart = 0;

static void readControllerButton() {
  bool reading = digitalRead(CONTROLLER_BUTTON_PIN) == LOW;
  bool fell    = edgeLow(controllerBtnLast, reading);
  if (!fell) return;

  sendControllerState(true);
  controllerPulsing = true;
  controllerPulseStart = millis();
}

static void tickControllerPulse() {
  if (!controllerPulsing) return;
  if (millis() - controllerPulseStart < CONTROLLER_PULSE_MS) return;
  sendControllerState(false);
  controllerPulsing = false;
}

// Light toggle button = push-on / push-off: edge toggles the light.
struct ButtonDebounce {
  bool last;
  uint32_t lastChange;
};
static ButtonDebounce circuitBtn[MAX_CIRCUITS] = {};

static void readCircuitButtons() {
  uint32_t now = millis();
  for (uint8_t i = 0; i < CIRCUIT_COUNT; i++) {
    Circuit& c = CIRCUITS[i];
    ButtonDebounce& db = circuitBtn[i];
    bool reading = digitalRead(c.buttonPin) == LOW;
    if (reading == db.last) continue;
    if (now - db.lastChange < DEBOUNCE_MS) continue;
    db.last = reading;
    db.lastChange = now;
    if (!reading) continue;            // only toggle on press (HIGH->LOW edge)

    c.on = !c.on;
    applyLight(c);                     // local action always wins — works offline
    if (mqtt.connected()) {
      sendCircuitState(c);
    }
  }
}

// ---------------------------------------------------------------------------
//  WiFi
// ---------------------------------------------------------------------------
static uint32_t lastWifiAttempt = 0;

static void connectWifi() {
  if (WiFi.status() == WL_CONNECTED) return;
  uint32_t now = millis();
  // Don't call WiFi.begin() every loop — restarting mid-handshake causes the
  // "connects then disconnects" cycle. Throttle like the MQTT reconnect.
  if (now - lastWifiAttempt < 5000) return;
  lastWifiAttempt = now;
  Serial.printf("[wifi] connecting to \"%s\" ...\n", WIFI_SSID);
  WiFi.hostname(WIFI_HOSTNAME);
  WiFi.disconnect();
  WiFi.begin(WIFI_SSID, WIFI_PASSWORD);
}

// ---------------------------------------------------------------------------
//  Claim mode: no stored config. Poll the
//  backend's device-config API every CLAIM_POLL_MS until this board's MAC
//  is registered on a controller device; then store the config and reboot.
// ---------------------------------------------------------------------------
static bool readStationMac(char (&address)[18]) {
  uint8_t mac[6] = {};
  esp_err_t result = esp_read_mac(mac, ESP_MAC_WIFI_STA);
  if (result != ESP_OK) {
    Serial.printf("[boot] could not read the Wi-Fi station MAC: %s\n", esp_err_to_name(result));
    return false;
  }
  if (!(mac[0] | mac[1] | mac[2] | mac[3] | mac[4] | mac[5])) {
    Serial.println("[boot] Wi-Fi station MAC is all zeros");
    return false;
  }
  snprintf(address, sizeof(address), "%02X:%02X:%02X:%02X:%02X:%02X",
           (unsigned)mac[0], (unsigned)mac[1], (unsigned)mac[2],
           (unsigned)mac[3], (unsigned)mac[4], (unsigned)mac[5]);
  return true;
}

static bool fetchConfigHttp(const char* mac, String& bodyOut) {
  HTTPClient http;
  String url = String(BACKEND_URL) + "/api/device/config?chip=" + mac;
  if (!http.begin(url)) {
    Serial.println("[claim] http.begin failed (check BACKEND_URL)");
    return false;
  }
  http.setConnectTimeout(3000);
  int code = http.GET();
  if (code == 200) {
    bodyOut = http.getString();
  } else if (code == 404) {
    Serial.println("[claim] not registered yet — waiting (404)");
  } else {
    Serial.printf("[claim] config fetch failed, HTTP %d\n", code);
  }
  http.end();
  return code == 200;
}

static void claimMode(const char* mac) {
  Serial.println("====================================================");
  Serial.println("[claim] no config stored — CLAIM MODE");
  Serial.printf("[claim] register this MAC on a controller device in the Fanoos UI:\n");
  Serial.printf("[claim]   chip id: %s\n", mac);
  Serial.printf("[claim] polling %s/api/device/config every %lu s\n",
                BACKEND_URL, (unsigned long)(CLAIM_POLL_MS / 1000));
  Serial.println("====================================================");

  uint32_t lastPoll = 0;
  for (;;) {
    connectWifi();

    uint32_t now = millis();
    if (WiFi.status() == WL_CONNECTED && now - lastPoll >= CLAIM_POLL_MS) {
      lastPoll = now;
      String body;
      if (fetchConfigHttp(mac, body)) {
        if (parseConfig(body)) {
          prefs.begin(CFG_NS, false);
          prefs.putString(CFG_VER_KEY, String(CFG_VERSION));
          prefs.putString(CFG_KEY, body);
          prefs.end();
          Serial.println("[claim] config saved — rebooting");
          delay(200);
          ESP.restart();
        }
        // parseConfig already logged why it rejected the body.
      }
    }

    delay(20);
  }
}

// ---------------------------------------------------------------------------
//  Factory reset: hold the controller button while powering the board for
//  ~5 s to wipe the stored config and re-enter claim mode. A normal boot
//  (button released) skips the wait entirely.
// ---------------------------------------------------------------------------
static bool checkFactoryReset() {
  pinMode(CONTROLLER_BUTTON_PIN, INPUT_PULLUP);
  if (digitalRead(CONTROLLER_BUTTON_PIN) != LOW) return false;

  Serial.println("[reset] controller button held — waiting to confirm factory reset");
  uint32_t start = millis();
  while (digitalRead(CONTROLLER_BUTTON_PIN) == LOW) {
    if (millis() - start >= 5000) {
      if (!prefs.begin(CFG_NS, false)) {
        Serial.println("[reset] could not open config storage");
        return false;
      }
      bool cleared = prefs.clear();
      prefs.end();
      Serial.println(cleared ? "[reset] stored config wiped — board will re-claim"
                            : "[reset] could not clear stored config");
      return cleared;
    }
    delay(10);
  }
  Serial.println("[reset] released early — keeping stored config");
  return false;
}

// ---------------------------------------------------------------------------
//  Arduino entry points
// ---------------------------------------------------------------------------
void setup() {
  Serial.begin(115200);
  delay(1000);
  Serial.println("\n[boot] fanoos controller starting (generic firmware)");

  char chipId[18];
  bool hasChipId = readStationMac(chipId);
  if (hasChipId) {
    Serial.printf("[boot] this board's MAC (chip id): %s\n", chipId);
  }

  WiFi.mode(WIFI_STA);
  if (!loadStoredConfig() || checkFactoryReset()) {
    while (!hasChipId) {
      delay(1000);
      hasChipId = readStationMac(chipId);
    }
    claimMode(chipId);   // never returns; restarts the board once configured
  }

  Serial.printf("[boot] env=%s controller=%s circuits=%u\n",
                ENVIRONMENT_ID.c_str(), CONTROLLER_GUID.c_str(), (unsigned)CIRCUIT_COUNT);

  pinMode(CONTROLLER_BUTTON_PIN, INPUT_PULLUP);
  for (uint8_t i = 0; i < CIRCUIT_COUNT; i++) {
    Circuit& c = CIRCUITS[i];
    pinMode(c.lightPin, OUTPUT);
    pinMode(c.buttonPin, INPUT_PULLUP);
    applyLight(c);
    circuitBtn[i].last = digitalRead(c.buttonPin) == LOW;
    circuitBtn[i].lastChange = 0;
  }

  // NTP, soft: doesn't block if broker has no internet.
  configTime(0, 0, "pool.ntp.org");

  connectWifi();

  mqtt.setServer(MQTT_BROKER_HOST, MQTT_BROKER_PORT);
  mqtt.setKeepAlive(15);
  mqtt.setBufferSize(256);
  mqtt.setCallback(onMqttMessage);
}

static uint32_t lastMqttAttempt = 0;

void loop() {
  // Drive WiFi + MQTT in the foreground; no blocking delays in the hot path.
  static bool wifiWasUp = false;
  if (WiFi.status() != WL_CONNECTED) {
    if (wifiWasUp) {
      Serial.println("[wifi] disconnected");
      wifiWasUp = false;
    }
    connectWifi();
  } else {
    if (!wifiWasUp) {
      Serial.printf("[wifi] connected, IP=%s\n", WiFi.localIP().toString().c_str());
      wifiWasUp = true;
    }
    if (!mqtt.connected()) {
      if (millis() - lastMqttAttempt >= MQTT_RECONNECT_MS) {
        lastMqttAttempt = millis();
        if (connectMqtt()) {
          subscribeCircuits();
          announceAllOnline();
        }
      }
    } else {
      mqtt.loop();
    }
  }

  readControllerButton();
  readCircuitButtons();
  tickControllerPulse();

  // Publish light state if it changed while MQTT was briefly down.
  if (mqtt.connected()) {
    for (uint8_t i = 0; i < CIRCUIT_COUNT; i++) {
      Circuit& c = CIRCUITS[i];
      if (c.lastPublishedOn != c.on) {
        sendCircuitState(c);
      }
    }
  }
}
