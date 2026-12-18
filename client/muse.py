"""Talk to Meta Muse over WhatsApp through a running muse-bridge.

Usage (Python 3.9+, standard library only):
  python muse.py ask "<message>" [--timeout 600] [--settle 20]   send, wait, print Muse's reply
  python muse.py send "<message>"                                 send only
  python muse.py read [-n 15]                                     last N messages of the Muse chat
  python muse.py status                                           bridge health (starts it if down)

Environment:
  MUSE_BRIDGE_URL  bridge address (default http://127.0.0.1:3917)
  MUSE_BRIDGE_DIR  folder with the muse-bridge binary, for auto-start (default: the parent of this folder)

Exit codes: 1 bridge error, 2 Muse did not answer before --timeout.
"""
import argparse, json, os, subprocess, sys, time, urllib.error, urllib.request

BASE = os.environ.get("MUSE_BRIDGE_URL", "http://127.0.0.1:3917").rstrip("/")
DIR = os.environ.get("MUSE_BRIDGE_DIR") or os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
EXE = os.path.join(DIR, "muse-bridge.exe" if os.name == "nt" else "muse-bridge")


def call(path, body=None, timeout=10):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, headers={"content-type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return json.load(r)
    except urllib.error.HTTPError as e:
        sys.exit(f"bridge error {e.code}: {e.read().decode(errors='replace')}")


def start_bridge():
    """Start the bridge in the background with only its own log files as handles.

    If the bridge inherits the caller's stdout pipe, a pipeline such as `muse.py ask ... | tail`
    never gets end-of-file and hangs after the answer is printed.
    """
    with open(os.path.join(DIR, "stdout.log"), "ab") as out, open(os.path.join(DIR, "stderr.log"), "ab") as err:
        kw = dict(cwd=DIR, stdin=subprocess.DEVNULL, stdout=out, stderr=err, close_fds=True)
        if os.name == "nt":
            flags = subprocess.DETACHED_PROCESS | subprocess.CREATE_NEW_PROCESS_GROUP | subprocess.CREATE_NO_WINDOW
            try:  # outlive the caller's job object when the job allows it
                subprocess.Popen([EXE], creationflags=flags | subprocess.CREATE_BREAKAWAY_FROM_JOB, **kw)
            except OSError:
                subprocess.Popen([EXE], creationflags=flags, **kw)
        else:
            subprocess.Popen([EXE], start_new_session=True, **kw)


def ensure_up():
    """Return /health. Start the bridge first if it is not listening."""
    try:
        return call("/health", timeout=3)
    except (urllib.error.URLError, OSError):
        pass
    if not os.path.exists(EXE):
        sys.exit(f"bridge is not running and {EXE} does not exist; build it or set MUSE_BRIDGE_DIR")
    start_bridge()
    h = {}
    for _ in range(20):
        time.sleep(1)
        try:
            h = call("/health", timeout=3)
            if h.get("connected") and h.get("wasaReady"):
                return h
        except (urllib.error.URLError, OSError):
            pass
    sys.exit(f"bridge not ready ({h}); see {DIR}/stdout.log. Not linked yet? Open {BASE}/qr and scan it.")


def ask(msg, timeout, settle):
    ensure_up()
    res = call("/ask", {"text": msg, "timeout": timeout, "settle": settle}, timeout=timeout + 30)
    print("\n\n".join(r["text"] for r in res["replies"]) or "[no reply]")
    if res["timedOut"] and not res["replies"]:
        sys.exit(2)


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(dest="cmd", required=True)
    a = sub.add_parser("ask"); a.add_argument("msg"); a.add_argument("--timeout", type=float, default=600)
    a.add_argument("--settle", type=float, default=20)
    s = sub.add_parser("send"); s.add_argument("msg")
    r = sub.add_parser("read"); r.add_argument("-n", type=int, default=15)
    sub.add_parser("status")
    o = ap.parse_args()
    if o.cmd == "ask":
        ask(o.msg, o.timeout, o.settle)
    elif o.cmd == "send":
        ensure_up(); print(call("/send", {"text": o.msg})["id"])
    elif o.cmd == "read":
        for m in call(f"/history?n={o.n}"):
            print(("ME   " if m["fromMe"] else "MUSE ") + m["text"])
    else:
        print(json.dumps(ensure_up()))
