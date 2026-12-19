#pragma once
#include <stdbool.h>
#include <stdint.h>

// One owner per session. All calls, including the callback, run on its task.
typedef struct LynkDevice LynkDevice;
typedef void (*lynk_update_fn)(void *context, int on, bool push);

LynkDevice *lynk_connect(uint32_t ip, const uint8_t key[16], lynk_update_fn update, void *context);
void lynk_close(LynkDevice *device);
// A false return from an operation requires closing and reconnecting.
bool lynk_query(LynkDevice *device);
bool lynk_write(LynkDevice *device, bool on);
bool lynk_service(LynkDevice *device);
bool lynk_busy(const LynkDevice *device);
