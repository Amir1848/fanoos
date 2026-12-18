#!/usr/bin/env bash
set -e
cd "$(dirname "$0")"
source "$HOME/esp/esp-idf/export.sh"
if [[ ! -f main/settings.h ]]; then echo "Copy main/settings.example.h to main/settings.h and configure it first"; exit 1; fi
if [[ -z "$1" ]]; then exec idf.py build; fi
exec idf.py -p "$1" flash monitor
