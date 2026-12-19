#include <stdbool.h>
#include <stdatomic.h>
#include "esp_random.h"
#include <stdio.h>
#include <string.h>
#include <sys/time.h>
#include "cJSON.h"
#include "esp_event.h"
#include "esp_http_client.h"
#include "esp_log.h"
#include "esp_mac.h"
#include "esp_netif.h"
#include "esp_timer.h"
#include "esp_system.h"
#include "esp_wifi.h"
#include "freertos/FreeRTOS.h"
#include "freertos/event_groups.h"
#include "freertos/queue.h"
#include "lwip/inet.h"
#include "mqtt_client.h"
#include "nvs_flash.h"
#include "settings.h"
#include "lynk_tuya.h"

#define TAG "fanoos"
#define WIFI_READY BIT0
#define MQTT_READY BIT1
// Set in private settings.h only for relays that don't push physical changes.
#ifndef RELAY_FALLBACK_MS
#define RELAY_FALLBACK_MS 0
#endif
#define CONFIG_LIMIT 16384

typedef struct {
    uint32_t ip;
    unsigned char key[16];
    char cmd[80], state[80];
    QueueHandle_t commands;
    atomic_bool ready;
    int last_state;
    bool force_report;
} circuit_t;

typedef struct {
    unsigned epoch;
    bool on;
    int64_t received;
} command_t;

typedef struct {
    size_t used;
    bool overflow;
    char data[CONFIG_LIMIT + 1];
} response_t;

static EventGroupHandle_t events;
static atomic_uint mqtt_epoch, wifi_epoch;
static esp_mqtt_client_handle_t broker;
static char board_topic[80];
static circuit_t *circuits;
static int count;

static void wifi_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    if (base == IP_EVENT) {
        xEventGroupSetBits(events, WIFI_READY);
    } else if (id == WIFI_EVENT_STA_START || id == WIFI_EVENT_STA_DISCONNECTED) {
        xEventGroupClearBits(events, WIFI_READY);
        atomic_fetch_add(&wifi_epoch, 1);
        esp_wifi_connect();
    }
}

static void start_wifi(void)
{
    ESP_ERROR_CHECK(nvs_flash_init());
    ESP_ERROR_CHECK(esp_netif_init());
    ESP_ERROR_CHECK(esp_event_loop_create_default());
    esp_netif_create_default_wifi_sta();
    wifi_init_config_t init = WIFI_INIT_CONFIG_DEFAULT();
    ESP_ERROR_CHECK(esp_wifi_init(&init));
    ESP_ERROR_CHECK(esp_event_handler_register(WIFI_EVENT, ESP_EVENT_ANY_ID, wifi_event, NULL));
    ESP_ERROR_CHECK(esp_event_handler_register(IP_EVENT, IP_EVENT_STA_GOT_IP, wifi_event, NULL));
    wifi_config_t config = {.sta = {.ssid = WIFI_SSID, .password = WIFI_PASSWORD}};
    ESP_ERROR_CHECK(esp_wifi_set_storage(WIFI_STORAGE_RAM));
    ESP_ERROR_CHECK(esp_wifi_set_mode(WIFI_MODE_STA));
    ESP_ERROR_CHECK(esp_wifi_set_config(WIFI_IF_STA, &config));
    ESP_ERROR_CHECK(esp_wifi_start());
    ESP_ERROR_CHECK(esp_wifi_set_ps(WIFI_PS_NONE));
}

static esp_err_t receive_config(esp_http_client_event_t *event)
{
    if (event->event_id != HTTP_EVENT_ON_DATA) return ESP_OK;
    response_t *body = event->user_data;
    if (event->data_len > CONFIG_LIMIT - body->used) {
        body->overflow = true;
        return ESP_FAIL;
    }
    memcpy(body->data + body->used, event->data, event->data_len);
    body->used += event->data_len;
    return ESP_OK;
}

static const char *text_field(cJSON *obj, const char *key)
{
    return cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(obj, key));
}

