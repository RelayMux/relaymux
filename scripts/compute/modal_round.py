"""Single-group operator for a preconfigured, isolated M9.2.5 Modal acceptance lab.

No provisioning, budget increases, replays or fallback credentials. The independent
watchdog owns heartbeat.json and emergency stop. Run from the private lab directory.
"""
import argparse
import asyncio
import base64
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import runpy
import sqlite3
import subprocess
import sys
import time
from contextlib import closing

import modal
from modal.client import _Client

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import modal_zero as zero
from modal_zero import require

probe = runpy.run_path(str(HERE / "probe-m92.py"))
MODEL = "sdxl-acceptance"
ADMIN = "/api/v1/admin/compute/"
SAMPLES = 5


def read(name):
    return json.loads(Path(name + ".json").read_bytes())


def save(name, data):
    tmp = Path(name + ".part")
    with tmp.open("x", encoding="utf8") as out:
        json.dump(data, out, allow_nan=False)
        out.flush()
        os.fsync(out.fileno())
    tmp.replace(name + ".json")


def claim(name, key):
    with Path(name + ".claim").open("x", encoding="utf8") as out:
        out.write(key)
        out.flush()
        os.fsync(out.fileno())


def log(event, **fields):
    with Path("round.jsonl").open("a", encoding="utf8") as out:
        out.write(json.dumps(dict(at=time.time(), event=event, **fields), allow_nan=False) + "\n")


def cli_json(*args):
    binary = Path(sys.executable).with_name("modal.exe" if os.name == "nt" else "modal")
    env = {k: v for k, v in os.environ.items() if not k.startswith(("RELAYMUX_", "RUNPOD_", "R2_", "GHCR_"))}
    result = subprocess.run([str(binary), *args, "--json"],
                            env=env, capture_output=True, timeout=12, check=True)
    return json.loads(result.stdout)


def cli_idle(app):
    require(cli_json("container", "list", "--app-id", app) == [], "cli_busy")


def fresh_cost():
    # The SDK singleton belongs to the observation loop. Never block it on a synchronous RPC.
    value = float(cli_json("billing", "summary")["metered_cost"])
    require(0 <= value < float("inf"), "invalid_cost")
    return value


