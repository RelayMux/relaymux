#!/opt/relaymux/venv/bin/python3
"""Offline Modal CLI fixture for the container boundary test."""
import http.client
import json
import os
from pathlib import Path
import socket
import socketserver
import sys
import time
from threading import Lock
from types import SimpleNamespace
from urllib.parse import urlsplit

from grpclib.metadata import encode_metadata
from modal.client import _get_metadata
from modal_proto import api_pb2


def fixture_call(operation, app, seconds=None):
    account = os.environ["MODAL_TOKEN_ID"]
    assert os.environ["MODAL_TOKEN_SECRET"] == "fixture-" + account
    proxy = urlsplit(os.environ["HTTPS_PROXY"])
    connection = http.client.HTTPConnection(proxy.hostname, proxy.port, timeout=3)
    connection.set_tunnel("sdk.test", 80)
    try:
        connection.request("POST", "/", json.dumps({
            "target": [account, os.environ["MODAL_ENVIRONMENT"], app],
            "operation": operation, "seconds": seconds,
        }))
        response = connection.getresponse()
        assert response.status == 200
        return json.load(response)
    finally:
        connection.close()


class FakeAutoscaler:
    def __init__(self, app):
        self.app = app

    def update(self, **changes):
        assert set(changes) == {"scaledown_window"}
        fixture_call("update", self.app, changes["scaledown_window"])
        # This return value deliberately differs from the subsequent readback.
        return SimpleNamespace(scaledown_window=2)

    def settings(self):
        return SimpleNamespace(**fixture_call("settings", self.app))


class Cls:
    @staticmethod
    def from_name(app, worker, *, environment_name):
        assert worker == "MiniMaxH3Worker"
        assert environment_name == os.environ["MODAL_ENVIRONMENT"]
        return lambda: SimpleNamespace(generate=SimpleNamespace(autoscaler=FakeAutoscaler(app)))


class Proxy(socketserver.StreamRequestHandler):
    windows = {("a", "stage-a", "nsa-demo"): 60, ("a", "prod-a", "nsa-other"): 90, ("b", "stage-b", "nsa-demo"): 120}
    worker_limits = {"min_containers": 0, "max_containers": 4, "buffer_containers": 1}
    web_settings = {"scaledown_window": 15, "min_containers": 1, "max_containers": 7, "buffer_containers": 2}
    lock = Lock()

    def handle(self):
        line = self.rfile.readline()
        self.read_headers()
        if not line.startswith(b"CONNECT "):
            return
        self.wfile.write(b"HTTP/1.1 200 OK\r\n\r\n")
        if b"ip.test" in line:
            self.rfile.readline()
            self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\n192.0.2.10")
        elif b"sdk.test" in line:
            assert self.rfile.readline().startswith(b"POST / ")
            headers = self.read_headers()
            request = json.loads(self.rfile.read(int(headers["content-length"])))
            with self.lock:
                result = self.control(request)
            body = json.dumps(result).encode()
            self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: " + str(len(body)).encode() + b"\r\n\r\n" + body)

    def read_headers(self):
        headers = {}
        while line := self.rfile.readline().strip():
            key, _, value = line.decode().partition(":")
            headers[key.lower()] = value.strip()
        return headers

    def control(self, request):
        target = tuple(request["target"])
        assert target in self.windows
        operation, seconds = request["operation"], request["seconds"]
        if operation in {"update", "deploy"}:
            assert type(seconds) is int
            self.windows[target] = seconds
        elif operation == "web":
            return self.web_settings
        else:
            assert operation == "settings"
        return {"scaledown_window": self.windows[target], **self.worker_limits}


