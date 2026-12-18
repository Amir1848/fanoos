// C port of the Tuya 3.5 subset of F1chter/LynkTuyaLocal, LynkTuya.h
// 43d18dae0499e11a5b4d664ead58f8ffc4187ad7 (see LICENSE.LynkTuyaLocal).
// Reference: mk601-blink/main/lynk/LynkTuya.h and mk601-blink/main/main.cpp.
#include "lynk_tuya.h"
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include "cJSON.h"
#include "mbedtls/gcm.h"
#include "mbedtls/md.h"
#include "mbedtls/platform_util.h"
#ifdef ESP_PLATFORM
#include "esp_random.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "lwip/sockets.h"
static int64_t millis(void) { return esp_timer_get_time() / 1000; }
static void settle(void) { vTaskDelay(pdMS_TO_TICKS(1500)); }
#else
#include <arpa/inet.h>
#include <netinet/tcp.h>
static void esp_fill_random(void *p, size_t n) {
    if (getentropy(p, n)) abort();
}
static int64_t millis(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return ts.tv_sec * 1000LL + ts.tv_nsec / 1000000;
}
static void settle(void) { usleep(1500000); }
#endif

enum { HEADER = 18, IV = 12, TAG_SIZE = 16, MAX_BODY = 1536, TIMEOUT = 5000 };
typedef struct {
    int fd;
    uint32_t seq;
    mbedtls_gcm_context aes;
    uint8_t frame[HEADER + IV + MAX_BODY + TAG_SIZE + 4];
    uint8_t plain[MAX_BODY + 1];
} LynkDevice;

static void put32(uint8_t *dst, uint32_t value)
{
    value = htonl(value);
    memcpy(dst, &value, 4);
}

static uint32_t read32(const uint8_t *src)
{
    uint32_t value;
    memcpy(&value, src, 4);
    return ntohl(value);
}

// _sendSessionFrameV35, also used with the local key for commands 3 and 5.
// GCM authenticates the 14 bytes following the 0x6699 prefix.
static bool send_frame(LynkDevice *d, uint32_t cmd, const void *payload, size_t size)
{
    if (size > MAX_BODY) return false;
    uint8_t *f = d->frame;
    put32(f, 0x6699);
    f[4] = f[5] = 0;
    put32(f + 6, d->seq++);
    put32(f + 10, cmd);
    put32(f + 14, IV + size + TAG_SIZE);
    uint8_t *iv = f + HEADER;
    uint8_t *cipher = iv + IV;
    esp_fill_random(iv, IV);
    if (mbedtls_gcm_crypt_and_tag(&d->aes, MBEDTLS_GCM_ENCRYPT, size,
            iv, IV, f + 4, 14, payload, cipher, TAG_SIZE, cipher + size)) return false;
    put32(cipher + size + TAG_SIZE, 0x9966);
    size_t total = HEADER + IV + size + TAG_SIZE + 4;
    for (size_t sent = 0; sent < total;) {
        int n = send(d->fd, f + sent, total - sent, 0);
        if (n <= 0) return false;
        sent += n;
    }
    return true;
}

static bool read_exact(int fd, uint8_t *dst, size_t size, int64_t deadline)
{
    while (size) {
        int64_t remaining = deadline - millis();
        if (remaining <= 0) return false;
        struct timeval tv = {.tv_sec = remaining / 1000, .tv_usec = (remaining % 1000) * 1000};
        fd_set ready;
        FD_ZERO(&ready);
        FD_SET(fd, &ready);
        if (select(fd + 1, &ready, NULL, NULL, &tv) <= 0) return false;
        int n = recv(fd, dst, size, 0);
        if (n <= 0) return false;
        dst += n;
        size -= n;
    }
    return true;
}

// _readFrame + _awaitResponse + _parseCommandResponseV35. Pushes (8) can
// precede the requested reply. Never mistake them for a command ACK.
static int await_response(LynkDevice *d, uint32_t expected)
{
    int64_t deadline = millis() + TIMEOUT;
    uint8_t *f = d->frame;
    for (;;) {
        if (!read_exact(d->fd, f, HEADER, deadline) || read32(f) != 0x6699) return -1;
        uint32_t length = read32(f + 14);
        if (length < IV + TAG_SIZE || length > IV + MAX_BODY + TAG_SIZE) return -1;
        if (!read_exact(d->fd, f + HEADER, length + 4, deadline) ||
            read32(f + HEADER + length) != 0x9966) return -1;
        if (read32(f + 10) != expected) continue;
        size_t n = length - IV - TAG_SIZE;
        uint8_t *cipher = f + HEADER + IV;
        if (mbedtls_gcm_auth_decrypt(&d->aes, n, f + HEADER, IV, f + 4, 14,
                cipher + n, TAG_SIZE, cipher, d->plain)) return -1;
        d->plain[n] = 0;
        if (n == 0 && expected == 0x0d) return 0;
        if (n < 4 || read32(d->plain) != 0) return -1;
        return (int)n - 4;
    }
}

