"""Private Compute launcher. Only this service can talk to the Docker daemon."""
import asyncio
import contextlib
from collections import OrderedDict
import time
import fcntl
import hashlib
import http.client
import json
import logging
import os
from pathlib import Path
import re
import shutil
import socket
import tempfile
import sys
from urllib.parse import urlencode

from modal_control_ops import AUTOSCALER_ACTIONS, BILLING_ACTION, DISCOVERY_ACTIONS, ControlError
from relaymux_modal_runner import ALLOWED_ACTIONS, normalize_proxy
from task_socket import forward, receive, send

CONTROL = Path("/run/relaymux-runner")
JOBS = Path("/run/relaymux-jobs")
PYTHON = "/opt/relaymux/venv/bin/python3"
ENTRY = "/opt/relaymux/tasks/task_entry.py"
OWNER = "io.relaymux.task.owner"
RUNNER_HASH = hashlib.sha256(b"\0".join(
    Path(__file__).with_name(name).read_bytes().replace(b"\r\n", b"\n")
    for name in ("relaymux_modal_runner.py", "modal_control_ops.py")
)).hexdigest()
PROTOCOL_VERSION = 1


def readiness():
    version = Path(__file__).with_name("release-version").read_text(encoding="ascii").strip()
    if not version:
        raise RuntimeError("launcher release version unavailable")
    return {"ok": True, "status": "ready", "launcher_version": version,
            "protocol_version": PROTOCOL_VERSION, "runner_sha256": RUNNER_HASH}


