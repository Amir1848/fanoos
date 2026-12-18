"""Exercise the blink project's Tuya 3.5 flow with a local socket pair."""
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


def run(desired, actual, expected, corrupt=False):
    board, sock = socket.socketpair()
    sock.settimeout(6)
    with sock, subprocess.Popen([sys.argv[1], str(board.fileno()), str(desired)],
                                pass_fds=(board.fileno(),), stdout=subprocess.PIPE) as proc:
        board.close()
        local = request(sock, KEY, 1, 3)
        assert len(local) == 16
        remote = os.urandom(16)
        reply(sock, KEY, 1, 4, remote + hmac.digest(KEY, local, "sha256"))
        assert request(sock, KEY, 2, 5) == hmac.digest(KEY, remote, "sha256")
        mixed = bytes(a ^ b for a, b in zip(local, remote))
        session = AESGCM(KEY).encrypt(local[:12], mixed, None)[:16]
        seq = 3
        if desired >= 0:
            control = request(sock, session, seq, 13)
            assert control[:15] == VERSION
            message = json.loads(control[15:])
            assert message["protocol"] == 5 and message["data"]["dps"]["1"] is bool(desired)
            assert abs(time.time() - message["t"]) < 5
            reply(sock, session, 33, 8, VERSION + b'{"dps":{"1":true}}')
            reply(sock, session, seq, 13, b"")
            seq += 1
        assert request(sock, session, seq, 16) == b"{}"
        reply(sock, session, seq, 16, actual, corrupt)
        out, _ = proc.communicate(timeout=6)
        assert proc.returncode == 0 and int(out) == expected, out


run(-1, b'{"dps":{"1":false}}', 0)
run(1, VERSION + b'{"dps":{"1":true}}', 1)
run(0, b'{"data":{"dps":{"1":false}}}', 0)
run(1, b'{"dps":{"1":false}}', 0)  # Actual state wins over ACK.
run(-1, b'{"dps":{"9":0}}', -1)
run(-1, b'{"dps":{"1":true}}', -1, corrupt=True)
print("PASS: 6 simulated Tuya 3.5 exchanges")