static bool parse_config(cJSON *root)
{
    const char *board = text_field(root, "controllerGuid");
    cJSON *env = cJSON_GetObjectItemCaseSensitive(root, "environmentId");
    cJSON *clock = cJSON_GetObjectItemCaseSensitive(root, "serverTime");
    cJSON *list = cJSON_GetObjectItemCaseSensitive(root, "circuits");
    if (!board || strlen(board) != 36 || !cJSON_IsNumber(env) || env->valueint <= 0 ||
        !cJSON_IsNumber(clock) || !cJSON_IsArray(list)) return false;

    int size = cJSON_GetArraySize(list);
    circuit_t *items = calloc(size ? size : 1, sizeof(*items));
    if (!items) return false;
    int used = 0;
    cJSON *item;
    cJSON_ArrayForEach(item, list) {
        if (!cJSON_IsTrue(cJSON_GetObjectItemCaseSensitive(item, "keySet"))) continue;
        const char *guid = text_field(item, "guid");
        const char *ip = text_field(item, "ip");
        const char *key = text_field(item, "localKey");
        circuit_t *c = &items[used++];
        if (!guid || strlen(guid) != 36 || !ip || !key || strlen(key) != 16 ||
            inet_pton(AF_INET, ip, &c->ip) != 1) {
            free(items);
            return false;
        }
        memcpy(c->key, key, sizeof(c->key));
        snprintf(c->cmd, sizeof(c->cmd), "home/%d/device/%s/cmd", env->valueint, guid);
        snprintf(c->state, sizeof(c->state), "home/%d/device/%s/state", env->valueint, guid);
    }
    struct timeval now = {.tv_sec = (time_t)clock->valuedouble};
    settimeofday(&now, NULL);
    snprintf(board_topic, sizeof(board_topic), "home/%d/device/%s/state", env->valueint, board);
    circuits = items;
    count = used;
    return true;
}

static bool fetch_config(const char *url)
{
    response_t *body = calloc(1, sizeof(*body));
    if (!body) return false;
    esp_http_client_config_t options = {
        .url = url, .timeout_ms = 5000, .disable_auto_redirect = true,
        .event_handler = receive_config, .user_data = body
    };
    esp_http_client_handle_t client = esp_http_client_init(&options);
    bool ok = client && esp_http_client_perform(client) == ESP_OK &&
              esp_http_client_get_status_code(client) == 200 && !body->overflow;
    if (client) esp_http_client_cleanup(client);
    cJSON *root = ok ? cJSON_Parse(body->data) : NULL;
    free(body);
    ok = root && parse_config(root);
    cJSON_Delete(root);
    return ok;
}

// Keep Tuya socket I/O off the MQTT event task.
static void mqtt_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    esp_mqtt_event_handle_t msg = data;
    if (id == MQTT_EVENT_DISCONNECTED) {
        xEventGroupClearBits(events, MQTT_READY);
        atomic_fetch_add(&mqtt_epoch, 1);
    } else if (id == MQTT_EVENT_CONNECTED) {
        for (int i = 0; i < count; ++i)
            esp_mqtt_client_subscribe(broker, circuits[i].cmd, 1);
        atomic_fetch_add(&mqtt_epoch, 1);
        xEventGroupSetBits(events, MQTT_READY);
    } else if (id == MQTT_EVENT_DATA && !msg->retain && msg->data_len > 0 &&
               msg->data_len == msg->total_data_len && msg->data_len < 128) {
        for (int i = 0; i < count; ++i) {
            if (strlen(circuits[i].cmd) != msg->topic_len ||
                memcmp(circuits[i].cmd, msg->topic, msg->topic_len)) continue;
            char payload[128] = {0};
            memcpy(payload, msg->data, msg->data_len);
            cJSON *root = cJSON_ParseWithOpts(payload, NULL, true);
            cJSON *on = cJSON_GetObjectItemCaseSensitive(root, "on");
            if (cJSON_IsBool(on) && atomic_load(&circuits[i].ready)) {
                command_t cmd = {atomic_load(&mqtt_epoch), cJSON_IsTrue(on), esp_timer_get_time()};
                xQueueOverwrite(circuits[i].commands, &cmd); // latest desired state wins
            }
            cJSON_Delete(root);
            break;
        }
    }
}

static bool report(const char *topic, bool online, int on)
{
    char body[128];
    snprintf(body, sizeof(body), "{\"online\":%s,\"ts\":%lld%s}", online ? "true" : "false",
             (long long)time(NULL), on < 0 ? "" : (on ? ",\"on\":true" : ",\"on\":false"));
    return esp_mqtt_client_enqueue(broker, topic, body, 0, 1, 1, true) >= 0;
}

static void observed(void *context, int on, bool push)
{
    circuit_t *c = context;
    ESP_LOGI(TAG, "Relay %d %s %s", (int)(c - circuits) + 1,
             push ? "PUSH 0x08" : "QUERY 0x10", on ? "ON" : "OFF");
    if (c->last_state != on) c->force_report = true;
    c->last_state = on;
    if (c->force_report && (xEventGroupGetBits(events) & MQTT_READY))
        c->force_report = !report(c->state, true, on);
}