// handshake(), _sendCommand5V35 and _calculateSessionKey.
// Keep the original sequence numbers, but use a fresh local challenge and
// independent frame IVs instead of repeating the header's constant IV.
static bool handshake(LynkDevice *d, const uint8_t key[16])
{
    uint8_t local[16], proof[32], mixed[16], session[16], tag[TAG_SIZE];
    const mbedtls_md_info_t *sha = mbedtls_md_info_from_type(MBEDTLS_MD_SHA256);
    esp_fill_random(local, sizeof(local));
    d->seq = 1;
    if (!sha || mbedtls_gcm_setkey(&d->aes, MBEDTLS_CIPHER_ID_AES, key, 128) ||
        !send_frame(d, 3, local, sizeof(local)) || await_response(d, 4) != 48) return false;
    const uint8_t *remote = d->plain + 4;
    if (mbedtls_md_hmac(sha, key, 16, local, 16, proof) ||
        memcmp(proof, remote + 16, sizeof(proof))) return false;
    for (int i = 0; i < 16; ++i) mixed[i] = local[i] ^ remote[i];
    if (mbedtls_md_hmac(sha, key, 16, remote, 16, proof) ||
        !send_frame(d, 5, proof, sizeof(proof))) return false;
    if (mbedtls_gcm_crypt_and_tag(&d->aes, MBEDTLS_GCM_ENCRYPT, 16, local, IV,
            NULL, 0, mixed, session, TAG_SIZE, tag)) return false;
    mbedtls_gcm_free(&d->aes);
    mbedtls_gcm_init(&d->aes);
    int rc = mbedtls_gcm_setkey(&d->aes, MBEDTLS_CIPHER_ID_AES, session, 128);
    mbedtls_platform_zeroize(session, sizeof(session));
    return rc == 0;
}

// getRelayState("1"): getStatus sends only {}, without the version header.
static int get_relay_state(LynkDevice *d)
{
    if (!send_frame(d, 0x10, "{}", 2)) return -1;
    int n = await_response(d, 0x10);
    if (n <= 0) return -1;
    char *json = (char *)d->plain + 4;
    if (n >= 15 && !memcmp(json, "3.", 2)) json += 15;
    cJSON *root = cJSON_Parse(json);
    cJSON *dps = cJSON_GetObjectItemCaseSensitive(root, "dps");
    if (!dps) dps = cJSON_GetObjectItemCaseSensitive(
        cJSON_GetObjectItemCaseSensitive(root, "data"), "dps");
    cJSON *value = cJSON_GetObjectItemCaseSensitive(dps, "1");
    int state = cJSON_IsBool(value) ? !!cJSON_IsTrue(value) : -1;
    cJSON_Delete(root);
    return state;
}

// _setDpsLiteral and _sendCommand0d: 15-byte version prefix then JSON.
static bool set_dps(LynkDevice *d, bool on)
{
    char payload[144] = "3.5";
    int n = snprintf(payload + 15, sizeof(payload) - 15,
        "{\"protocol\":5,\"t\":%lld,\"data\":{\"dps\":{\"1\":%s}}}",
        (long long)time(NULL), on ? "true" : "false");
    return n > 0 && n < sizeof(payload) - 15 &&
           send_frame(d, 0x0d, payload, 15 + n) && await_response(d, 0x0d) >= 0;
}

static int exchange(int fd, const uint8_t key[16], int requested)
{
    LynkDevice d = {.fd = fd};
    mbedtls_gcm_init(&d.aes);
    int observed = -1;
    if (handshake(&d, key)) {
        if (requested < 0) {
            observed = get_relay_state(&d);
        } else if (set_dps(&d, requested)) {
            // mk601-blink setAndCheck: wait, then query on the SAME connection.
            settle();
            observed = get_relay_state(&d);
        }
    }
    mbedtls_gcm_free(&d.aes);
    mbedtls_platform_zeroize(&d, sizeof(d));
    return observed;
}

int lynk_relay(uint32_t ip, const uint8_t key[16], int requested)
{
    int fd = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (fd < 0) return -1;
    struct sockaddr_in target = {.sin_family = AF_INET, .sin_port = htons(6668),
                                 .sin_addr.s_addr = ip};
    struct timeval timeout = {.tv_sec = TIMEOUT / 1000};
    int enabled = 1, result = -1;
    if (!setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, sizeof(timeout)) &&
        !connect(fd, (struct sockaddr *)&target, sizeof(target))) {
        setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &enabled, sizeof(enabled));
        result = exchange(fd, key, requested);
    }
    close(fd);
    return result;
}
