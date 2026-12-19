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
#include "esp_log.h"
#include "esp_random.h"
#define TRACE(...) ESP_LOGI("lynk", __VA_ARGS__)
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "lwip/sockets.h"
static int64_t millis(void) { return esp_timer_get_time() / 1000; }
#else
#define TRACE(...) ((void)0)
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
#endif

enum { HEADER = 18, IV = 12, TAG_SIZE = 16, MAX_BODY = 1536, TIMEOUT = 5000 };
struct LynkDevice {
    lynk_update_fn update;
    void *context;
    int64_t heartbeat_at, confirm_at;
    bool desired;
    int fd;
    uint32_t seq;
    mbedtls_gcm_context aes;
    uint8_t frame[HEADER + IV + MAX_BODY + TAG_SIZE + 4];
    uint8_t plain[MAX_BODY + 1];
};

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

// _readFrame and _parseCommandResponseV35. Authenticate pushes as well
// as solicited replies. A heartbeat or control ACK can have an empty body.
static int read_frame(LynkDevice *d, uint32_t *cmd, int64_t deadline)
{
    uint8_t *f = d->frame;
    if (!read_exact(d->fd, f, HEADER, deadline) || read32(f) != 0x6699) return -1;
    uint32_t length = read32(f + 14);
    if (length < IV + TAG_SIZE || length > IV + MAX_BODY + TAG_SIZE) return -1;
    if (!read_exact(d->fd, f + HEADER, length + 4, deadline) ||
        read32(f + HEADER + length) != 0x9966) return -1;
    size_t n = length - IV - TAG_SIZE;
    uint8_t *cipher = f + HEADER + IV;
    if (mbedtls_gcm_auth_decrypt(&d->aes, n, f + HEADER, IV, f + 4, 14,
            cipher + n, TAG_SIZE, cipher, d->plain)) return -1;
    *cmd = read32(f + 10);
    d->plain[n] = 0;
    if (!n) return 0;
    if (n < 4 || read32(d->plain) != 0) return -1;
    return (int)n - 4;
}

// handshake(), _sendCommand5V35 and _calculateSessionKey.
// Keep the original sequence numbers, but use a fresh local challenge and
// independent frame IVs instead of repeating the header's constant IV.
static bool handshake(LynkDevice *d, const uint8_t key[16])
{
    uint8_t local[16], proof[32], mixed[16], session[16], tag[TAG_SIZE];
    const mbedtls_md_info_t *sha = mbedtls_md_info_from_type(MBEDTLS_MD_SHA256);
    esp_fill_random(local, sizeof(local));
    uint32_t cmd;
    d->seq = 1;
    if (!sha || mbedtls_gcm_setkey(&d->aes, MBEDTLS_CIPHER_ID_AES, key, 128) ||
        !send_frame(d, 3, local, sizeof(local)) || read_frame(d, &cmd, millis() + TIMEOUT) != 48 || cmd != 4) return false;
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

static int relay_state(LynkDevice *d, int n)
{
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

// As in LynkTuyaLocal's StatusPush example, process command 8 both
// while idle and while waiting for an unrelated reply.
static void handle_push(LynkDevice *d, int n)
{
    int on = relay_state(d, n);
    if (on < 0) {
        TRACE("fd=%d PUSH 0x08 without Boolean DPS 1", d->fd);
        return;
    }
    if (d->confirm_at && on == d->desired) d->confirm_at = 0;
    d->update(d->context, on, true);
}

static int await_response(LynkDevice *d, uint32_t expected)
{
    int64_t deadline = millis() + TIMEOUT;
    for (;;) {
        uint32_t cmd;
        int n = read_frame(d, &cmd, deadline);
        if (n < 0 || cmd == expected) return n;
        if (cmd == 8) handle_push(d, n);
    }
}

bool lynk_query(LynkDevice *d)
{
    if (!send_frame(d, 0x10, "{}", 2)) return false;
    int on = relay_state(d, await_response(d, 0x10));
    if (on < 0) return false;
    d->confirm_at = 0;
    d->update(d->context, on, false);
    return true;
}

bool lynk_busy(const LynkDevice *d)
{
    return d->confirm_at != 0;
}

// _setDpsLiteral and _sendCommand0d: 15-byte version prefix then JSON.
bool lynk_write(LynkDevice *d, bool on)
{
    char payload[144] = "3.5";
    int n = snprintf(payload + 15, sizeof(payload) - 15,
        "{\"protocol\":5,\"t\":%lld,\"data\":{\"dps\":{\"1\":%s}}}",
        (long long)time(NULL), on ? "true" : "false");
    if (lynk_busy(d) || n <= 0 || (size_t)n >= sizeof(payload) - 15 ||
        !send_frame(d, 0x0d, payload, 15 + n)) return false;
    d->desired = on;
    d->confirm_at = millis() + 1500;
    // The ACK may arrive before or after a push. It never proves state.
    return true;
}

bool lynk_service(LynkDevice *d)
{
    // Drain queued frames before evaluating the confirmation deadline.
    for (int i = 0; i < 8; ++i) {
        struct timeval tv = {0};
        fd_set ready;
        FD_ZERO(&ready);
        FD_SET(d->fd, &ready);
        int rc = select(d->fd + 1, &ready, NULL, NULL, &tv);
        if (rc < 0) return false;
        if (!rc) break;
        uint32_t cmd;
        int n = read_frame(d, &cmd, millis() + TIMEOUT);
        if (n < 0) return false;
        if (cmd == 8) handle_push(d, n);
    }
    int64_t now = millis();
    if (d->confirm_at && now >= d->confirm_at) {
        TRACE("fd=%d no matching push, verifying once", d->fd);
        if (!lynk_query(d)) return false;
    }
    if (!d->confirm_at && now >= d->heartbeat_at) {
        if (!send_frame(d, 9, "", 0) || await_response(d, 9) < 0) return false;
        TRACE("fd=%d heartbeat 0x09 OK", d->fd);
        d->heartbeat_at = millis() + 10000;
    }
    return true;
}

void lynk_close(LynkDevice *d)
{
    if (!d) return;
    close(d->fd);
    mbedtls_gcm_free(&d->aes);
    mbedtls_platform_zeroize(d, sizeof(*d));
    free(d);
}

static LynkDevice *open_session(int fd, const uint8_t key[16], lynk_update_fn update, void *context)
{
    LynkDevice *d = calloc(1, sizeof(*d));
    if (!d) {
        close(fd);
        return NULL;
    }
    d->fd = fd;
    d->update = update;
    d->context = context;
    mbedtls_gcm_init(&d->aes);
    if (!handshake(d, key) || !lynk_query(d)) {
        lynk_close(d);
        return NULL;
    }
    d->heartbeat_at = millis() + 10000;
    return d;
}

LynkDevice *lynk_connect(uint32_t ip, const uint8_t key[16], lynk_update_fn update, void *context)
{
    int fd = socket(AF_INET, SOCK_STREAM, IPPROTO_TCP);
    if (fd < 0) return NULL;
    struct sockaddr_in target = {.sin_family = AF_INET, .sin_port = htons(6668),
                                 .sin_addr.s_addr = ip};
    struct timeval timeout = {.tv_sec = TIMEOUT / 1000};
    if (setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &timeout, sizeof(timeout)) ||
        connect(fd, (struct sockaddr *)&target, sizeof(target))) {
        close(fd);
        return NULL;
    }
    int enabled = 1;
    setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &enabled, sizeof(enabled));
    return open_session(fd, key, update, context);
}
