"""Run offline against a locally built runtime-compute image. Requires Docker Engine 27+."""
import base64
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import uuid

ROOT = Path(__file__).resolve().parents[2]
IMAGE = sys.argv[1] if len(sys.argv) > 1 else "relaymux:task-b-local"
PREFIX = "rm-test-" + uuid.uuid4().hex[:12]
FIXTURE = PREFIX + ":fixture"
PY = "/opt/relaymux/venv/bin/python3"
CODE = "/opt/relaymux/tasks"
OWNER = hashlib.sha256((PREFIX + "-jobs").encode()).hexdigest()[:20]
PIN = hashlib.sha256(b"\0".join(
    (ROOT / "internal/compute/adapters" / name).read_bytes().replace(b"\r\n", b"\n")
    for name in ("relaymux_modal_runner.py", "modal_control_ops.py")
)).hexdigest()
CLIENT = """
import asyncio, json, sys
sys.path.insert(0, '/opt/relaymux/tasks')
from task_socket import receive, send
async def run():
    r,w = await asyncio.open_unix_connection('/run/relaymux-runner/launcher.sock')
    await send(w,json.load(sys.stdin))
    result=await receive(r)
    print(json.dumps(result))
asyncio.run(run())
"""


def docker(*args, data=None, check=True, timeout=75):
    result = subprocess.run(["docker", *args], input=data, capture_output=True, text=True,
                            encoding="utf-8", errors="replace", timeout=timeout)
    if check and result.returncode:
        raise RuntimeError(f"docker {args[0]} failed: {result.stderr[-700:]}")
    return result.stdout.strip()


def call(req, abandon=False):
    output = docker("exec", "-i", "--user", "65532:65532", PREFIX + "-client",
                    PY, "-c", CLIENT.replace("result=await receive(r)", "w.close(); await w.wait_closed(); result={}") if abandon else CLIENT, data=json.dumps(req))
    return json.loads(output)


def request(account, job, **kwargs):
    return {"runner_sha256": PIN, "action": "verify_connection", "connection_id": "conn-" + account,
            "workspace_id": "ta-" + account, "environment_name": "stage-" + account, "job_id": job,
            "modal_token_id": account, "modal_token_secret": "fixture-" + account, "egress_mode": "direct",
            "egress_ip_probe_url": "http://127.0.0.1:1", **kwargs}


def jobs():
    return docker("ps", "-aq", "--filter", "label=io.relaymux.task.owner=" + OWNER).split()


def launcher_failures():
    logs = subprocess.run(["docker", "logs", PREFIX], capture_output=True, text=True, timeout=10, check=False)
    return [line for line in (logs.stdout + logs.stderr).splitlines() if "task infrastructure failure" in line]


def wait_for(condition, timeout=20):
    until = time.monotonic() + timeout
    while time.monotonic() < until:
        value = condition()
        if value:
            return value
        time.sleep(0.15)
    raise AssertionError("container condition timed out")


def start_launcher():
    docker("run", "-d", "--name", PREFIX, "--user", "0:65532", "--network", "bridge", "--read-only",
           "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--tmpfs", "/data",
           "-v", "/var/run/docker.sock:/var/run/docker.sock:ro",
           "-v", PREFIX + "-jobs:/run/relaymux-jobs", "-v", PREFIX + "-ctl:/run/relaymux-runner",
           "--entrypoint", PY, FIXTURE, "-B", CODE + "/task_launcher.py")
    wait_for(lambda: docker("exec", PREFIX, "sh", "-c",
                            "/opt/relaymux/venv/bin/python3 -B /opt/relaymux/tasks/task_launcher.py health && echo ready", check=False))