class Lab:
    def __init__(self, run, group, port):
        require(re.fullmatch(r"m925r2-[a-z0-9]{10,24}", run) and group in ("A", "B"), "identity")
        self.run, self.group, self.port = run, group, port
        self.d = read("dep" + group)
        d = self.d
        require(d["mode"] == {"A": "off", "B": "gpu"}[group] and read("ready" + group)["ok"] is True,
                "not_ready")
        require(re.fullmatch("cdp_[A-Za-z0-9_-]{24}", d["deployment"])
                and re.fullmatch("build-[0-9a-f]{64}", d["artifact"])
                and d["name"] == "rm-" + hashlib.sha256(d["deployment"].encode()).hexdigest()[:24],
                "binding")
        self.path = ADMIN + "deployments/" + d["deployment"]
        if group == "B":
            old = read("depA")
            require(read("complete-A") == dict(run=run, samples=SAMPLES, app=old["app"])
                    and read("drainedA")["at"] <= time.time() and old["app"] != d["app"]
                    and old["artifact"] != d["artifact"] and old["blueprint"] == d["blueprint"]
                    and old["target"] == d["target"], "group_order")

    def gate(self, reserve=0):
        s, h = read("state"), read("heartbeat")
        now = time.time()
        require(not Path("HALT").exists() and s["run"] == self.run and s["aid"] == self.d["app"] == h["aid"]
                and s["name"] == self.d["name"] and not h["reason"] and 0 <= now - h["at"] < 27, "watchdog")
        require(0 <= now - s["t0"] < 4500 - reserve and 0 <= s["cpu"] < 2700
                and 0 <= max(s["gpu"], h["gpu"]) < 1800 and 0 <= h["projection"] < 2.40, "stop_limit")
        if reserve:
            # A downward correction must not create headroom before the next watchdog poll.
            extra = max(0, fresh_cost() - h["usd"])
            require(h["projection"] + extra + .28 < 2.40 and 0 <= time.time() - h["at"] < 30
                    and time.time() - s["t0"] < 4500 - reserve and not Path("HALT").exists(), "reserve")
        return s

    def reserve(self, label, key):
        s = self.gate(490)
        require(not s["kind"] and s["requests"] == (0 if self.group == "A" else 6) + int(label[1])
                and s["gpu"] + 480 < 2400, "request_limit")
        claim("request-" + label, key)
        s.update(kind="gpu", job=time.time(), requests=s["requests"] + 1)
        save("state", s)
        self.gate()
        log("reserved", label=label, number=s["requests"])

    def release(self):
        s = read("state")
        if s["kind"] == "gpu":
            elapsed = time.time() - s["job"]
            require(elapsed >= 0, "clock")
            s.update(kind="", job=0, gpu=s["gpu"] + elapsed)
            save("state", s)
            log("released", seconds=elapsed)

    def http(self, path, body=None, statuses=(200,), access="admin", timeout=30, *, key=None):
        headers = {}
        if access == "admin":
            require(path.startswith(ADMIN), "admin_path")
            headers = {"Cookie": "relaymux_session=" + os.environ["RELAYMUX_A_SESSION"],
                       "X-CSRF-Token": os.environ["RELAYMUX_A_CSRF"]}
        elif access == "customer":
            if key is not None:
                require(path == "/v1/images/generations" and body is not None
                        and re.fullmatch("[a-z0-9-]{1,128}", key), "customer_submit")
                headers["Idempotency-Key"] = key
            else:
                require(path.startswith("/v1/tasks/") and body is None, "customer_path")
            headers["Authorization"] = "Bearer " + os.environ["RELAYMUX_A_KEY"]
        if body is not None:
            headers["Content-Type"] = "application/json"
        with closing(http.client.HTTPConnection("127.0.0.1", self.port, timeout=timeout)) as c:
            c.request("GET" if body is None else "POST", path, None if body is None else json.dumps(body), headers)
            response = c.getresponse()
            require(response.status in statuses, "gateway_status")
            data = response.read(16 << 20)
            return data if access == "public" else json.loads(data)

    def rows(self, sql, args=()):
        with closing(sqlite3.connect("file:test.db?mode=ro", uri=True, timeout=3)) as db:
            return db.execute(sql, args).fetchall()

    def settled(self, stage):
        d = self.d
        info = self.http(self.path)
        dep = info["deployment"]
        require(not info.get("pending_executions") and dep["lifecycle_state"] == stage
                and dep["health_status"] == ("control_ready" if stage == "deployed" else "healthy")
                and dep["driver"] == "modal" and (stage != "published" or dep["published_model_id"] == MODEL)
                and (dep["id"], dep["revision"], dep["artifact_id"], dep["remote_app_id"]) ==
                (d["deployment"], d["revision"], d["artifact"], d["app"]), "route_drift")
        require(self.rows("SELECT COUNT(*) FROM compute_executions WHERE phase != 'completed'") == [(0,)]
                and self.rows("SELECT COUNT(*) FROM async_tasks WHERE status != 'completed'") == [(0,)]
                and self.rows("SELECT COUNT(*) FROM users WHERE held_micro != 0") == [(0,)]
                and self.rows("SELECT COUNT(*) FROM api_keys WHERE held_micro != 0") == [(0,)], "unsettled")

    def execution(self, owner, customer):
        d = self.d
        rows = self.rows("SELECT handle, request_id FROM compute_executions WHERE owner_id=? AND deployment_id=? "
                         "AND revision=? AND artifact_id=? AND phase='completed'",
                         (owner, d["deployment"], d["revision"], d["artifact"]))
        require(len(rows) == 1 and rows[0][0], "execution")
        handle, request = rows[0]
        if customer:
            usage = self.rows("SELECT u.charge_micro,u.status_code FROM usage_records u JOIN async_tasks a "
                              "ON a.request_id=u.request_id WHERE a.id=? AND a.status='completed' "
                              "AND u.request_id=? AND u.model_id=?", (owner, request, MODEL))
            require(len(usage) == 1 and usage[0][0] == 0 and 200 <= usage[0][1] < 300, "ledger")
        return dict(handle=handle, request=request)

    def trial(self):
        self.settled("deployed")
        d = self.d
        inv = self.http(ADMIN + "workloads")
        build = inv["builds"][d["artifact"]]
        cfg = json.loads(build["Artifact"]["runtime_spec_json"])
        target = build["Target"]
        require((target["Mode"], target["Region"], target["GPU"]) == ("serverless", "auto", "L4")
                and inv["digests"][d["artifact"]]["blueprint"] == d["blueprint"]
                and (cfg["snapshot_mode"], cfg["idle_seconds"], cfg["min_workers"], cfg["max_workers"],
                     cfg["concurrency"]) == (d["mode"], 10, 0, 1, 1), "input_drift")
        prepared = target.get("prepared") or {}
        built, verified = read("cpu1"), read("cpu2" if self.group == "A" else "cpu3")
        pin = "image_runtime" if prepared.get("image_runtime") else "archive"
        other = "archive" if pin == "image_runtime" else "image_runtime"
        require(hashlib.sha256(json.dumps(target, sort_keys=True).encode()).hexdigest() == d["target"]
                and prepared.get("version") == 2 and prepared.get("engine") == "comfyui"
                and verified["verified"] is True and verified["downloaded"] == 0
                and prepared["weight_bytes"] == built["weight_bytes"] == verified["weight_bytes"] == 6938081905
                and not any(row.get(other) for row in (prepared, built, verified))
                and re.fullmatch("[0-9a-f]{64}", prepared[pin])
                and prepared[pin] == built[pin] == verified[pin], "preparation")
        cli_idle(d["app"])
        key = self.run + "-" + self.group.lower() + "-trial"
        label = self.group + "0"
        self.reserve(label, key)
        started = time.time()
        end = time.monotonic() + 360
        args = dict(prompt="A mountain lake at sunrise", width=512, height=512, seed=42)
        reply = self.http(self.path + "/trial", dict(inputs=args, idempotency_key=key), (202,))
        job = reply["job_id"]
        require(reply["pending"] and job, "trial_accept")
        save("accepted-" + label, dict(job=job, issued_at=started, accepted_at=time.time()))
        while time.monotonic() + 3 < end:
            time.sleep(3)
            self.gate()
            if time.monotonic() >= end:
                break
            reply = self.http(self.path + "/trial", dict(lookup=True, job_id=job), (200, 202),
                              timeout=min(27, end - time.monotonic()))
            require(reply["job_id"] == job, "wrong_trial")
            if reply.get("pending"):
                continue
            png = base64.b64decode(reply["png"], validate=True)
            probe["check_png"](png, 512)
            require(reply["width"] == reply["height"] == 512 and time.monotonic() <= end, "trial_result")
            Path(label + ".png").write_bytes(png)
            return dict(issued_at=started, job=job, png_sha256=hashlib.sha256(png).hexdigest(),
                        **self.execution(job, False))
        raise ValueError("trial_timeout")

    def publish(self):
        def price(cost):
            spec = {"v": 1, "items": [{"meter": "calls", "basis": 1, "tiers": [{"price_micro": cost}]}]}
            if cost:
                spec["currency"] = "USD"
            return json.dumps(spec, separators=(",", ":"))
        self.gate(490)
        claim("publish-" + self.group, self.d["deployment"])
        self.http(self.path + "/publish", dict(model_id=MODEL, billing_mode="items", access_mode="whitelist_only",
                  allow_lossy_failover=True, retail_spec_json=price(0), cost_spec_json=price(100)))
        self.settled("published")

    def history(self, result, control=False):
        path = "/v1/tasks/" + result["task"]
        if control:
            reply = self.http(self.path + "/health", {"idempotency_key": self.run + "-" + self.group.lower() + "-health"})
            require(reply["deployment"]["health_status"] == "healthy", "health")
            self.http(path, statuses=(401, 403), access="public")
        task = self.http(path, access="customer")
        url = task["result"]["image"]["url"]
        require(task["status"] == "completed" and url.startswith("/v1/media/"), "history")
        png = self.http(url, access="public")
        require(hashlib.sha256(png).hexdigest() == result["png_sha256"], "media_changed")
        return png