class Docker(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(15)
        self.sock.connect("/var/run/docker.sock")


class DockerOperationError(RuntimeError):
    """Docker status without response details, request data or credentials."""

    def __init__(self, method, resource, status):
        super().__init__(f"Docker {method} {resource} failed (HTTP {status})")
        self.status = status


def engine(method, path, body=None, *, missing_ok=False):
    with contextlib.closing(Docker("localhost")) as client:
        client.request(method, "/v1.46" + path, json.dumps(body) if body is not None else None,
                       {"Content-Type": "application/json"})
        response = client.getresponse()
        data = response.read()
        if response.status == 404 and missing_ok:
            return None
        if not 200 <= response.status < 300:
            resource = path.split("/", 2)[1].split("?", 1)[0]
            raise DockerOperationError(method, resource, response.status)
        return json.loads(data) if data else None


class Launcher:
    def __init__(self):
        info = engine("GET", "/containers/" + socket.gethostname() + "/json")
        self.image = info["Image"]
        self.volume = next(m["Name"] for m in info["Mounts"]
                           if m["Destination"] == str(JOBS) and m["Type"] == "volume")
        self.owner = hashlib.sha256(self.volume.encode()).hexdigest()[:20]
        self.active = set()
        self.receipts = OrderedDict()
        self.slots = asyncio.Semaphore(8)

    def clean_orphans(self):
        query = urlencode({"all": "1", "filters": json.dumps({"label": [f"{OWNER}={self.owner}"]})})
        for container in engine("GET", "/containers/json?" + query):
            self.remove(container["Id"])
        for network in engine("GET", "/networks?" + urlencode({"filters": json.dumps({"label": [f"{OWNER}={self.owner}"]})})):
            engine("DELETE", "/networks/" + network["Id"], missing_ok=True)
        for directory in JOBS.glob("task-*"):
            if directory.is_dir():
                shutil.rmtree(directory)

    @staticmethod
    def remove(cid):
        until = time.monotonic() + 5
        while True:
            try:
                engine("DELETE", f"/containers/{cid}?force=1&v=1", missing_ok=True)
                return
            except DockerOperationError as exc:
                # AutoRemove can be deleting the same task after its reply.
                # Wait for removal so its private network can also be deleted.
                if exc.status != 409 or time.monotonic() >= until:
                    raise
                time.sleep(0.05)

    def config(self, req, directory, network):
        # The frame can never supply a Docker image, executable, mount, or host path.
        mount = {"Type": "volume", "Source": self.volume, "Target": "/run/job", "ReadOnly": True,
                 "VolumeOptions": {"NoCopy": True, "Subpath": directory.name}}
        return {"Image": self.image, "Entrypoint": [PYTHON, "-B", ENTRY], "Cmd": [],
                "User": "65532:65532", "WorkingDir": "/tmp", "Healthcheck": {"Test": ["NONE"]},
                "Labels": {OWNER: self.owner, "io.relaymux.connection": req["connection_id"],
                           "io.relaymux.job": req["job_id"], "io.relaymux.deployment": req.get("deployment_id", "")},
                "HostConfig": {"AutoRemove": True, "ReadonlyRootfs": True, "CapDrop": ["ALL"], "PidsLimit": 128,
                               "Memory": 1024 << 20, "SecurityOpt": ["no-new-privileges"],
                               "LogConfig": {"Type": "none"},
                               "NetworkMode": network,
                               "Tmpfs": {"/tmp": "rw,nosuid,nodev,size=256m,mode=1777",
                                         "/data": "rw,noexec,nosuid,nodev,size=1m,mode=0700"},
                               "Mounts": [mount]}}

    async def run_job(self, req, directory):
        result = asyncio.get_running_loop().create_future()
        connected = False

        async def exchange(reader, writer):
            nonlocal connected
            try:
                if connected:
                    return
                connected = True
                await send(writer, req)
                reply = await receive(reader)
                if not result.done():
                    result.set_result(reply)
            except Exception:
                if not result.done():
                    result.set_exception(RuntimeError("lost job response"))
            finally:
                writer.close()

        async with contextlib.AsyncExitStack() as stack:
            async def listen(name, callback):
                path = directory / name
                server = await asyncio.start_unix_server(callback, path)
                await stack.enter_async_context(server)
                path.chmod(0o666)

            await listen("request.sock", exchange)
            if req["egress_mode"] == "proxy_required":
                proxy = normalize_proxy(req["proxy_url"])
                async def tunnel(r, w):
                    await forward(r, w, lambda: asyncio.open_connection(proxy["host"], proxy["port"]))
                await listen("proxy.sock", tunnel)
            owner = [self.owner, req["connection_id"], req.get("deployment_id") or req["job_id"]]
            name = "rm-job-" + hashlib.sha256(json.dumps(owner).encode()).hexdigest()[:32]
            network = "none"
            if req["egress_mode"] == "direct":
                net = await asyncio.to_thread(engine, "POST", "/networks/create",
                                             {"Name": name, "Driver": "bridge", "Labels": {OWNER: self.owner}})
                network = net["Id"]
                stack.push_async_callback(asyncio.to_thread, engine, "DELETE", "/networks/" + network, missing_ok=True)
            container = await asyncio.to_thread(engine, "POST", "/containers/create?" + urlencode({"name": name}),
                                                self.config(req, directory, network))
            cid = container["Id"]
            try:
                await asyncio.to_thread(engine, "POST", f"/containers/{cid}/start")
                while not result.done():
                    done, _ = await asyncio.wait([result], timeout=2)
                    if done:
                        break
                    info = await asyncio.to_thread(engine, "GET", f"/containers/{cid}/json", missing_ok=True)
                    if (not info or not info["State"]["Running"]) and not result.done():
                        raise RuntimeError("job exited without a response")
                return result.result()
            finally:
                await asyncio.to_thread(self.remove, cid)

    async def dispatch(self, req):
        if req.get("runner_sha256") != RUNNER_HASH:
            raise ControlError("launcher", "gateway and launcher runner versions differ")
        if req.get("action") not in ALLOWED_ACTIONS or req.get("egress_mode") not in {"direct", "proxy_required"}:
            raise ValueError("invalid job operation or egress mode")
        if req["egress_mode"] == "direct" and req.get("proxy_url"):
            raise ValueError("a bound proxy requires restricted egress")
        if req["egress_mode"] == "proxy_required":
            try:
                normalize_proxy(req.get("proxy_url"))
            except ValueError:
                raise ControlError("proxy", "invalid Modal proxy configuration") from None
        for field in ("connection_id", "job_id"):
            if not re.fullmatch(r"[A-Za-z0-9_-]{1,96}", str(req.get(field, ""))):
                raise ValueError("missing task identity")
        action = req["action"]
        deployment_action = action not in DISCOVERY_ACTIONS and action not in ("verify_connection", BILLING_ACTION)
        if deployment_action and not re.fullmatch(r"[A-Za-z0-9_-]{1,96}", str(req.get("deployment_id", ""))):
            raise ValueError("missing deployment identity")
        if action != "discover_target" and not all(req.get(k) for k in ("workspace_id", "environment_name")):
            raise ControlError("environment", "configure the workspace ID and target environment")
        if deployment_action:
            namespace = req.get("namespace", "")
            if not re.fullmatch(r"[a-z0-9][a-z0-9-]{2,19}", namespace) or not req.get("app_name", "").startswith(namespace + "-"):
                raise ValueError("application outside bound namespace")
        if req["action"] == "deploy":
            pins = json.loads(Path(__file__).with_name("artifact-digests.json").read_text())
            if not req.get("expected_sha256") or pins.get(req.get("artifact_file")) != req["expected_sha256"]:
                raise ValueError("artifact is outside the pinned image catalog")
        req["modal_bin"] = "/opt/relaymux/venv/bin/modal"
        key = (req["connection_id"], req.get("deployment_id") or req["job_id"])
        receipt_key = (req["connection_id"], req.get("deployment_id"), req.get("workspace_id"),
                       req.get("environment_name"), req.get("app_name"), req["job_id"])
        if req["action"] == "deploy" and receipt_key in self.receipts:
            return {"ok": False, "uncertain": True, "error": "deployment already submitted; reconcile original job"}
        if key in self.active:
            return {"ok": False, "uncertain": True, "error": "operation still running for this target"}
        self.active.add(key)
        try:
            async with self.slots:
                with tempfile.TemporaryDirectory(prefix="task-", dir=JOBS) as tmp:
                    directory = Path(tmp)
                    directory.chmod(0o755)
                    timeout = 5700 if action == "deploy" else 335 if action == BILLING_ACTION else 90 if action in AUTOSCALER_ACTIONS else 300
                    async with asyncio.timeout(timeout):
                        reply = await self.run_job(req, directory)
                        return self.recovery_result(req, reply)
        finally:
            self.active.remove(key)

    def recovery_result(self, req, reply):
        # Only a fresh, authenticated observation can recover a completed deployment's result.
        now = time.monotonic()
        while self.receipts and next(iter(self.receipts.values()))[0] <= now:
            self.receipts.popitem(last=False)
        owner = (req["connection_id"], req.get("deployment_id"), req.get("workspace_id"), req.get("environment_name"), req.get("app_name"))
        if req["action"] == "deploy" and reply.get("ok"):
            self.receipts[(*owner, req["job_id"])] = (now + 7200, reply["base_url"], reply["inference_bearer"])
            if len(self.receipts) > 256:
                self.receipts.popitem(last=False)
        elif req["action"] == "inspect" and reply.get("ok") and reply.get("state") == "running":
            receipt = self.receipts.get((*owner, req.get("recover_job_id")))
            if receipt:
                _, reply["base_url"], reply["inference_bearer"] = receipt
        return reply

    async def accept(self, reader, writer):
        try:
            req = await asyncio.wait_for(receive(reader), 10)
            if req == {"action": "health"}:
                reply = readiness()
            else:
                reply = await self.dispatch(req)
        except ControlError as exc:
            reply = {"ok": False, "error_category": exc.category, "error": str(exc)}
        except ValueError as exc:
            reply = {"ok": False, "error": str(exc)}
        except Exception as exc:
            detail = str(exc) if isinstance(exc, DockerOperationError) else type(exc).__name__
            logging.error("task infrastructure failure (%s)", detail)
            reply = {"ok": False, "uncertain": True, "error_category": "launcher", "error": "isolated task interrupted; reconcile remote state"}
        try:
            await send(writer, reply)
        except OSError:
            pass
        finally:
            writer.close()


async def main():
    with (JOBS / ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        path = CONTROL / "launcher.sock"
        path.unlink(missing_ok=True)
        launcher = Launcher()
        launcher.clean_orphans()
        server = await asyncio.start_unix_server(launcher.accept, path)
        path.chmod(0o660)
        async with server:
            await server.serve_forever()


async def healthcheck():
    async with asyncio.timeout(2):
        reader, writer = await asyncio.open_unix_connection(CONTROL / "launcher.sock")
        try:
            await send(writer, {"action": "health"})
            reply = await receive(reader)
            if reply != readiness():
                raise RuntimeError("launcher protocol mismatch")
        finally:
            writer.close()


if __name__ == "__main__":
    asyncio.run(healthcheck() if sys.argv[1:] == ["health"] else main())
