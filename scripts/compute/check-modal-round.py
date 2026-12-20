"""Network-isolated Modal round regression. Uses real loopback HTTP, SQLite and the M9.2 probe."""
import asyncio
import base64
from contextlib import closing, ExitStack
import hashlib
from datetime import datetime
import json
from http.server import BaseHTTPRequestHandler, HTTPServer
import os
from pathlib import Path
import socket
import sqlite3
import struct
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch
import zlib

sys.path.insert(0, str(Path(__file__).resolve().parent))
import modal_round as flow
from modal_zero import pb

RUN = "m925r2-offline0001"
HISTORY = None


def png():
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data))
    header = struct.pack(">IIBBBBB", 512, 512, 8, 2, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", zlib.compress(bytes(512 * (1 + 512 * 3)))) + chunk(b"IEND", b""))


IMAGE = png()


class Fixture:
    now = 1797650181.344
    delay = 0
    replay = None
    fault = ""
    cost = .05

    def __init__(self):
        self.orders, self.paths, self.idle, self.groups = [], [], [], []
        self.started = self.now
        self.refresh()

    def time(self):
        return self.now

    monotonic = time

    def sleep(self, seconds):
        self.now += seconds
        if self.fault != "stalled":
            self.refresh()

    async def pause(self, seconds):
        self.sleep(seconds)

    def configure(self, group):
        self.groups.append(group)
        self.calls = []
        self.stage = "deployed"
        self.origin = self.now
        dep = "cdp_" + group * 24
        self.target = dict(Mode="serverless", Region="auto", GPU="L4",
                           prepared=dict(version=2, engine="comfyui", weight_bytes=6938081905, archive="c"*64))
        ident = hashlib.sha256(json.dumps(self.target, sort_keys=True).encode()).hexdigest()
        receipt = dict(verified=True, downloaded=0, weight_bytes=6938081905, archive="c"*64)
        flow.save("cpu1", dict(receipt, verified=False, downloaded=6938081905))
        flow.save("cpu2" if group == "A" else "cpu3", dict(receipt, downloaded=int(self.fault == "download")))
        self.d = d = dict(deployment=dep, revision=len(self.groups), artifact="build-" + group.lower() * 64,
                          version=1, app="app" + group, functions=dict(web="web", worker="worker"),
                          mode="off" if group == "A" else "gpu", blueprint="blue", target=ident,
                          name="rm-" + hashlib.sha256(dep.encode()).hexdigest()[:24])
        flow.save("dep" + group, d)
        flow.save("ready" + group, dict(ok=True))
        s = flow.read("state") if Path("state.json").exists() else dict(
            run=RUN, requests=0, t0=self.started - 10, gpu=0, cpu=30, kind="", job=0)
        flow.save("state", dict(s, aid=d["app"], name=d["name"]))
        self.refresh()

    def refresh(self):
        flow.save("heartbeat", dict(aid=getattr(self, "d", {}).get("app", ""), reason="", at=self.now,
                                    usd=.05, projection=1.0, gpu=0))

    def sql(self, statement, args=()):
        with closing(sqlite3.connect("test.db")) as db:
            db.execute(statement, args)
            db.commit()

    def order(self, key, trial):
        d = self.d
        who = "job" if trial else "task"
        owner = who + str(len(self.orders))
        self.orders.append(key)
        self.calls.append((owner, self.now))
        self.sql("INSERT INTO compute_executions VALUES (?,?,?,?,?,?,?)",
                 (owner, d["deployment"], d["revision"], d["artifact"], "completed", owner + "worker", owner))
        if not trial:
            self.sql("INSERT INTO async_tasks VALUES (?,?,'completed')", (owner, owner))
            self.sql("INSERT INTO usage_records VALUES (?,?,?,?)", (owner, flow.MODEL, int(self.fault == "charge"), 200))
        return owner

    def gateway(self, path, data, headers):
        d = self.d
        self.paths.append(path)
        if path.startswith(flow.ADMIN) and "Cookie" not in headers:
            return 401, {}
        dep = dict(id=d["deployment"], artifact_id=d["artifact"], driver="modal", revision=d["revision"],
                   remote_app_id=d["app"], published_model_id=flow.MODEL, lifecycle_state=self.stage,
                   health_status="control_ready" if self.stage == "deployed" else "healthy")
        if path.endswith("/workloads"):
            cfg = dict(snapshot_mode=d["mode"], idle_seconds=10, max_workers=1, min_workers=0, concurrency=1)
            build = dict(Artifact=dict(runtime_spec_json=json.dumps(cfg)), Blueprint=dict(Weights={}),
                         Target=self.target)
            return 200, dict(builds={d["artifact"]: build}, digests={d["artifact"]: dict(blueprint="blue")})
        if path.endswith("/trial"):
            if data.get("lookup"):
                if data["job_id"] != self.calls[0][0]:
                    return 409, {}
                ready = self.replay["done"] if self.replay else self.calls[0][1] + 6
                if self.fault == "trial_timeout" or self.now < ready:
                    return 202, dict(job_id=data["job_id"], pending=True)
                self.stage = "healthy"
                return 200, dict(job_id=data["job_id"], width=512, height=512,
                                 png=base64.b64encode(IMAGE if self.fault != "bad_png" else b"x").decode())
            return 202, dict(job_id=self.order(data["idempotency_key"], True), pending=True)
        if path.endswith("/publish"):
            if self.stage != "healthy" or data["access_mode"] != "whitelist_only":
                return 409, {}
            self.stage = "published"
            self.sleep(self.delay)
            if self.fault == "budget":
                self.cost = 2.35
            return 200, {}
        if path.endswith("/deployments"):
            if self.fault == "wrong_revision":
                dep["revision"] += 1
            return 200, dict(data=[dep])
        if path.startswith(flow.ADMIN + "deployments/"):
            if path.endswith("/health") and self.fault == "wakeup":
                self.calls.append(("rogue", self.now))
            return 200, dict(deployment=dep, pending_executions=["pending"] if self.fault == "pending" and self.calls else [])
        if path == "/v1/images/generations":
            owner = self.order(headers["Idempotency-Key"], False)
            if self.fault == "lost":
                return None, None
            return 202, dict(id=owner)
        if path.startswith("/v1/tasks/"):
            if not headers.get("Authorization"):
                self.idle.append("denied")
                return 401, {}
            return 200, dict(status="completed", result=dict(image=dict(url="/v1/media/image")))
        if path == "/v1/media/image" and not headers.get("Authorization"):
            return 200, IMAGE
        return 404, {}

    # Real Modal 1.7.1 protobufs, no Modal client, SDK transport or cloud access.
    async def AppGetInfo(self, req):
        reply = pb.AppGetInfoResponse()
        x = reply.info
        x.app_id, x.description = self.d["app"], self.d["name"]
        x.lifecycle.app_state, x.lifecycle.version = pb.APP_STATE_DEPLOYED, 1
        x.lifecycle.created_at = self.origin - 10
        x.functions.update({"web": "web", "Worker.*": "worker"})
        return reply

    async def FunctionGetCurrentStats(self, req):
        return pb.FunctionStats(backlog=int(self.fault == "busy"))

    async def FunctionCallFetch(self, req):
        reply = pb.FunctionCallFetchResponse()
        for owner, at in self.calls:
            cid = owner + req.function_id
            call = reply.function_call_inputs.add(function_call_id=cid, container_id=cid,
                                                  status=pb.FUNCTION_CALL_INPUT_STATUS_SUCCESS)
            call.enqueued_at.FromSeconds(int(at) + 1)
        return reply

    async def TaskGetInfo(self, req):
        reply = pb.TaskGetInfoResponse(app_id=self.d["app"])
        task = reply.info
        task.id = req.task_id
        owner, at = next((k, t) for k, t in self.calls if task.id in (k + "worker", k + "web"))
        task.enqueued_at, task.started_at, task.finished_at = at + .1, at + .5, at + 2
        if self.replay and owner.startswith("job"):
            if task.id.endswith("worker"):
                task.enqueued_at, task.started_at = self.replay["queued"], self.replay["started"]
                task.finished_at = self.replay["finished"]
            else:
                task.finished_at = self.replay["web_end"]
        if self.fault == "early" and owner.startswith("task"):
            task.enqueued_at = at - 1
        if task.id.endswith("worker"):
            task.gpu_type = "A10" if self.fault == "gpu" else "L4"
            if self.d["mode"] == "gpu" and self.fault != "no_snapshot":
                task.snapshot_behavior = (pb.TASK_SNAPSHOT_BEHAVIOR_SNAPSHOT if owner.startswith("job")
                                          else pb.TASK_SNAPSHOT_BEHAVIOR_RESTORE)
        else:
            # Modal 1.7.1 returns the literal CPU in both fields on a CPU-only web task.
            task.gpu_type = task.gpu_config.gpu_type = "CPU"
        return reply

    async def FunctionGetMetrics(self, req):
        if req.since.seconds != int((self.origin - 10) // 60) * 60:
            raise AssertionError("history must start at creation minute")
        reply = pb.FunctionGetMetricsResponse(bucket_secs=60)
        def ended(owner, at):
            if self.replay and owner.startswith("job"):
                return self.replay["finished" if req.function_id == "worker" else "web_end"]
            return at + 2
        for name in ("total_containers_max", "live_containers_max"):
            series = reply.series.add(name=name)
            for t in range(req.since.seconds, req.until.seconds // 60 * 60, 60):
                pt = series.points.add()
                pt.timestamp.FromSeconds(t)
                if self.fault != "missing":
                    pt.value = int(any(t <= ended(k, at) and at < t + 60 for k, at in self.calls))
        return reply

    async def TaskList(self, req):
        return pb.TaskListResponse()

    async def AppFetchLogs(self, req):
        reply = pb.AppFetchLogsResponse()
        batch = reply.batches.add(task_id=req.task_id)
        if self.d["mode"] == "off":
            stages = ["activation", "engine_start"]
        elif req.task_id.startswith("job"):
            stages = ["engine_start"] + ([] if self.fault == "no_marker" else ["capture_ready", "revalidated", "engine_retained"])
        else:
            stages = ["revalidated", "engine_probe", "engine_restart" if self.fault == "restart" else "engine_retained"]
        for stage in stages:
            batch.items.add(data=json.dumps(dict(stage=stage, mode=self.d["mode"], artifact=self.d["artifact"],
                                                 container=req.task_id, elapsed_ms=1)))
        batch.items.add(data=json.dumps(dict(stage="generation", mode=self.d["mode"], artifact=self.d["artifact"],
                                             container=req.task_id, elapsed_ms=1, checkpoint_cached=True, sampled=True,
                                             decoded=True, png_sha256=hashlib.sha256(IMAGE).hexdigest(),
                                             request_hash=hashlib.sha256(req.task_id.removesuffix("worker").encode()).hexdigest())))
        return reply


class Gateway(BaseHTTPRequestHandler):
    def dispatch(self):
        payload = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        status, data = self.server.fixture.gateway(self.path, json.loads(payload or b"{}"), self.headers)
        if status is None:
            self.close_connection = True
            return
        body = data if isinstance(data, bytes) else json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    do_GET = do_POST = dispatch

    def log_message(self, *args):
        pass


class Checks(unittest.TestCase):
    def setUp(self):
        stack = ExitStack()
        self.addCleanup(stack.close)
        folder = stack.enter_context(tempfile.TemporaryDirectory())
        stack.callback(os.chdir, os.getcwd())
        os.chdir(folder)
        stack.enter_context(patch.dict(os.environ, dict(RELAYMUX_A_KEY="local-customer",
            RELAYMUX_A_SESSION="local-session", RELAYMUX_A_CSRF="local-csrf",
            RELAYMUX_M92_LIVE="0", RELAYMUX_M925_R2_LIVE="0"), clear=True))
        f = self.f = Fixture()
        with closing(sqlite3.connect("test.db")) as db:
            db.executescript("""
                CREATE TABLE compute_executions(owner_id,deployment_id,revision,artifact_id,phase,handle,request_id);
                CREATE TABLE async_tasks(id,request_id,status);
                CREATE TABLE usage_records(request_id,model_id,charge_micro,status_code);
                CREATE TABLE users(held_micro);
                CREATE TABLE api_keys(held_micro);
            """)
        server = HTTPServer(("127.0.0.1", 0), Gateway)
        server.fixture = f
        self.port = server.server_port
        thread = threading.Thread(target=server.serve_forever, args=(.005,), daemon=True)
        thread.start()
        stack.callback(server.server_close)
        stack.callback(thread.join, 3)
        stack.callback(server.shutdown)
        self.runner = stack.enter_context(asyncio.Runner())
        original = socket.socket.connect

        def local_only(sock, address):
            if address != ("127.0.0.1", self.port):
                raise AssertionError("external connection")
            return original(sock, address)

        stack.enter_context(patch.object(socket.socket, "connect", local_only))
        stack.enter_context(patch.object(flow, "time", f))
        stack.enter_context(patch.object(flow.zero, "time", f))
        stack.enter_context(patch.dict(flow.probe["probe"].__globals__, time=f))
        stack.enter_context(patch.object(asyncio, "sleep", f.pause))
        stack.enter_context(patch.object(flow, "cli_idle", lambda app: self.assertEqual(app, f.d["app"])))
        stack.enter_context(patch.object(flow, "fresh_cost", lambda: f.cost))

    def group(self, group="A"):
        self.f.configure(group)
        flow.Round(flow.Lab(RUN, group, self.port), self.f, self.runner).execute()

    def stopped(self, fault, message, count):
        self.f.fault = fault
        with self.assertRaisesRegex(ValueError, message):
            self.group()
        self.assertTrue(Path("HALT").is_file())
        self.assertEqual(len(self.f.orders), count)
        self.assertFalse(Path("complete-A.json").exists())

    def prepare_b(self):
        self.group()
        flow.save("drainedA", dict(at=self.f.now))

    def test_full_matrix(self):
        self.prepare_b()
        self.group("B")
        self.assertEqual(len(self.f.orders), 12)
        self.assertEqual(len(set(self.f.orders)), 12)
        self.assertEqual(self.f.idle, ["denied", "denied"])
        self.assertEqual(flow.read("state")["kind"], "")
        for g in "AB":
            self.assertEqual(flow.read("complete-" + g)["samples"], 5)
            for n in range(1, 6):
                sample = flow.read("probe-" + g + str(n))
                self.assertTrue(0 <= sample["issued_at"] - sample["zero_at"] <= 60)
                self.assertTrue(sample["success"])
                self.assertEqual(sample["png_sha256"], hashlib.sha256(IMAGE).hexdigest())
        self.assertEqual(flow.read("platform-B0")["event"], "created")
        self.assertEqual(flow.read("platform-B1")["recovery"], "direct_restore")
        self.assertNotIn("local-customer", Path("round.jsonl").read_text(encoding="utf8"))

    def test_delay_refreshes_without_extra_trial(self):
        self.f.delay = 62
        self.group()
        self.assertEqual(len(self.f.orders), 6)
        prior = flow.read("views-A0")
        fresh = flow.read("views-A1-refresh")
        self.assertEqual(prior["settled_at"], fresh["settled_at"])
        self.assertEqual(flow.read("probe-A1")["zero_at"], fresh["second"]["begin"])
        self.assertGreater(fresh["second"]["begin"] - prior["second"]["begin"], 60)

    def test_old_deadline_cannot_restart(self):
        self.f.delay = 185
        self.stopped("", "zero_timeout", 1)

    def test_missing_data_persisted(self):
        self.stopped("missing", "zero_timeout", 1)
        rows = [json.loads(line) for line in Path("round.jsonl").read_text().splitlines()]
        data = [row["series"] for row in rows if row["event"] == "metrics"]
        self.assertTrue(any(s["total_containers_max"] for s in data))
        self.assertTrue(all(v is None for s in data for _, v in s["total_containers_max"]))
        self.assertFalse(Path("record-A1.json").exists())

    def test_backlog(self):
        self.stopped("busy", "zero_timeout", 1)

    def test_lost_post_is_not_retried(self):
        self.f.fault = "lost"
        with self.assertRaises(ConnectionError):
            self.group()
        self.assertTrue(Path("HALT").exists())
        self.assertTrue(Path("request-A1.claim").exists())
        self.assertIn("issued_at", flow.read("probe-A1"))
        with self.assertRaisesRegex(ValueError, "watchdog"):
            self.group()
        self.assertEqual(len(self.f.orders), 2)

    def test_duplicate_process(self):
        flow.claim("round-A", RUN)
        with self.assertRaises(FileExistsError):
            self.group()
        self.assertEqual(self.f.orders, [])

    def test_control_wakeup(self):
        self.stopped("wakeup", "unexpected_wakeup", 2)

    def test_wrong_handle_or_start(self):
        self.stopped("early", "premature_start", 2)

    def test_bad_png(self):
        self.stopped("bad_png", "invalid PNG", 1)

    def test_bad_trial_card(self):
        self.stopped("gpu", "wrong_gpu", 1)

    def test_pending(self):
        self.stopped("pending", "unsettled|route_drift", 1)

    def test_stale_watchdog(self):
        self.stopped("stalled", "watchdog", 1)

    def test_budget_before_customer(self):
        self.stopped("budget", "reserve", 1)

    def test_trial_timeout(self):
        self.stopped("trial_timeout", "trial_timeout", 1)

    def test_billing(self):
        self.stopped("charge", "ledger", 2)
        self.assertIn("task", flow.read("accepted-A1"))

    def test_deployment_revision(self):
        self.stopped("wrong_revision", "probe_drift", 1)

    def test_cpu_reverification_download(self):
        self.stopped("download", "preparation", 0)

    def test_cli_contradiction(self):
        def busy(app):
            if self.f.calls:
                raise ValueError("cli_busy")
        with patch.object(flow, "cli_idle", busy):
            self.stopped("", "cli_busy", 1)

    def test_expiry_immediately_before_send(self):
        # Pause after the guard's decision but before the probe's final check.
        save = flow.save
        def delayed(name, data):
            save(name, data)
            if name == "record-A1":
                self.f.sleep(61)
        with patch.object(flow, "save", delayed):
            self.stopped("", "invalid zero observation|expired before POST", 1)
        self.assertNotIn("issued_at", flow.read("probe-A1"))

    def test_rollup_missing_counterpart(self):
        metrics = pb.FunctionGetMetricsResponse(bucket_secs=60)
        for name in ("total_containers_max", "live_containers_max"):
            row = metrics.series.add(name=name)
            row.points.add(value=0).timestamp.FromSeconds(600)
            point = row.points.add()
            point.timestamp.FromSeconds(660)
            if name.startswith("total"):
                point.value = 1
        with self.assertRaisesRegex(ValueError, "metric_conflict"):
            flow.zero.peaks(metrics)

    def test_no_b_without_drain(self):
        self.group()
        with self.assertRaises(FileNotFoundError):
            self.group("B")
        self.assertEqual(len(self.f.orders), 6)

    def test_no_platform_capture(self):
        self.prepare_b()
        self.f.fault = "no_snapshot"
        with self.assertRaisesRegex(ValueError, "missing_capture"):
            self.group("B")
        self.assertEqual(len(self.f.orders), 7)
        self.assertFalse(Path("publish-B.claim").exists())

    def test_no_trace_capture(self):
        self.prepare_b()
        self.f.fault = "no_marker"
        with self.assertRaisesRegex(ValueError, "missing_capture"):
            self.group("B")
        self.assertEqual(len(self.f.orders), 7)

    def test_restart_not_direct(self):
        self.prepare_b()
        self.f.fault = "restart"
        self.group("B")
        self.assertEqual(flow.read("platform-B5")["recovery"], "restore_restart")

    def test_web_hardware_evidence(self):
        call = pb.FunctionCallInputInfo(container_id="entry", function_call_id="original",
                                        status=pb.FUNCTION_CALL_INPUT_STATUS_SUCCESS)
        call.enqueued_at.FromSeconds(11)
        for outer, inner, count, kind, valid in (
            ("CPU", "CPU", 0, pb.GPU_TYPE_UNSPECIFIED, True),
            ("CPU", "", 0, pb.GPU_TYPE_UNSPECIFIED, True),
            ("", "", 0, pb.GPU_TYPE_UNSPECIFIED, False),
            ("CPU", "CPU", 1, pb.GPU_TYPE_UNSPECIFIED, False),
            ("CPU", "L4", 0, pb.GPU_TYPE_UNSPECIFIED, False),
            ("CPU", "CPU", 0, pb.GPU_TYPE_L4, False),
        ):
            task = pb.TaskInfo(id="entry", gpu_type=outer, enqueued_at=11, started_at=12, finished_at=13)
            task.gpu_config.gpu_type, task.gpu_config.count, task.gpu_config.type = inner, count, kind
            with self.subTest(outer=outer, inner=inner, count=count, kind=kind):
                if valid:
                    flow.zero.verify_new_task(None, 10, "app", task, call, False)
                else:
                    with self.assertRaisesRegex(ValueError, "unexpected_gpu"):
                        flow.zero.verify_new_task(None, 10, "app", task, call, False)

    def test_cli_billing_is_bounded(self):
        with patch("subprocess.run", side_effect=subprocess.TimeoutExpired("modal", 12)) as invoke:
            with self.assertRaises(subprocess.TimeoutExpired):
                flow.cli_json("billing", "summary")
        self.assertEqual(invoke.call_args.kwargs["timeout"], 12)
        self.assertFalse(any(k.startswith("RELAYMUX_") for k in invoke.call_args.kwargs["env"]))

    def test_default_disabled(self):
        for flag in ("RELAYMUX_M92_LIVE", "RELAYMUX_M925_R2_LIVE"):
            with patch.dict(os.environ, {flag: "1"}), self.assertRaisesRegex(SystemExit, "Disabled"):
                flow.main()
        self.assertFalse(self.f.paths)

    def test_historical_trial_timing_reaches_first_customer(self):
        if not HISTORY:
            self.skipTest("supply --history for real trial timings")
        trial, obs = HISTORY["trial"], HISTORY["observations"]
        def epoch(raw):
            return datetime.fromisoformat(raw).timestamp()
        self.f.started = self.f.now = epoch(trial["issued"])
        self.f.replay = {k: epoch(trial[k]) for k in ("done", "queued", "started", "finished")}
        self.f.replay["web_end"] = epoch(next(iter(obs["second"]["web"]["exited"].values())))
        self.group()
        auto = flow.read("views-A0")
        sample = flow.read("probe-A1")
        self.assertEqual(auto["minute"], epoch(obs["minute"]))
        self.assertTrue(0 <= sample["issued_at"] - auto["second"]["begin"] <= 60)
        self.assertFalse(Path("views-A1-refresh.json").exists())
        self.assertEqual(len(self.f.orders), 6)

    def test_historical_pair(self):
        if not HISTORY:
            self.skipTest("supply --history to replay the first pair")
        obs = HISTORY["observations"]
        def epoch(value):
            return datetime.fromisoformat(value).timestamp()
        def decode(raw):
            v = dict(raw, task_count=raw["tasks"], begin=epoch(raw["begin"]), end=epoch(raw["end"]), functions={})
            for role in ("web", "worker"):
                r = raw[role]
                v["functions"][role] = r["function"]
                v[role] = dict(counts=tuple(r["counts"]), calls=r["calls"], all_success=r["success"],
                               terminated={k: epoch(t) for k, t in r["exited"].items()},
                               peaks={int(epoch(t)): tuple(x) for t, x in r["peaks_total_live"].items()})
            return v
        first, second = (decode(obs[k]) for k in ("first", "second"))
        start = epoch(HISTORY["trial"]["done"])
        self.assertEqual(flow.zero.verify_pair(first, second, start, second["end"]), epoch(obs["minute"]))
        self.assertFalse(obs["used_for_sample"])
        with self.assertRaisesRegex(ValueError, "observation_time"):
            flow.zero.verify_pair(first, second, start, second["begin"] + 60.01)

    def test_historical_windows(self):
        if not HISTORY:
            self.skipTest("supply --history with the sanitized first round evidence")
        windows = HISTORY["historical_metrics_after_stop"]
        self.assertEqual(len(windows), 3)
        for cutoff, choices in windows.items():
            self.assertEqual(len(choices), 4)
            for label, series in choices.items():
                response = pb.FunctionGetMetricsResponse(bucket_secs=60)
                for name, values in series.items():
                    row = response.series.add(name=name)
                    for stamp, value in values:
                        pt = row.points.add()
                        pt.timestamp.FromSeconds(stamp)
                        if value is not None:
                            pt.value = value
                if label.endswith("-three"):
                    with self.assertRaisesRegex(ValueError, "metric_missing"):
                        flow.zero.peaks(response)
                else:
                    _, points = flow.zero.peaks(response)
                    short = choices[label.split("-")[0] + "-three"]
                    latest = short["total_containers_max"][-1][0]
                    self.assertEqual(points[latest], (0, 0), cutoff)


if __name__ == "__main__":
    if len(sys.argv) >= 3 and sys.argv[1] == "--history":
        HISTORY = json.loads(Path(sys.argv[2]).read_bytes())
        del sys.argv[1:3]
    unittest.main()
