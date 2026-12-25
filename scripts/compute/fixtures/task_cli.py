#!/opt/relaymux/venv/bin/python3
"""Offline Modal CLI fixture for the container boundary test."""
import json
import os
from pathlib import Path
import socket
import sys
import time
from urllib.parse import urlsplit

from grpclib.metadata import encode_metadata
from modal.client import _get_metadata
from modal_proto import api_pb2

args = sys.argv[1:]
account = os.environ["MODAL_TOKEN_ID"]
assert account in {"a", "b"}
assert os.environ["MODAL_TOKEN_SECRET"] == "fixture-" + account
if args in (["token", "info"], ["environment", "list", "--json"]):
    assert "MODAL_ENVIRONMENT" not in os.environ
else:
    assert os.environ["MODAL_ENVIRONMENT"] == "stage-" + account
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
    print(json.dumps([{"name": f"ns{account}-demo", "state": "deployed", "app_id": "ap-fixture"}] * count))
elif args[:3] == ["workspace", "proxy-tokens", "create"]:
    print(json.dumps({"Modal-Key": "wk-fixturekey", "Modal-Secret": "ws-fixturesecret"}))
elif args[:3] == ["workspace", "proxy-tokens", "allow"]:
    assert args[-1] == "stage-" + account
elif args[:2] == ["secret", "create"]:
    assert any(item.startswith("RELAYMUX_APP_NAME=ns" + account + "-") for item in args)
elif args[0] == "deploy":
    assert Path(args[1]).is_file() and Path(args[1]).parent == Path(os.environ["HOME"])
    print(f"https://fixture--ns{account}-web-app.modal.run")
elif args[0] == "run":
    assert Path(args[1].split("::")[0]).is_file()
else:
    sys.exit(3)
