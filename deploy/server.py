"""Test server: loads the plugin and lets listed devices watch.

    server.py run libstreammesh.so config.json devices.json
    server.py allow|reset|remove devices.json DEVICE...
    server.py list devices.json

devices.json maps device numbers to key fingerprints. A fingerprint is empty
until the device connects for the first time and is stored then, so that nobody
else can use the same number later. "reset" empties it again, for example after
the app was installed anew.
"""
import contextlib
import ctypes
import fcntl
import json
import os
import re
import signal
import sys
import threading

ALLOW, DENY, UNVERIFIED = 0, 403, 428
AUTHORIZE = ctypes.CFUNCTYPE(ctypes.c_int, ctypes.c_void_p, ctypes.c_char_p)


def read(path):
    try:
        with open(path) as f:
            return json.load(f)
    except FileNotFoundError:
        return {}


@contextlib.contextmanager
def edit(path):
    """Changes the file under a lock: the server and the command both write."""
    with open(path + ".lock", "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        devices = read(path)
        before = dict(devices)
        yield devices
        if devices != before:
            with open(path + ".tmp", "w") as f:
                json.dump(devices, f, indent=1)
            os.replace(path + ".tmp", path)


class Devices:
    def __init__(self, path):
        self.path = path
        self.reported = set()

    def authorize(self, request):
        device, fingerprint = request["device"], request["fingerprint"]
        known = read(self.path).get(device)
        if known == "":
            with edit(self.path) as devices:
                if devices.get(device) == "":
                    devices[device] = fingerprint
                    self.log(device, "connected for the first time, key stored")
                known = devices.get(device)
        if known == fingerprint:
            return ALLOW
        if known is None:
            self.log(device, f"is not allowed. Allow it with: sudo streammesh-device allow {device}")
            return DENY
        self.log(device, f"came with another key. If that is right: sudo streammesh-device reset {device}")
        return UNVERIFIED

    def log(self, device, text):
        if len(self.reported) > 1000:
            self.reported.clear()
        if (device, text) not in self.reported:
            self.reported.add((device, text))
            print("device", device, text, flush=True)


def run(library, config, path):
    devices = Devices(path)

    @AUTHORIZE
    def authorize(_user, request):
        try:
            return devices.authorize(json.loads(request))
        except Exception as e:  # an error must not become "allow"
            print("authorize:", e, file=sys.stderr, flush=True)
            return DENY

    lib = ctypes.CDLL(library)
    lib.sm_open.argtypes = [ctypes.c_char_p, AUTHORIZE, ctypes.c_void_p]
    lib.sm_open.restype = ctypes.c_int64
    lib.sm_close.argtypes = [ctypes.c_int64]
    lib.sm_stats.argtypes = [ctypes.c_int64]
    lib.sm_stats.restype = lib.sm_error.restype = ctypes.c_void_p
    lib.sm_free.argtypes = [ctypes.c_void_p]

    def text(pointer):
        value = ctypes.string_at(pointer).decode()
        lib.sm_free(pointer)
        return value

    with open(config, "rb") as f:
        server = lib.sm_open(f.read(), authorize, None)
    if not server:
        sys.exit("cannot start: " + text(lib.sm_error()))
    print("running", flush=True)
    stop = threading.Event()
    for name in (signal.SIGINT, signal.SIGTERM):
        signal.signal(name, lambda *_: stop.set())
    last = ""
    while not stop.wait(10):
        lines = []
        for c in json.loads(text(lib.sm_stats(server))):
            lines.append(
                f"channel {c['number']}: {c['viewers']} sharing, {c['links']} links, "
                f"{c['server_bytes'] >> 20} MB from the server, {c['peer_bytes'] >> 20} MB from viewers"
                + (f", source: {c['error']}" if c.get("error") else "" if c["ready"] else ", waiting for the source")
            )
        if (now := "\n".join(lines)) != last:
            last = now
            print(now, flush=True)
    lib.sm_close(server)


def main(args):
    if len(args) == 4 and args[0] == "run":
        run(*args[1:])
    elif len(args) == 2 and args[0] == "list":
        for device, fingerprint in sorted(read(args[1]).items()):
            print(device, fingerprint or "(not connected yet)")
    elif len(args) >= 3 and args[0] in ("allow", "reset", "remove"):
        for device in args[2:]:
            if not re.fullmatch(r"[A-Za-z0-9_-]{1,128}", device):
                sys.exit(f"not a device number: {device}")
        with edit(args[1]) as devices:
            for device in args[2:]:
                if args[0] == "allow":
                    devices.setdefault(device, "")
                elif device not in devices:
                    print(device, "is not in the list")
                elif args[0] == "reset":
                    devices[device] = ""
                else:
                    del devices[device]
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv[1:])