class Round:
    def __init__(self, lab, stub, runner, *, window=180):
        require(window in (180, 300), "observation_time")
        self.window = window
        self.lab = lab
        self.stub = stub
        self.runner = runner

    async def wait_zero(self, label, since, expected=None):
        """Every refresh uses the original settlement deadline, including control checks."""
        binding = dict(self.lab.d, settled=True)
        first = None
        limit = since + self.window
        mono_end = time.monotonic() + min(self.window, limit - time.time())

        def metric(role, req, reply):
            series = {s.name: [[p.timestamp.seconds, p.value if p.HasField("value") else None]
                               for p in s.points[-4:]] for s in reply.series
                      if s.name in ("total_containers_max", "live_containers_max")}
            log("metrics", label=label, role=role, start=req.since.seconds, end=req.until.seconds, series=series)

        while time.time() < limit and time.monotonic() < mono_end:
            self.lab.gate()
            try:
                remaining = min(limit - time.time(), mono_end - time.monotonic())
                read_view = zero.current_view(self.stub, binding, since, metric, window=self.window)
                view = await asyncio.wait_for(read_view, timeout=min(20, remaining))
            except asyncio.TimeoutError:
                # A partial read never counts. Keep the original deadline and recheck both roles.
                if self.window != 300:
                    raise
                first = None
                log("incomplete", label=label, reason="read_timeout")
            except ValueError as error:
                if str(error) not in ("metric_times", "metric_missing", "calls_incomplete"):
                    raise
                first = None
                log("incomplete", label=label, reason=str(error))
            else:
                if expected:
                    for role in ("web", "worker"):
                        require(view[role]["calls"] == expected[role]["calls"]
                                and view[role]["terminated"] == expected[role]["terminated"], "unexpected_wakeup")
                idle = view["task_count"] == 0
                for role in ("web", "worker"):
                    data = view[role]
                    require(data["all_success"], "call_failure")
                    idle = idle and data["counts"] == (0, 0, 0) and all(
                        0 < t <= view["begin"] for t in data["terminated"].values())
                if idle:
                    self.lab.release()
                if idle and first and view["begin"] - first["end"] >= 5:
                    try:
                        minute = zero.verify_pair(first, view, since, time.time(), window=self.window)
                    except ValueError as error:
                        if str(error) != "no_common_minute":
                            raise
                    else:
                        cli_idle(binding["app"])
                        self.lab.gate()
                        zero.verify_pair(first, view, since, time.time(), window=self.window)
                        name = "views-" + label
                        save(name, dict(first=first, second=view, minute=minute, settled_at=since))
                        log("zero", label=label, minute=minute, gap=view["begin"] - first["end"])
                        return view
                first = view if idle else None
            await asyncio.sleep(max(0, min(5.1 if first else 3.5, limit - time.time(), mono_end - time.monotonic())))
        raise ValueError("zero_timeout")

    def customer(self, label, since, previous):
        lab = self.lab
        name = lab.run + "-" + label.lower()
        args = argparse.Namespace(target="modal", model=MODEL, run=name, port=lab.port,
                                  zero_record=None, blueprint=lab.d["blueprint"])
        result = {}

        def authorize(info):
            nonlocal previous
            require(all(info[k] == lab.d[k] for k in ("deployment", "revision", "artifact"))
                    and info["gpu_requested"] == "L4" and info["region"] == "auto", "probe_drift")
            lab.settled("published")
            if time.time() - previous["begin"] > 42:
                log("refresh", label=label)
                previous = self.runner.run(self.wait_zero(label + "-refresh", since, previous))
                lab.settled("published")
            require(0 <= time.time() - previous["begin"] < 55, "stale_zero")
            lab.reserve(label, name + "-modal-sdxl")
            record = dict(deployment=lab.d["deployment"], revision=lab.d["revision"],
                          artifact=lab.d["artifact"], observed_at=previous["begin"], running=0, starting=0)
            save("record-" + label, record)
            return record

        try:
            probe["probe"](args, result, authorize_image=authorize,
                           on_accept=lambda data: save("accepted-" + label, data))
            require(result["success"] and result["zero"] == "operator_verified"
                    and result["delivered_ms"] <= 360000, "delivery")
            result.update(lab.execution(result["task"], True))
            Path(label + ".png").write_bytes(lab.history(result))
            return result, previous
        finally:
            save("probe-" + label, result)

    def execute(self):
        lab = self.lab
        g = lab.group
        lab.gate(490)
        # Never re-enter a group after a crash or an ambiguous POST.
        claim("round-" + g, lab.run)
        try:
            previous, since = None, None
            for n in range(SAMPLES + 1):
                label = g + str(n)
                if n == 0:
                    result = lab.trial()
                else:
                    result, previous = self.customer(label, since, previous)
                since = time.time()
                save("result-" + label, result)
                lab.settled("published" if n else "healthy")
                view = self.runner.run(self.wait_zero(label, since))
                evidence = self.runner.run(asyncio.wait_for(
                    zero.attribution(self.stub, lab.d, view, previous, result["handle"], result["issued_at"]), 15))
                if n:
                    evidence.update({k: result[k] for k in ("run", "deployment", "artifact", "revision")})
                    evidence["recovery"] = probe["classify"](result, evidence)
                save("platform-" + label, evidence)
                log("attributed", label=label, event_type=evidence["event"], stages=evidence["stages"])
                lab.gate()
                if not n:
                    require(g != "B" or evidence["event"] == "created", "missing_capture")
                    lab.publish()
                elif n == 1:
                    lab.history(result, control=True)
                    lab.settled("published")
                    view = self.runner.run(self.wait_zero(label + "-control", since, view))
                    log("control", group=g, wakes=0)
                previous = view
            save("complete-" + g, dict(run=lab.run, samples=SAMPLES, app=lab.d["app"]))
        except BaseException as error:
            if not Path("HALT").exists():
                Path("HALT").touch(exist_ok=True)
            reason = str(error) if type(error) is ValueError and re.fullmatch("[a-z_]{1,48}", str(error)) else type(error).__name__
            log("halt", group=g, reason=reason)
            raise


def main():
    if os.environ.get("RELAYMUX_M92_LIVE") != "1" or os.environ.get("RELAYMUX_M925_R2_LIVE") != "1":
        sys.exit("Disabled. Separate approval required for this paid experiment.")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--approved-isolated-test", action="store_true", required=True)
    parser.add_argument("--run", required=True)
    parser.add_argument("--group", choices=("A", "B"), required=True)
    parser.add_argument("--port", type=int, default=18979)
    args = parser.parse_args()
    require(sys.version_info[:2] == (3, 11) and modal.__version__ == "1.7.1", "sdk_version")
    require(all(os.environ.get(k) for k in ("RELAYMUX_A_KEY", "RELAYMUX_A_SESSION", "RELAYMUX_A_CSRF",
                                             "MODAL_TOKEN_ID", "MODAL_TOKEN_SECRET")), "credentials")
    lab = Lab(args.run, args.group, args.port)
    with asyncio.Runner() as runner:
        client = runner.run(_Client.from_env())
        Round(lab, client._stub, runner).execute()
    print("Group complete. Drain, stop and verify before continuing.")


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        sys.exit("Stopped (" + type(error).__name__ + "). Reconcile original keys and drain the isolated deployment.")
