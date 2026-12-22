"""Run only in a disposable container with its own bus, home and keyring."""

import json
import os
import subprocess
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

assert os.getuid() == 1000, "Native test must run as the container's isolated user"
assert Path.home() == Path("/home/cli-test"), "Refuse a shared home/keychain"
password = b"non-secret-container-fixture\n"
daemon = subprocess.run(
    ["gnome-keyring-daemon", "--unlock", "--components=secrets"],
    input=password,
    capture_output=True,
    check=True,
    timeout=10,
)
print("Native Linux Secret Service:")
subprocess.run(["uname", "-srmo"], check=True)
subprocess.run(["dpkg-query", "-W", "dbus", "gnome-keyring", "openssl", "curl", "ca-certificates"], check=True)


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        key = self.headers.get("Authorization")
        status = 200 if key in {"Bearer valid-key", "Bearer replacement-key"} else 401
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        data = (
            {"code": "AUTH_INVALID", "message": "Denied", "request_id": "test"}
            if status == 401
            else {
                "id": "abcdef00-0000-4000-8000-000000000001",
                "api_key_id": (
                    "abcdef00-0000-4000-8000-000000000003"
                    if key == "Bearer replacement-key"
                    else "abcdef00-0000-4000-8000-000000000002"
                ),
                "status": "ACTIVE",
                "auth_kind": "key",
            }
        )
        self.wfile.write(json.dumps(data).encode())

    def log_message(self, *args):
        pass


server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
thread = threading.Thread(target=server.serve_forever, daemon=True)
thread.start()
origin = f"http://127.0.0.1:{server.server_port}"
env = {**os.environ, "MATVENUS_API_KEY": "", "MATVENUS_API_URL": origin}


def call(*args, key=None, expected=0):
    result = subprocess.run(
        ["/test/matvenus", "--json", "--allow-local-http", *args],
        input=(key + "\n") if key else None,
        capture_output=True,
        text=True,
        env=env,
        timeout=15,
        check=False,
    )
    assert result.returncode == expected, result.stdout
    assert result.stderr == ""
    for secret in ["valid-key", "invalid-key", "replacement-key"]:
        assert secret not in result.stdout + result.stderr, "Credential leaked"
    return json.loads(result.stdout)


try:
    assert call("login", "--with-key-stdin", key="valid-key")["credential_source"] == "system"
    assert call("auth", "status")["credential_source"] == "system"
    call("login", "--with-key-stdin", key="invalid-key", expected=3)
    assert call("whoami")["auth_kind"] == "key"
    call("login", "--with-key-stdin", key="replacement-key")
    assert call("whoami")["api_key_id"].endswith("000003")
    markers = list((Path.home() / ".config/matvenus/credentials").glob("*.json"))
    assert len(markers) == 1 and "key" not in json.loads(markers[0].read_text())
    assert len(json.loads(markers[0].read_text())["native_slots"]) == 1
    assert call("logout")["logged_out"]
    call("auth", "status", expected=3)
    print("Actual native CLI/HTTP login, reload, invalid login, logout: PASS")
finally:
    call("logout")
    server.shutdown()
    server.server_close()
    thread.join(timeout=5)

for package in ["cmd", "api", "settings", "submissions"]:
    subprocess.run(
        [f"/test/{package}.test", "-test.v", "-test.timeout=60s"],
        check=True,
        timeout=75,
    )

subprocess.run(
    ["/test/credentials.test", "-test.v", "-test.timeout=60s"],
    env={**os.environ, "MATVENUS_TEST_SECRET_SERVICE": "1", "MATVENUS_TEST_DISPOSABLE_KEYRING": "1"},
    check=True,
    timeout=75,
)
print("Native Linux signed installer tests (prepared CLI binaries, no Go toolchain):", flush=True)
subprocess.run(
    ["/test/release.test", "-test.v", "-test.timeout=60s"],
    env={**os.environ, "MATVENUS_TEST_RELEASE_BINARIES": "/test/release-binaries"},
    check=True,
    timeout=75,
)
