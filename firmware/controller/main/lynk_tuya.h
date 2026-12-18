#pragma once
#include <stdint.h>

// MK601, Tuya LAN 3.5. IPv4 in network byte order. Pass -1 to read,
// 0 or 1 to set and verify. Returns observed 0/1 or -1 on failure.
int lynk_relay(uint32_t ip, const uint8_t key[16], int requested);
