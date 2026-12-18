#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
idf="${IDF_PATH:-$HOME/esp/esp-idf}"
tls="$idf/components/mbedtls/mbedtls"
json="$idf/components/json/cJSON"
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
cmake -S "$tls" -B "$out" -DENABLE_TESTING=OFF -DENABLE_PROGRAMS=OFF >/dev/null
cmake --build "$out" --target mbedcrypto -j4 >/dev/null
cc -std=gnu11 -Wall -I"$tls/include" -I"$json" driver.c "$json/cJSON.c" "$out/library/libmbedcrypto.a" -lm -o "$out/driver"
python3 peer.py "$out/driver"
