"""Where a test runs: a local server, a test server or the live server.

The one owner of that question for every suite here: the server address (BASE) and its kind (TARGET) come from here, and a
suite states where it may run with only(...). Pick the server with ARPG_TARGET=local|test|live, or give its address with
BASE (BASE wins). Default: a local server on port 8099. The test and live servers' addresses are yours to set:
ARPG_TEST_URL and ARPG_LIVE_URL (a BASE that matches neither is "unknown", and only(...) refuses it).

  local    http://127.0.0.1:8099 (any localhost or 127.0.0.1 port is local)   every suite in this folder
  test     ARPG_TEST_URL                                                       every suite in this folder (they only send requests)
  live     ARPG_LIVE_URL                                                       only the suites that say they are safe there, after a deploy

These suites only send requests; none reads or writes the database directly. The logs go to ARPG_LOG_DIR (default: a folder
in the system's temporary directory). HTTPS uses the system's certificates (SSL_CERT_FILE), or ARPG_CA_BUNDLE when set.
"""
import os
import ssl
import sys
import tempfile
from urllib.parse import urlparse

BASES = {
    "local": "http://127.0.0.1:8099",
    "test": os.environ.get("ARPG_TEST_URL", ""),
    "live": os.environ.get("ARPG_LIVE_URL", ""),
}
HOSTS = {"localhost": "local", "127.0.0.1": "local"}
for _kind in ("test", "live"):
    if BASES[_kind]:
        HOSTS[urlparse(BASES[_kind]).hostname or ""] = _kind

_wanted = os.environ.get("ARPG_TARGET", "local")
if not os.environ.get("BASE") and not BASES.get(_wanted):
    sys.exit(f"ARPG_TARGET must be local, or test or live with ARPG_TEST_URL or ARPG_LIVE_URL set (got {_wanted!r})")
BASE = (os.environ.get("BASE") or BASES[_wanted]).rstrip("/")
TARGET = HOSTS.get(urlparse(BASE).hostname or "", "unknown")
LOCAL, TEST, LIVE = TARGET == "local", TARGET == "test", TARGET == "live"

CTX = ssl.create_default_context(cafile=os.environ.get("ARPG_CA_BUNDLE") or None) if BASE.startswith("https") else None

LOG_DIR = os.path.join(os.environ.get("ARPG_LOG_DIR") or os.path.join(tempfile.gettempdir(), "arpg-suite-logs"), "")
os.makedirs(LOG_DIR, exist_ok=True)


def only(*allowed, why):
    """Stop the script unless it runs on one of the allowed targets (local, test, live)."""
    if TARGET not in allowed:
        script = os.path.basename(sys.argv[0]) or "this test"
        sys.exit(f"{script} runs on {' or '.join(allowed)} only ({why}); BASE {BASE} is {TARGET}.")