def main():
    args = sys.argv[1:]
    account = os.environ["MODAL_TOKEN_ID"]
    assert account in {"a", "b"}
    assert os.environ["MODAL_TOKEN_SECRET"] == "fixture-" + account
    if args in (["token", "info"], ["environment", "list", "--json"]):
        assert "MODAL_ENVIRONMENT" not in os.environ
    else:
        assert os.environ["MODAL_ENVIRONMENT"] in ({"stage-a", "prod-a"} if account == "a" else {"stage-b"})
    assert "MODAL_OVERRIDE_HEADERS" not in os.environ
    assert not Path("/var/run/docker.sock").exists()
    assert not Path("/run/relaymux-runner/launcher.sock").exists()
    assert not Path("/tmp/other-" + ("b" if account == "a" else "a")).exists()
    Path("/tmp/other-" + account).touch()
    meta = _get_metadata(api_pb2.CLIENT_TYPE_CLIENT, None, "1.7.1")
    encode_metadata(meta)
    assert meta["x-modal-node"] == socket.gethostname()
    count = 1 if account == "a" else 2

    if args == ["token", "info"]:
        time.sleep(1.4)
        print(f"Workspace: test-{account} (ta-{account})")
    elif args == ["environment", "list", "--json"]:
        rows = [{"name": "stage-" + account}]
        if account == "b":
            rows.append({"name": "production.legacy"})
        print(json.dumps(rows))
    elif args == ["secret", "list", "--json"]:
        names = ["registry-" + account, "private-" + account, "registry-" + account]
        if account == "b":
            names.append("x")
        print(json.dumps([{"name": name, "value": "fixture-never-return-" + account} for name in names]))
    elif args == ["billing", "summary", "--for", "2025-01", "--json"]:
        print(json.dumps({"metered_cost": "1.000001", "billed_cost": "0.900001",
                          "adjustments": {"credit": "-0.10"}, "metered_cost_breakdown": {"gpu": "1.000001"}}))
    elif args == ["billing", "report", "--start", "2025-01-01", "--end", "2025-02-01",
                  "--resolution", "d", "--show-resources", "--json"]:
        if account == "b":
            print("Permission denied for this workspace plan", file=sys.stderr)
            sys.exit(1)
        print(json.dumps([
            {"object_id": "ap-fixture", "environment": "stage-a", "cost": "0.0000009"},
            {"object_id": "ap-fixture", "environment": "stage-a", "cost": "0.2499991"},
            {"object_id": "", "environment": "", "cost": "0.75"},
        ]))
    elif args == ["app", "list", "--json"]:
        rows = [{"name": f"ns{account}-demo", "state": "deployed", "app_id": "ap-fixture"}] * count
        if account == "b":
            rows[-1] = {"name": "nsa-demo", "state": "deployed", "app_id": "ap-fixtureb"}
        if os.environ["MODAL_ENVIRONMENT"] == "prod-a":
            rows = [{"name": "nsa-other", "state": "deployed", "app_id": "ap-fixturea2"}]
        print(json.dumps(rows))
    elif args[:3] == ["workspace", "proxy-tokens", "create"]:
        print(json.dumps({"Modal-Key": "wk-fixturekey", "Modal-Secret": "ws-fixturesecret"}))
    elif args[:3] == ["workspace", "proxy-tokens", "allow"]:
        assert args[-1] == "stage-" + account
    elif args[:2] == ["secret", "create"]:
        assert any(item.startswith("RELAYMUX_APP_NAME=ns" + account + "-") for item in args)
    elif args[0] == "deploy":
        assert Path(args[1]).is_file() and Path(args[1]).parent == Path(os.environ["HOME"])
        scaledown = os.environ.get("RELAYMUX_SCALEDOWN_WINDOW")
        if scaledown and os.environ.get("HTTPS_PROXY"):
            fixture_call("deploy", os.environ["RELAYMUX_APP_NAME"], int(scaledown))
        print(f"https://fixture--ns{account}-web-app.modal.run")
    elif args[0] == "run":
        assert Path(args[1].split("::")[0]).is_file()
    else:
        sys.exit(3)

if __name__ == "__main__":
    if sys.argv[1:] == ["serve-proxy"]:
        socketserver.ThreadingTCPServer(("0.0.0.0", 9080), Proxy).serve_forever()
    else:
        main()
