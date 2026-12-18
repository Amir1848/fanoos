import ipaddress
import json
import os
from pathlib import Path
import subprocess
import sys
import time

def field(name):
    return subprocess.check_output([
        'nmcli', '--show-secrets', '--escape', 'no', '-g', name,
        'connection', 'show', 'MK601-Hotspot'
    ], text=True).rstrip('\n')

devices = json.loads((Path.home() / 'devices.json').read_text())
device, = [d for d in devices if d['name'] == 'Mini switch K601']
ip = ipaddress.IPv4Address(sys.argv[1] if len(sys.argv) > 1 else device['ip'])
if str(device['version']) != '3.5' or device['mapping']['1']['code'] != 'switch_1':
    sys.exit('Expected Tuya 3.5 and switch_1 on DPS 1')
values = dict(ssid=field('802-11-wireless.ssid'),
              password=field('802-11-wireless-security.psk'), localKey=device['key'])
if not all(values.values()) or len(values['localKey'].encode()) != 16:
    sys.exit('Missing hotspot credentials or invalid local key')
os.umask(0o077)
with Path(__file__).with_name('main').joinpath('config.h').open('w') as out:
    for name, value in values.items():
        print(f'constexpr char {name}[] = {json.dumps(value)};', file=out)
    print(f'const IPAddress target({", ".join(map(str, ip.packed))});', file=out)
    print(f'constexpr time_t configuredAt = {int(time.time())};', file=out)
print('Configured K601 at', ip)
