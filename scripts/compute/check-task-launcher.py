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
        (directory / "sitecustomize.py").write_text(
            "import importlib.machinery, importlib.util, sys\n"
            "if sys.argv[1:] == ['autoscaler']:\n"
            "    import modal\n"
            "    loader = importlib.machinery.SourceFileLoader('task_cli_fixture', '/opt/relaymux/venv/bin/modal')\n"
            "    spec = importlib.util.spec_from_loader(loader.name, loader)\n"
            "    module = importlib.util.module_from_spec(spec)\n"
            "    loader.exec_module(module)\n"
            "    modal.Cls = module.Cls\n",
            encoding="utf-8",
        )
        # Debian's /usr/lib/python3.X/sitecustomize.py shadows venv sitecustomize.py,
        # so trigger the venv hook explicitly via a .pth file for autoscaler subprocesses.
        (directory / "task_fixture.pth").write_text(
            "import os, runpy, sys, sysconfig; "
            "sys.argv[1:] == ['autoscaler'] and runpy.run_path("
            "os.path.join(sysconfig.get_paths()['purelib'], 'sitecustomize.py'))\n",
            encoding="utf-8",
        )
        (directory / "Dockerfile").write_text(
            "FROM " + IMAGE + "\n"
            "USER 0:0\n"
            "COPY --chmod=755 modal /opt/relaymux/venv/bin/modal\n"
            "COPY --chmod=644 sitecustomize.py task_fixture.pth /tmp/\n"
            "RUN /opt/relaymux/venv/bin/python3 -c \"import shutil, sysconfig; p = sysconfig.get_paths()['purelib']; "
            "shutil.move('/tmp/sitecustomize.py', p + '/sitecustomize.py'); "
            "shutil.move('/tmp/task_fixture.pth', p + '/task_fixture.pth')\"\n"
            "USER 65532:65532\n",
            encoding="utf-8",
        )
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

    # Run the stateful fixture proxy that handles CONNECT tunnels for ip.test and sdk.test.
    proxy = PREFIX + "-proxy"
    docker("run", "-d", "--name", proxy, "--entrypoint", "/opt/relaymux/venv/bin/modal", FIXTURE, "serve-proxy")
    wait_for(lambda: docker("exec", proxy, PY, "-c",
                            "import socket; s=socket.create_connection(('127.0.0.1', 9080), 0.5); s.close(); print('ok')",
                            check=False))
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

    def autoscaler_req(account, env, job, action, app, remote_app_id, **kwargs):
        base = request(account, job, action=action, egress_mode="proxy_required",
                       proxy_url=bound["proxy_url"], egress_ip_probe_url="http://ip.test",
                       proxy_probe_host="api.modal.com", environment_name=env,
                       deployment_id="dep-" + job, namespace="nsa", app_name=app,
                       remote_app_id=remote_app_id, worker_class="MiniMaxH3Worker",
                       worker_method="generate")
        return {**bound, **base, **kwargs}

    def proxy_control(target, operation):
        raw = docker("exec", proxy, PY, "-c",
                     "import http.client, json, sys; "
                     "c=http.client.HTTPConnection('127.0.0.1', 9080, timeout=3); "
                     "c.set_tunnel('sdk.test', 80); "
                     "c.request('POST', '/', json.dumps({'target': json.loads(sys.argv[1]), 'operation': sys.argv[2], 'seconds': None})); "
                     "r=c.getresponse(); assert r.status == 200; print(r.read().decode())",
                     json.dumps(target), operation)
        return json.loads(raw)

    limits = {"min_containers": 0, "max_containers": 4, "buffer_containers": 1}
    targets = [
        ("a", "stage-a", "nsa-demo", "ap-fixture", 60),
        ("a", "prod-a", "nsa-other", "ap-fixturea2", 90),
        ("b", "stage-b", "nsa-demo", "ap-fixtureb", 120),
    ]
    for acct, env, app, app_id, want in targets:
        reply = call(autoscaler_req(acct, env, f"read-base-{acct}-{env}", "autoscaler_read", app, app_id))
        assert reply == {"ok": True, "scaledown_window": want, **limits}, reply

    updated = call(autoscaler_req("a", "stage-a", "update-a-stage", "autoscaler_update",
                                  "nsa-demo", "ap-fixture", scaledown_window=20))
    assert updated == {"ok": True, "scaledown_window": 20, **limits}, updated
    assert proxy_control(["a", "stage-a", "nsa-demo"], "web") == {
        "scaledown_window": 15, "min_containers": 1, "max_containers": 7, "buffer_containers": 2,
    }
    for acct, env, app, app_id, want in [("a", "prod-a", "nsa-other", "ap-fixturea2", 90), ("b", "stage-b", "nsa-demo", "ap-fixtureb", 120)]:
        reply = call(autoscaler_req(acct, env, f"read-after-{acct}-{env}", "autoscaler_read", app, app_id))
        assert reply == {"ok": True, "scaledown_window": want, **limits}, reply

    for bad_job, overrides, want_cat in [
        ("bad-class", {"worker_class": "OtherWorker"}, "environment"),
        ("bad-method", {"worker_method": "wrong_method"}, "environment"),
        ("bad-appid", {"remote_app_id": "ap-wrong"}, "environment"),
        ("bad-ws", {"workspace_id": "ta-b"}, "environment"),
        ("bad-low", {"action": "autoscaler_update", "scaledown_window": 1}, "autoscaler_update"),
        ("bad-high", {"action": "autoscaler_update", "scaledown_window": 3601}, "autoscaler_update"),
    ]:
        bad = call({**autoscaler_req("a", "stage-a", bad_job, overrides.pop("action", "autoscaler_read"),
                                     "nsa-demo", "ap-fixture"), **overrides})
        assert not bad["ok"] and bad["error_category"] == want_cat and "scaledown_window" not in bad, (bad_job, bad)

    docker("rm", "-fv", proxy)
    for req in (
        bound,
        {**bound, "action": "list_secrets"},
        {**bound, "action": "billing_sync", "period": "2025-01"},
        discover("a", egress_mode="proxy_required", proxy_url=bound["proxy_url"]),
        autoscaler_req("a", "stage-a", "read-down", "autoscaler_read", "nsa-demo", "ap-fixture"),
        autoscaler_req("a", "stage-a", "update-down", "autoscaler_update", "nsa-demo", "ap-fixture", scaledown_window=30),
    ):
        reply = call(req)
        assert not reply["ok"] and reply["error_category"] == "proxy"
        assert "secret_names" not in reply and "environments" not in reply and "scaledown_window" not in reply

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
    print("passed: account billing, delayed retry, concurrent account discovery and verification, names-only Secret lists, workspace mismatch, proxy-only network, scaledown isolation and readback, failed proxy, artifact integrity, mutation fence, receipt ownership, restart cleanup")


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