def main():
    with tempfile.TemporaryDirectory() as tmp:
        directory = Path(tmp)
        fixture = ROOT / "scripts/compute/fixtures/task_cli.py"
        (directory / "modal").write_bytes(fixture.read_bytes().replace(b"\r\n", b"\n"))
        (directory / "Dockerfile").write_text("FROM " + IMAGE + "\nCOPY --chmod=755 modal /opt/relaymux/venv/bin/modal\n")
        docker("build", "-q", "-t", FIXTURE, tmp, timeout=120)
    start_launcher()
    docker("run", "-d", "--name", PREFIX + "-client", "--network", "none", "--read-only", "--user", "65532:65532",
           "-v", PREFIX + "-ctl:/run/relaymux-runner:ro", "--entrypoint", "sleep", IMAGE, "480")
    handshake = call({"action": "health"})
    assert handshake == {
        "ok": True, "status": "ready", "protocol_version": 1, "runner_sha256": PIN,
        "launcher_version": docker("exec", PREFIX, "cat", CODE + "/release-version"),
    }
    assert not jobs()
    docker("exec", PREFIX, PY, "-B", "-c", f"""
import sys
from unittest.mock import patch
sys.path.insert(0, {CODE!r})
import task_launcher
conflict = task_launcher.DockerOperationError("DELETE", "containers", 409)
with patch.object(task_launcher, "engine", side_effect=[conflict, None]) as engine:
    task_launcher.Launcher.remove("fixture")
    assert engine.call_count == 2
""")
    with ThreadPoolExecutor(2) as pool:
        futures = [pool.submit(call, request(a, "verify-" + a)) for a in "ab"]
        wait_for(lambda: len(jobs()) == 2)
        specs = json.loads(docker("inspect", *jobs()))
        assert len({s["HostConfig"]["NetworkMode"] for s in specs}) == 2
        assert len({s["Config"]["Hostname"] for s in specs}) == 2
        for spec in specs:
            assert spec["Config"]["User"] == "65532:65532" and spec["HostConfig"]["ReadonlyRootfs"]
            assert spec["HostConfig"]["LogConfig"]["Type"] == "none"
            assert "fixture-" not in json.dumps(spec["Config"]["Env"])
            assert {m["Destination"] for m in spec["Mounts"]} <= {"/run/job", "/tmp", "/data"}
        replies = [f.result() for f in futures]
        if [r.get("app_count") for r in replies] != [1, 2]:
            raise AssertionError(f"parallel accounts did not return their own app counts: {launcher_failures()}")
    def discover(account, **options):
        return request(account, "discover-" + account, action="discover_target",
                       workspace_id="", environment_name="", **options)

    for action in ("discover_target", "list_secrets"):
        with ThreadPoolExecutor(2) as pool:
            requests = [discover(a) if action == "discover_target" else request(a, "secrets-" + a, action=action)
                        for a in "ab"]
            futures = [pool.submit(call, req) for req in requests]
            wait_for(lambda: len(jobs()) == 2)
            replies = [future.result() for future in futures]
        if action == "discover_target":
            assert replies == [
                {"ok": True, "workspace_id": "ta-a", "workspace_name": "test-a", "environments": ["stage-a"]},
                {"ok": True, "workspace_id": "ta-b", "workspace_name": "test-b", "environments": ["production.legacy", "stage-b"]},
            ]
        else:
            assert replies == [
                {"ok": True, "secret_names": ["private-a", "registry-a"]},
                {"ok": True, "secret_names": ["private-b", "registry-b", "x"]},
            ]
    assert call(request("a", "wrong-secret-target", action="list_secrets", workspace_id="ta-b"))["error_category"] == "environment"
    assert not call(request("a", "wrong-version", runner_sha256="0" * 64))["ok"]
    assert "workspace" in call(request("a", "wrong", workspace_id="ta-b"))["error"]

    billing = [request(a, "billing-" + a, action="billing_sync", period="2025-01") for a in "ab"]
    with ThreadPoolExecutor(2) as pool:
        billed = list(pool.map(call, billing))
    first, second = (reply["billing"] for reply in billed)
    assert first["billing_account_id"] == "ta-a" and first["detail_status"] == "available"
    assert first["summary"]["adjusted_micro"] == "900001" and first["summary"]["adjustments_micro"] == "-100000"
    assert any(row["resource_id"] == "ap-fixture" and row["metered_micro"] == "250000" for row in first["resources"])
    assert second["billing_account_id"] == "ta-b" and second["detail_status"] == "no_permission"
    assert second["summary"] == first["summary"] and second["resources"] == []
    wrong = call({**billing[0], "workspace_id": "ta-b"})
    assert wrong["error_category"] == "environment" and "billing" not in wrong

    docker("exec", PREFIX, PY, "-B", "-c", f"""
import subprocess, sys
from types import SimpleNamespace
sys.path.insert(0, {CODE!r})
from modal_control_ops import billing_query, ControlError
ticks = [0]
def sleep(delay):
    ticks[0] += delay
def run(args, timeout):
    assert timeout > 0
    if ticks[0] < 125:
        return subprocess.CompletedProcess(args, 1, "", "Status.UNAVAILABLE")
    return subprocess.CompletedProcess(args, 0, '{{"ok": true}}', "")
assert billing_query(SimpleNamespace(run=run), [], None, clock=lambda: ticks[0], sleep=sleep)["ok"]
ticks[0] = 0
try:
    billing_query(SimpleNamespace(run=lambda args, timeout: subprocess.CompletedProcess(args, 1, "", "Permission denied")),
                  [], None, clock=lambda: ticks[0], sleep=sleep)
    raise AssertionError("permission failure was ignored")
except ControlError as exc:
    assert exc.category == "billing_permission" and ticks[0] == 0
""")

    # The upstream CONNECT fixture accepts only the probe and returns a fixed IP.
    server = """import socketserver
class Proxy(socketserver.StreamRequestHandler):
    def handle(self):
        line=self.rfile.readline()
        while self.rfile.readline().strip(): pass
        if not line.startswith(b'CONNECT '): return
        self.wfile.write(b'HTTP/1.1 200 OK\\r\\n\\r\\n')
        if b'ip.test' in line:
            self.rfile.readline()
            self.wfile.write(b'HTTP/1.1 200 OK\\r\\nContent-Length: 10\\r\\n\\r\\n192.0.2.10')
socketserver.ThreadingTCPServer(('0.0.0.0',9080), Proxy).serve_forever()"""
    proxy = PREFIX + "-proxy"
    docker("run", "-d", "--name", proxy, "--entrypoint", PY, IMAGE, "-c", server)
    ip = docker("inspect", "-f", "{{.NetworkSettings.IPAddress}}", proxy)
    bound = request("a", "proxy", egress_mode="proxy_required", proxy_url="http://" + ip + ":9080",
                    egress_ip_probe_url="http://ip.test", proxy_probe_host="api.modal.com")
    with ThreadPoolExecutor(1) as pool:
        result = pool.submit(call, bound)
        cid = wait_for(lambda: next(iter(jobs()), None))
        spec = json.loads(docker("inspect", cid))[0]
        assert spec["HostConfig"]["NetworkMode"] == "none"
        assert result.result().get("egress_ip") == "192.0.2.10", launcher_failures()
    assert call({**bound, "action": "list_secrets"}).get("secret_names") == ["private-a", "registry-a"]
    assert call(discover("a", egress_mode="proxy_required", proxy_url=bound["proxy_url"])).get("environments") == ["stage-a"]
    docker("rm", "-fv", proxy)
    for req in (bound, {**bound, "action": "list_secrets"}, {**bound, "action": "billing_sync", "period": "2025-01"}, discover("a", egress_mode="proxy_required", proxy_url=bound["proxy_url"])):
        reply = call(req)
        assert not reply["ok"] and reply["error_category"] == "proxy"
        assert "secret_names" not in reply and "environments" not in reply

    catalog = ROOT / "internal/compute/artifacts/modal"
    entry = json.loads((catalog / "catalog.json").read_text(encoding="utf-8"))[0]
    filename = entry["runtime"]["artifact_file"]
    parts = sorted((catalog / Path(filename).stem).glob("*.py"))
    if entry["modality"] == "image":
        parts.append(catalog / "shared/image_tasks.py")
    source = b"\n\n".join(p.read_bytes().replace(b"\r\n", b"\n") for p in parts)
    deploy = request("a", "dispatch", action="deploy", namespace="nsa", app_name="nsa-demo",
                     deployment_id="deployment", artifact_file=filename,
                     volume_name="nsa-models", secret_name="nsa-auth", flashvsr_app_name="nsa-video",
                     proxy_token_name="nsa-edge", artifact_source=base64.b64encode(source).decode(),
                     expected_sha256=hashlib.sha256(source).hexdigest())
    assert not call({**deploy, "artifact_source": "YQ=="})["ok"]
    identified = call({**deploy, "job_id": "billing-id-readback", "deployment_id": "billing-id-readback"})
    assert identified.get("remote_app_id") == "ap-fixture"
    # Simulate the gateway disappearing after dispatch. The launcher finishes the
    # single mutation and supplies its result only to its matching recovery job.
    call(deploy, abandon=True)
    wait_for(jobs)
    assert call(deploy).get("uncertain") is True
    observe = request("a", "observe", action="inspect", deployment_id="deployment", namespace="nsa",
                      app_name="nsa-demo", recover_job_id="dispatch")
    def reconcile():
        reply = call(observe)
        if reply.get("error") == "operation still running for this target":
            return None
        assert reply.get("state") == "running", reply.get("error")
        return reply

    recovered = wait_for(reconcile)
    assert recovered.get("inference_bearer")
    assert call(deploy).get("error") == "deployment already submitted; reconcile original job"
    assert not call({**observe, "recover_job_id": "another-job"}).get("inference_bearer")

    # Kill only this test launcher's process and confirm an orphan is reaped on boot.
    with ThreadPoolExecutor(1) as pool:
        interrupted = pool.submit(call, request("a", "interrupt"))
        wait_for(jobs)
        docker("kill", PREFIX)
        try:
            interrupted.result()
        except RuntimeError:
            pass
        docker("rm", "-v", PREFIX)
        start_launcher()
        wait_for(lambda: not jobs())
        assert call(request("b", "after-restart"))["ok"]
    print("passed: account billing, delayed retry, concurrent account discovery and verification, names-only Secret lists, workspace mismatch, proxy-only network, failed proxy, artifact integrity, mutation fence, receipt ownership, restart cleanup")


if __name__ == "__main__":
    try:
        main()
    finally:
        for name in [PREFIX, PREFIX + "-client", PREFIX + "-proxy", *jobs()]:
            docker("rm", "-fv", name, check=False)
        for net in docker("network", "ls", "-q", "--filter", "label=io.relaymux.task.owner=" + OWNER).split():
            docker("network", "rm", net)
        for volume in (PREFIX + "-ctl", PREFIX + "-jobs"):
            docker("volume", "rm", volume, check=False)
        docker("image", "rm", FIXTURE, check=False)
