"""Exercise persistent Tuya 3.5 sessions with a local socket pair."""
import hmac
import json
import os
import socket
import struct
import subprocess
import sys
import time

from cryptography.hazmat.primitives.ciphers.aead import AESGCM

KEY = b"0123456789abcdef"
VERSION = b"3.5" + bytes(12)
PREFIX = bytes.fromhex("00006699")
SUFFIX = bytes.fromhex("00009966")


def read(sock, size):
    buf = bytearray()
    while len(buf) < size:
        chunk = sock.recv(size - len(buf))
        assert chunk, "peer closed early"
        buf.extend(chunk)
    return bytes(buf)


def request(sock, key, seq, cmd):
    assert read(sock, 4) == PREFIX
    header = read(sock, 14)
    flags, number, command, size = struct.unpack(">HIII", header)
    assert (flags, number, command) == (0, seq, cmd)
    assert 28 <= size < 2048
    body = read(sock, size)
    assert read(sock, 4) == SUFFIX
    return AESGCM(key).decrypt(body[:12], body[12:], header)


def reply(sock, key, seq, cmd, payload, corrupt=False):
    data = bytes(4) + payload
    header = struct.pack(">HIII", 0, seq, cmd, len(data) + 28)
    iv = os.urandom(12)
    encrypted = bytearray(AESGCM(key).encrypt(iv, data, header))
    if corrupt:
        encrypted[-1] ^= 1
    sock.sendall(PREFIX + header[:5])
    sock.sendall(header[5:] + iv + encrypted + SUFFIX)


ON = VERSION + b'{"dps":{"1":true}}'
OFF = b'{"data":{"dps":{"1":false}}}'


def start(sock):
    local = request(sock, KEY, 1, 3)
    assert len(local) == 16
    remote = os.urandom(16)
    reply(sock, KEY, 1, 4, remote + hmac.digest(KEY, local, "sha256"))
    assert request(sock, KEY, 2, 5) == hmac.digest(KEY, remote, "sha256")
    mixed = bytes(a ^ b for a, b in zip(local, remote))
    session = AESGCM(KEY).encrypt(local[:12], mixed, None)[:16]
    assert request(sock, session, 3, 16) == b"{}"
    reply(sock, session, 3, 16, OFF)
    expect("query 0")
    return session


def step(command="service"):
    proc.stdin.write((command + "\n").encode())
    proc.stdin.flush()


def expect(value):
    import select
    assert select.select([proc.stdout], [], [], 6)[0], "timeout waiting for " + value
    got = proc.stdout.readline().decode().strip()
    assert got == value, (value, got)


def control(seq, on):
    step(str(int(on)))
    payload = request(sock, key, seq, 13)
    assert payload[:15] == VERSION
    msg = json.loads(payload[15:])
    assert msg["protocol"] == 5 and msg["data"]["dps"]["1"] is on
    assert abs(time.time() - msg["t"]) < 5
    expect("busy")


first, sock = socket.socketpair()
second, reconnect = socket.socketpair()
sock.settimeout(6)
reconnect.settimeout(6)
fds = (first.fileno(), second.fileno())
with sock, reconnect, subprocess.Popen([sys.argv[1], *map(str, fds)], pass_fds=fds,
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, bufsize=0) as proc:
    first.close()
    second.close()
    key = start(sock)

    # A physical change and a partial update without DPS 1.
    reply(sock, key, 40, 8, ON)
    reply(sock, key, 41, 8, b'{"dps":{"9":0}}')
    step()
    expect("push 1")
    expect("ready")

    # Heartbeat with an interleaved manual change.
    sock.settimeout(13)
    started = time.monotonic()
    step("idle")
    assert request(sock, key, 4, 9) == b""
    assert 9 < time.monotonic() - started < 12
    sock.settimeout(6)
    reply(sock, key, 42, 8, OFF)
    reply(sock, key, 4, 9, b"")
    expect("push 0")
    expect("ready")

    # Confirm before the ACK, then change manually. Never resend the write.
    control(5, True)
    reply(sock, key, 43, 8, ON)
    reply(sock, key, 5, 13, b"")
    reply(sock, key, 44, 8, OFF)
    step()
    expect("push 1")
    expect("push 0")
    expect("ready")

    # ACK without matching push: one readback, not a blocking sleep.
    control(6, True)
    reply(sock, key, 6, 13, b"")
    reply(sock, key, 45, 8, OFF)
    step()
    expect("push 0")
    expect("busy")
    time.sleep(1.55)
    step()
    assert request(sock, key, 7, 16) == b"{}"
    reply(sock, key, 7, 16, OFF)
    expect("query 0")
    expect("ready")

    # Fragmented push after ACK, including a duplicate.
    control(8, True)
    reply(sock, key, 8, 13, b"")
    step()
    expect("busy")
    reply(sock, key, 46, 8, ON)
    reply(sock, key, 46, 8, ON)
    step()
    expect("push 1")
    expect("push 1")
    expect("ready")

    # Disconnect during a pending command. Fresh session starts with a query.
    control(9, False)
    sock.close()
    step()
    expect("closed")
    key = start(reconnect)
    reply(reconnect, key, 47, 8, ON, corrupt=True)
    step()
    expect("closed")
    assert proc.wait(timeout=3) == 0
print("PASS: persistent socket, push, heartbeat, ACK ordering, verification, reconnect, invalid tag")
