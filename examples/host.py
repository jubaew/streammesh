"""Loads the plugin from Python and decides who may watch.

    python3 examples/host.py build/libstreammesh.so config.json
"""
import ctypes
import json
import signal
import sys
import threading

AUTHORIZE = ctypes.CFUNCTYPE(ctypes.c_int, ctypes.c_void_p, ctypes.c_char_p)
ALLOW, DENY, UNVERIFIED = 0, 403, 428

# Your user database. The fingerprint is stored on first use: a device number
# can be copied, the private key behind the fingerprint cannot.
devices = {"demo-device": None}


@AUTHORIZE  # keep this object alive as long as the server runs
def authorize(_user, request):
    try:
        r = json.loads(request)
        if r["device"] not in devices:
            return DENY
        known = devices[r["device"]]
        if known is None:
            devices[r["device"]] = known = r["fingerprint"]
        return ALLOW if known == r["fingerprint"] else UNVERIFIED
    except Exception as e:  # an exception must not become "allow"
        print(e, file=sys.stderr)
        return DENY


def load(path):
    lib = ctypes.CDLL(path)
    lib.sm_open.argtypes = [ctypes.c_char_p, AUTHORIZE, ctypes.c_void_p]
    lib.sm_open.restype = ctypes.c_int64
    lib.sm_push.argtypes = [ctypes.c_int64, ctypes.c_int, ctypes.c_char_p, ctypes.c_size_t, ctypes.c_int]
    lib.sm_stats.argtypes = [ctypes.c_int64]
    lib.sm_stats.restype = ctypes.c_void_p
    lib.sm_error.restype = ctypes.c_void_p
    lib.sm_free.argtypes = [ctypes.c_void_p]
    lib.sm_close.argtypes = [ctypes.c_int64]
    return lib


def text(lib, pointer):
    value = ctypes.string_at(pointer).decode()
    lib.sm_free(pointer)
    return value


if __name__ == "__main__":
    lib = load(sys.argv[1])
    with open(sys.argv[2], "rb") as f:
        server = lib.sm_open(f.read(), authorize, None)
    if not server:
        sys.exit(text(lib, lib.sm_error()))
    stop = threading.Event()
    for name in (signal.SIGINT, signal.SIGTERM):
        signal.signal(name, lambda *_: stop.set())
    while not stop.wait(5):
        print(text(lib, lib.sm_stats(server)), flush=True)
    lib.sm_close(server)