// Each relay task owns its TCP socket. An unreachable relay cannot hold up
// other sessions, MQTT callbacks or their heartbeat deadlines.
static void relay_task(void *arg)
{
    circuit_t *c = arg;
    int number = (int)(c - circuits) + 1;
    unsigned backoff = 1000;
    unsigned offline_epoch = 0;
    for (;;) {
        xEventGroupWaitBits(events, WIFI_READY, pdFALSE, pdTRUE, portMAX_DELAY);
        unsigned wifi = atomic_load(&wifi_epoch);
        unsigned epoch = atomic_load(&mqtt_epoch);
        c->force_report = true;
        LynkDevice *d = lynk_connect(c->ip, c->key, observed, c);
        if (d) {
            ESP_LOGI(TAG, "Relay %d connected, listening for pushes", number);
            backoff = 1000;
            offline_epoch = 0;
            xQueueReset(c->commands);
            atomic_store(&c->ready, true);
        }
#if RELAY_FALLBACK_MS > 0
        int64_t last_query = esp_timer_get_time();
#endif
        while (d && wifi == atomic_load(&wifi_epoch) && lynk_service(d)) {
            unsigned current = atomic_load(&mqtt_epoch);
            if ((xEventGroupGetBits(events) & MQTT_READY) && !lynk_busy(d)) {
                if (epoch != current) {
                    epoch = current;
                    c->force_report = true;
                    if (!lynk_query(d)) break;
                } else if (c->force_report) {
                    c->force_report = !report(c->state, true, c->last_state);
                }
                command_t cmd;
                if (xQueueReceive(c->commands, &cmd, 0) && cmd.epoch == epoch &&
                    esp_timer_get_time() - cmd.received < 10000000) {
                    if (!lynk_write(d, cmd.on)) break;
                }
            }
#if RELAY_FALLBACK_MS > 0
            if (!lynk_busy(d) && esp_timer_get_time() - last_query >= RELAY_FALLBACK_MS * 1000LL) {
                if (!lynk_query(d)) break;
                last_query = esp_timer_get_time();
            }
#endif
            vTaskDelay(pdMS_TO_TICKS(20));
        }
        atomic_store(&c->ready, false);
        lynk_close(d);
        unsigned current = atomic_load(&mqtt_epoch);
        if ((xEventGroupGetBits(events) & MQTT_READY) && offline_epoch != current &&
            report(c->state, false, -1)) offline_epoch = current;
        unsigned delay_ms = backoff + esp_random() % 500;
        ESP_LOGW(TAG, "Relay %d offline, retry in %u ms", number, delay_ms);
        vTaskDelay(pdMS_TO_TICKS(delay_ms));
        if (backoff < 16000) backoff *= 2;
    }
}

void app_main(void)
{
    ESP_LOGI(TAG, "fanoos controller starting");
    events = xEventGroupCreate();
    if (!events) return;
    start_wifi();
    uint8_t mac[6];
    ESP_ERROR_CHECK(esp_wifi_get_mac(WIFI_IF_STA, mac));
    ESP_LOGI(TAG, "Chip ID: " MACSTR, MAC2STR(mac));
    char url[192];
    snprintf(url, sizeof(url), "http://" SERVER_HOST ":3000/api/device/config?chip=" MACSTR, MAC2STR(mac));
    for (;;) {
        xEventGroupWaitBits(events, WIFI_READY, pdFALSE, pdTRUE, portMAX_DELAY);
        if (fetch_config(url)) break;
        ESP_LOGW(TAG, "Config unavailable. Check MAC and server address.");
        vTaskDelay(pdMS_TO_TICKS(5000));
    }
    ESP_LOGI(TAG, "%d configured relays", count);
    esp_mqtt_client_config_t cfg = {
        .broker.address.uri = "mqtt://" SERVER_HOST ":1883",
        .session.last_will = {.topic = board_topic, .msg = "{\"online\":false}", .qos = 1, .retain = true}
    };
    broker = esp_mqtt_client_init(&cfg);
    if (!broker) return;
    ESP_ERROR_CHECK(esp_mqtt_client_register_event(broker, MQTT_EVENT_ANY, mqtt_event, NULL));
    for (int i = 0; i < count; ++i) {
        circuits[i].commands = xQueueCreate(1, sizeof(command_t));
        atomic_init(&circuits[i].ready, false);
        if (!circuits[i].commands ||
            xTaskCreate(relay_task, "relay", 6144, &circuits[i], 4, NULL) != pdPASS) {
            ESP_LOGE(TAG, "Not enough memory for relay %d", i + 1);
        }
    }
    ESP_LOGI(TAG, "Free heap after relay tasks: %u bytes", (unsigned)esp_get_free_heap_size());
    ESP_ERROR_CHECK(esp_mqtt_client_start(broker));
    unsigned published = 0;
    for (;;) {
        xEventGroupWaitBits(events, MQTT_READY, pdFALSE, pdTRUE, portMAX_DELAY);
        unsigned epoch = atomic_load(&mqtt_epoch);
        if (published != epoch && report(board_topic, true, -1)) published = epoch;
        vTaskDelay(pdMS_TO_TICKS(100));
    }
}
