#!/usr/bin/env bash
set -e
cd "$(dirname "$0")"
source "$HOME/esp/esp-idf/export.sh"
python3 configure.py "${@:2}"
if [[ -z "$1" ]]; then
    exec idf.py build
fi
exec idf.py -p "$1" flash monitor
