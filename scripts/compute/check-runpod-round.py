"""Network-isolated RunPod lab, protocol, and budget regressions."""
import argparse
import base64
from contextlib import asynccontextmanager, redirect_stdout
import copy
import io
import json
import os
from pathlib import Path
import runpy
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import MagicMock, patch

import httpx
from fastapi.testclient import TestClient

HERE = Path(__file__).resolve().parent
WORK = HERE.parents[1] / "internal/compute/workloads"
sys.path[:0] = [str(HERE), str(WORK)]
import runpod_round as lab
import prepared
import readiness
import relaymux_worker as worker
import runtime_boot as boot
import delivery

RUN = "m925-offline1234"
M92 = runpy.run_path(str(HERE / "check-m92.py"))
MODAL = runpy.run_path(str(HERE / "check-modal-round.py"))
IMAGE = MODAL["IMAGE"]

def config():
    base = dict(at=time.time()-60, runpod_balance=4_000_000, modal_meter=500, modal_bill=10, other_meter=0)
    resources = {k: [lab.sha(k)] for k in lab.RESOURCES}
    return dict(run=RUN, cases=dict(modal={}), baseline=base, resources=resources,
                rate_micro_per_sec=dict(runpod=373, modal=250),
                reserve_micro=dict(runpod=238720, modal=235000))


def heartbeat(p):
    return dict(p["baseline"], at=time.time(), armed=True, isolated=True, run=RUN, reason="", unbilled=0,
                projected=dict.fromkeys(lab.LIMITS, 0), worst_next=p["reserve_micro"].copy(), cleanup=lab.TAIL)


def cleaned(p):
    return dict(run=RUN, at=time.time(), independent=True, gateway_stopped=True, shared_volume_unchanged=True,
                checked=copy.deepcopy(p["resources"]), remaining=dict.fromkeys(lab.RESOURCES, 0),
                rate_micro_hour=0, total_micro=10000, ghcr={lab.sha("packages"): 404})


class Checks(unittest.TestCase):
    def setUp(self):
        self.enterContext(patch.dict(os.environ, {"RELAYMUX_M92_LIVE": "0", "RELAYMUX_MODAL_LIVE": "0"}))
        connect = socket.socket.connect

        def loopback(sock, address):
            if address[0] not in ("127.0.0.1", "::1"):
                raise AssertionError("external network")
            return connect(sock, address)

        self.enterContext(patch.object(socket.socket, "connect", loopback))
        self.plan = config()
        self.h, self.budget = heartbeat(self.plan), lab.Budget(self.plan)
        folder = self.enterContext(tempfile.TemporaryDirectory())
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(folder)

    def test_disabled_cli(self):
        cmd = [sys.executable, "-I", "-B", "-X", "utf8", str(HERE/"runpod_round.py"), "--run", RUN]
        for live, flags in (("0", ["--approved-isolated-test"]), ("1", []), ("1", ["--approved-isolated-test"])):
            env = {k: v for k, v in os.environ.items() if not k.startswith(("RUNPOD_", "MODAL_", "RELAYMUX_"))}
            result = subprocess.run(cmd+flags, env=dict(env, RELAYMUX_M92_LIVE=live), capture_output=True, timeout=20)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn(b"FileNotFoundError", result.stderr)
            self.assertEqual(list(Path.cwd().iterdir()), [])
        with patch.dict(os.environ, RELAYMUX_M92_LIVE="1"), self.assertRaises(ValueError):
            lab.authorize(argparse.Namespace(approved_isolated_test=False))

    def test_distinct_runpod_keys_before_any_lookup(self):
        env = dict(RELAYMUX_M92_LIVE="1", RELAYMUX_PREPARE_EGRESS="direct", MODAL_TOKEN_ID="local",
                   MODAL_TOKEN_SECRET="offline", RELAYMUX_A_KEY="local", RELAYMUX_A_SESSION="local",
                   RELAYMUX_A_CSRF="local", RUNPOD_API_KEY="offline-management",
                   RUNPOD_INFERENCE_KEY="offline-inference")
        instance = lab.Lab(self.plan, 18979, approved=True)
        with patch.dict(os.environ, env, clear=True), patch.object(instance, "preflight") as preflight:
            lab.authorize(instance.args)
            for field in ("RUNPOD_API_KEY", "RUNPOD_INFERENCE_KEY"):
                for value in (None, "", " ", "short", "offline key with spaces"):
                    with self.subTest(field=field, value=value), patch.dict(os.environ, {}):
                        if value is None:
                            del os.environ[field]
                        else:
                            os.environ[field] = value
                        with self.assertRaisesRegex(ValueError, "separate_runpod_credentials"):
                            instance.execute()
            os.environ["RUNPOD_INFERENCE_KEY"] = env["RUNPOD_API_KEY"]
            with self.assertRaisesRegex(ValueError, "separate_runpod_credentials"):
                instance.execute()
            preflight.assert_not_called()
            self.assertEqual(list(Path.cwd().iterdir()), [])

    def test_budget_fixed_point_and_bounds(self):
        self.assertEqual(lab.micro("0.0000001"), 1)
        self.assertEqual(lab.LIMITS, dict(matrix=2850000, modal=950000, cross=950000, shared=2450000))
        self.assertEqual((lab.STOP, lab.HARD, lab.TAIL), (5000000, 6000000, 1000000))
        fresh = lab.modal.probe["fresh_meters"]
        self.assertEqual([fresh(dict(at=200, modal_at=t), 0, 200) for t in (79, 80, 170, 201)], [False, True, True, False])
        b = lab.Budget(self.plan | dict(settled_micro=dict(matrix=200000, modal=523522, cross=0, shared=470396)))
        self.assertEqual(b.check(self.h, "modal", "b0", "modal", 10), 1428918)
        with self.assertRaisesRegex(ValueError, "stage_limit"):
            b.check(self.h, "modal", "b1", "modal", 10)
        self.assertEqual(self.budget.check(self.h | dict(runpod_balance=3_700_000, modal_bill=1210,
                         modal_meter=750, other_meter=60, unbilled=100)), 301360)
        self.assertEqual(self.budget.check(self.h, "matrix", "first", "runpod", 10), 540080)
        self.assertEqual(self.budget.check(self.h), 540080)
        self.assertEqual(self.budget.check(self.h | dict(other_meter=210000)), 749920)
        for field, value in (("at", time.time()-30), ("armed", False), ("isolated", False), ("reason", "halt"), ("runpod_at", time.time()-26),
                             ("run", "wrong"), ("unbilled", -1), ("other_meter", .2), ("modal_meter", True)):
            with self.subTest(field=field), self.assertRaises(ValueError):
                lab.Budget(self.plan).check(self.h | {field: value})
        for cost, message in ((4999999, None), (5000000, "stop_line"), (5000001, "hard_limit")):
            b = lab.Budget(self.plan)
            if message:
                with self.assertRaisesRegex(ValueError, message):
                    b.check(self.h | dict(unbilled=cost))
            else:
                self.assertEqual(b.check(self.h | dict(unbilled=cost)), cost)
        with self.assertRaisesRegex(ValueError, "hard_limit"):
            lab.Budget(self.plan).check(self.h | dict(cleanup=2000001, unbilled=4000000))
        with self.assertRaisesRegex(ValueError, "stop_line"):
            lab.Budget(self.plan).check(self.h | dict(unbilled=4761280), "matrix", "m", "runpod", 10)
        with self.assertRaisesRegex(ValueError, "quote"):
            self.budget.check(self.h | dict(worst_next=dict(runpod=238721)), "matrix", "m", "runpod", 10)
        with self.assertRaises(KeyError):
            lab.Budget(dict(self.plan, baseline={}))

    def test_stage_caps_and_no_refund(self):
        for key, cap in lab.LIMITS.items():
            with self.assertRaisesRegex(ValueError, "stage_limit"):
                lab.Budget(self.plan).check(self.h | dict(projected=self.h["projected"] | {key: cap+1}))
        with patch.object(time, "monotonic_ns", return_value=0) as clock:
            for i in range(lab.LIMITS["matrix"] // self.budget.reserves["runpod"]):
                self.budget.check(self.h, "matrix", str(i), "runpod", 10)
                clock.return_value += 610*10**9
                self.budget.settle(str(i), terminal=True, zero=True)
            with self.assertRaisesRegex(ValueError, "stage_limit"):
                self.budget.check(self.h, "matrix", "last", "runpod", 10)
            self.assertFalse(self.budget.active)
            self.assertEqual(self.budget.check(self.h), 2625920)

    def test_settlement_and_overlap(self):
        b = self.budget
        with patch.object(time, "monotonic_ns", return_value=0) as clock:
            for group, platform, count in (("matrix", "runpod", 5), ("modal", "modal", 2)):
                for i in range(count):
                    label = group+str(i)
                    b.check(self.h, group, label, platform, 10)
                    clock.return_value += 45*10**9
                    with self.assertRaisesRegex(ValueError, "unsettled"):
                        b.settle(label, terminal=True)
                    self.assertEqual(b.settle(label, terminal=True, zero=True), 75*b.rates[platform])
            for calls in (("modal", "runpod"), ("runpod",), ("runpod", "modal")):
                labels = []
                for platform in calls:
                    label = "c"+str(len(b.closed)+len(labels))
                    labels.append(label)
                    b.check(self.h, "cross", label, platform, 10)
                self.assertEqual(len(b.active), len(calls))
                if len(calls) == 2:
                    self.assertEqual(b.check(self.h), sum(b.settled.values())+238720+235000)
                clock.return_value += 30*10**9
                for label in labels:
                    b.settle(label, terminal=True)
            self.assertEqual(len(b.closed), 12)
            self.assertEqual(b.settled["cross"], (3*373+2*250)*70)
            self.assertEqual(b.check(self.h), sum(b.settled.values()))
            self.assertFalse(b.active)

    def test_active_reservation_safety(self):
        b = self.budget
        with patch.object(time, "monotonic_ns", return_value=1) as clock:
            b.check(self.h, "matrix", "a", "runpod", 10)
            with self.assertRaisesRegex(ValueError, "duplicate_call"):
                b.check(self.h, "matrix", "a", "runpod", 10)
            with self.assertRaisesRegex(ValueError, "unsettled"):
                b.settle("a", terminal=False, zero=True)
            clock.return_value += 1
            self.assertEqual(b.settle("a", terminal=True, zero=True), 11191)
            with self.assertRaisesRegex(ValueError, "duplicate_call"):
                b.check(self.h, "matrix", "a", "runpod", 10)
            with self.assertRaisesRegex(ValueError, "quote"):
                b.check(self.h, "matrix", "b", "runpod", 11)
            b.check(self.h, "matrix", "b", "runpod", 10)
            clock.return_value += 8000*10**9
            with self.assertRaisesRegex(ValueError, "stage_limit"):
                b.check(self.h)
            self.assertIn("b", b.active)

    def test_window_reconciliation(self):
        a = dict(deployment="dep", app="ep", layout="archive")
        instance = lab.Lab(self.plan, 18979)
        instance.jobs["archive"], key = "x", RUN+"-archive"
        lab.modal.claim("archive", key)
        request = lab.sha(json.dumps(["dep", key], separators=(",", ":")))
        with (patch.object(instance, "cold", side_effect=ValueError("trial_timeout")),
              patch.object(instance, "gate"), patch.object(lab.time, "sleep"),
              patch.object(instance, "http", side_effect=[dict(pending=True, job_id="x"), dict(job_id="x")]) as http,
              patch.object(instance, "execution_for", return_value=dict(request=request)),
              patch.object(instance, "zero") as zero, patch.object(instance, "settle") as settle):
            self.assertIsNone(instance.candidate(a, "archive"))
            self.assertTrue(all(c.args[1] == dict(lookup=True, idempotency_key=key) for c in http.call_args_list))
            zero.assert_called_once_with(a, since=unittest.mock.ANY)
            settle.assert_called_once_with("archive")
        with (patch.object(instance, "cold", side_effect=ValueError("worker_window")),
              patch.object(instance, "gate"), patch.object(instance, "http", return_value=dict(job_id="x")),
              patch.object(instance, "execution_for", return_value=dict(request="other")),
              patch.object(instance, "settle") as settle, self.assertRaisesRegex(ValueError, "trial_identity")):
            instance.candidate(a, "archive")
        settle.assert_not_called()

    def test_zero_pair(self):
        worker = dict(id="idle-worker", status="IDLE", startedAt="2026-12-20T02:42:57Z")
        a = dict(id="ep-test", begin=10, end=11, version=2, rate_micro_hour=0, workers=[worker],
                 summary=dict(dict.fromkeys(lab.COUNTS, 0), total=1, idle=1))
        b = dict(a, begin=16, end=17)
        lab.verify_zero(a, b, 18)
        for change in (dict(begin=15), dict(version=3), dict(id="other"), dict(workers=[{}]), dict(rate_micro_hour=1),
                       dict(workers=[worker | dict(startedAt="2026-12-20T02:43:00Z")]),
                       dict(summary={}), dict(summary=dict(a["summary"], idle=None)),
                       dict(summary=dict(a["summary"], throttled=1, total=1), workers=[{}])):
            with self.assertRaises((KeyError, ValueError)):
                lab.verify_zero(a, b | change, 18)
        with self.assertRaises(ValueError):
            lab.verify_zero(a, b, 80)

    def test_matrix_drift(self):
        a = dict(layout="archive", flashboot="OFF", gpu="test", region="one", idle=30, volume="v",
                 image="a", pin="p", manifest="m", blueprint="b", connection="c")
        b = dict(a, layout="image", image="b", pin="different")
        flash = dict(b, flashboot="FLASHBOOT")
        lab.compare(a, b)
        lab.compare(b, flash, True)
        with self.assertRaisesRegex(ValueError, "endpoint_overlap"):
            lab.modal.probe["single_endpoint"](dict(endpoints=[dict(id="other")], pagination=dict(hasNextPage=False)), None)
        for key in flash:
            with self.assertRaises(ValueError):
                lab.compare(b, flash | {key: "x"}, True)
        cases = {"archive": a, "image": b, "flash-image": flash, "off-image": b, "modal": {}}
        instance = lab.Lab(dict(self.plan, cases=cases), 18979)
        activate = self.enterContext(patch.object(instance, "activate", side_effect=cases.__getitem__))
        retire = self.enterContext(patch.object(instance, "retire"))
        with patch.object(instance, "cold", side_effect=[99, 70, 85, 60, 50]) as cold:
            self.assertIs(instance.matrix(), b)
            self.assertEqual(cold.call_count, 5)
            self.assertEqual([v.args[0] for v in activate.call_args_list], ["archive", "image", "flash-image", "off-image"])
            self.assertEqual([v.args[0] for v in retire.call_args_list], [a, b, flash])
        for reason in ("lb_window", "trial_timeout", "worker_window"):
            with (patch.object(instance, "cold", side_effect=[ValueError(reason), 70, 85, 60, 50]),
                  patch.object(instance, "reconcile_window") as reconcile):
                self.assertIs(instance.matrix(), b)
                reconcile.assert_called_once_with(a, "archive", reason)
        for reason in ("stage_limit", "version_drift", "trace_incomplete"):
            with (patch.object(instance, "cold", side_effect=ValueError(reason)) as cold,
                  self.assertRaisesRegex(ValueError, reason)):
                instance.matrix()
            cold.assert_called_once()
        with (patch.object(instance, "cold", side_effect=ValueError("lb_window")),
              patch.object(instance, "reconcile_window"), self.assertRaisesRegex(ValueError, "no_candidate")):
            instance.matrix()

    def test_cleanup_required_even_on_failure(self):
        instance = lab.Lab(self.plan, 18979)
        self.enterContext(patch.object(lab, "authorize"))
        with (patch.object(instance, "preflight", side_effect=ValueError("fail")),
              patch.object(instance, "cleanup") as cleanup, self.assertRaisesRegex(ValueError, "fail")):
            instance.execute()
        cleanup.assert_called_once()
        self.assertTrue(Path("HALT").exists())
        with self.assertRaises(FileExistsError):
            instance.execute()
        since, report = time.time(), cleaned(self.plan)
        retry = report | dict(compute_only=True, retained=report["checked"])
        lab.check_cleanup(self.plan, retry, since, retry=True)
        with self.assertRaises(ValueError):
            lab.check_cleanup(self.plan, retry, since)
        for kind in lab.RESOURCES:
            bad = copy.deepcopy(report)
            bad["checked"][kind] = []
            with self.assertRaises(ValueError):
                lab.check_cleanup(self.plan, bad, since)
            bad = copy.deepcopy(report)
            bad["remaining"][kind] = 1
            with self.assertRaises(ValueError):
                lab.check_cleanup(self.plan, bad, since)
        for change in (dict(at=since-1), dict(rate_micro_hour=1), dict(independent=False),
                       dict(shared_volume_unchanged=False), dict(gateway_stopped=False),
                       dict(ghcr={lab.sha("packages"): 401}), dict(total_micro=6000001)):
            with self.assertRaises(ValueError):
                lab.check_cleanup(self.plan, report | change, since)

    def test_same_inputs_and_replay(self):
        first = dict(request="a", task="1", media="one", png_sha256="same", output_hash="a")
        second = dict(request="b", task="2", media="two", png_sha256="same", output_hash="b")
        lab.isolation(first, second, second.copy())
        for k in ("request", "task", "media", "output_hash"):
            with self.assertRaisesRegex(ValueError, "output_collision"):
                lab.isolation(first, second | {k: first[k]}, second)
        with self.assertRaisesRegex(ValueError, "replay_drift"):
            lab.isolation(first, second, first)

    def test_cleanup_confirms_listener_and_remote_absence(self):
        with socket.socket() as bound:
            bound.bind(("127.0.0.1", 0))
            instance = lab.Lab(self.plan, bound.getsockname()[1])
            instance.verified_account, instance.endpoints = True, ["ep_old", "ep_test", "ep_final"]
            save = lab.modal.save
            def acknowledge(name, request):
                self.assertEqual(name, "cleanup-request")
                self.assertEqual(request["run"], RUN)
                save("cleanup", cleaned(self.plan))

            with patch.object(lab.modal, "save", acknowledge), patch.object(instance, "rp") as rp:
                instance.cleanup()
                self.assertEqual(rp.call_count, len(instance.endpoints))
                self.assertTrue(all(call.kwargs["absent"] for call in rp.call_args_list))
                bound.listen()
                with self.assertRaisesRegex(ValueError, "gateway_not_confirmed_stopped"):
                    instance.cleanup()

    def test_switch_needs_inflight_evidence(self):
        instance = lab.Lab(self.plan, 18979)
        c = dict(deployment="d", artifact="a", revision=1)
        with sqlite3.connect("test.db") as db:
            self.addCleanup(db.close)
            db.execute("CREATE TABLE compute_executions(owner_id, request_id, phase, deployment_id, artifact_id, revision)")
            with patch.object(instance, "gate", return_value=dict(active_claims=[])) as gate:
                self.assertFalse(instance.in_flight(c, "t"))
                db.execute("INSERT INTO compute_executions VALUES ('t','req','dispatch','d','a',1)")
                db.commit()
                self.assertFalse(instance.in_flight(c, "t"))
                gate.return_value = dict(active_claims=[lab.sha("req")])
                self.assertTrue(instance.in_flight(c, "t"))
                self.assertFalse(instance.in_flight(dict(c, revision=2), "t"))
                db.execute("UPDATE compute_executions SET phase='completed'")
                db.commit()
                with self.assertRaisesRegex(ValueError, "missed_switch"):
                    instance.in_flight(c, "t")
        with (patch.object(instance, "submit", return_value=dict(task="t")) as submit,
              patch.object(instance, "replace") as replace,
              patch.object(instance, "in_flight", side_effect=[True, False]),
              self.assertRaisesRegex(ValueError, "missed_switch")):
            instance.switch(c, {}, "forward")
        replace.assert_called_once()
        submit.assert_called_once()

    def test_standalone_trace_and_drained_warmup(self):
        graph = json.loads((WORK/"sdxl.json").read_bytes())
        plan = M92["encoded"](graph)
        body = dict(model="lake", prompt="sensitive text", request_id="private_request")
        graphs, deleted = [], set()
        runtime = Path.cwd()/"runtime"
        (runtime/"libraries").mkdir(parents=True)
        (runtime/"ComfyUI").mkdir()
        (runtime/"ComfyUI/main.py").write_bytes(b"test")
        manifest = prepared.manifest("comfyui")
        env = dict(RM_PLAN=plan, RM_CONTROL="", RM_MANIFEST=manifest, RM_ENGINE="comfyui", RM_ARCHIVE="",
                   RM_IMAGE_RUNTIME=prepared.image_digest("comfyui", runtime), RM_SECRET="sensitive value")
        self.enterContext(patch.dict(os.environ, env))
        self.enterContext(patch.object(sys, "path", sys.path.copy()))
        self.enterContext(patch.object(prepared, "volume_root", return_value=Path.cwd()))
        self.enterContext(patch.object(prepared, "BAKED", runtime))
        verify = self.enterContext(patch.object(prepared, "populate", return_value=0))
        self.enterContext(patch.object(Path, "symlink_to"))
        self.enterContext(patch.object(Path, "unlink"))
        pillow = MagicMock()
        pillow.Image.open.return_value.__enter__.return_value.size = (256, 256)
        self.enterContext(patch.dict(sys.modules, PIL=pillow))

        async def backend(req):
            path = req.url.path
            if path == "/prompt":
                graphs.append(json.loads(req.content)["prompt"])
                return httpx.Response(200, json=dict(prompt_id=str(len(graphs))))
            if path == "/queue":
                self.assertFalse(readiness.ready.is_set())
                return httpx.Response(200, json=dict(queue_running=[], queue_pending=[]))
            if path == "/history":
                deleted.update(json.loads(req.content)["delete"])
                return httpx.Response(200, json={})
            if path.startswith("/history/"):
                pid = path.split("/")[-1]
                if pid in deleted:
                    return httpx.Response(200, json={})
                g = graphs[int(pid)-1]
                filename = g["7"]["inputs"]["filename_prefix"] + "_0001_.png"
                messages = [[n, dict(prompt_id=pid)] for n in
                            ("execution_start", "execution_cached", "execution_success")]
                messages[1][1]["nodes"] = [] if pid == "1" else ["1"]
                row = dict(prompt=[1, pid, g, {}, ["7"]], outputs={"7": {"images": [
                    dict(filename=filename, type="output")]}},
                    status=dict(status_str="success", completed=True, messages=messages))
                return httpx.Response(200, json={pid: row})
            self.assertEqual(path, "/view")
            return httpx.Response(200, content=IMAGE)
        @asynccontextmanager
        async def launch(engine, client):
            boot.prepare(engine)
            self.assertFalse(readiness.ready.is_set())
            with patch.object(client, "_transport", httpx.MockTransport(backend)):
                yield boot.CHECKSUMS[engine]
        async def execute(envelope, infer, limit):
            self.assertEqual(limit, 285)
            async def persist(data):
                self.assertEqual(base64.b64decode(data["image"]["b64_json"]), IMAGE)
            await infer(persist)
        out = io.StringIO()
        with (patch.object(boot, "launch", launch), patch.object(delivery, "execute", execute),
              redirect_stdout(out)):
            prepared.activate()
            verify.assert_called_once_with(Path.cwd(), prepared.FILES["comfyui"], "comfyui", verify_only=True)
            with TestClient(worker.create_app()) as client:
                self.assertTrue(readiness.ready.is_set())
                self.assertEqual(deleted, {"1"})
                self.assertEqual(graphs[0]["4"]["inputs"]["width"], 256)
                for rid in ("private_request", "second_request"):
                    data = M92["envelope"](dict(body, request_id=rid), "rev")
                    self.assertEqual(client.post("/v1/images/generations", json=data).status_code, 202)
        self.assertFalse(readiness.ready.is_set())
        self.assertEqual(deleted, {"1", "2", "3"})
        lines = out.getvalue().splitlines()
        for word in ("sensitive", "private_request", "second_request", "Signature", "Bearer", "relaymux_"):
            self.assertNotIn(word, out.getvalue())
        records = [dict(source="container", line=line) for line in lines]
        data = lab.parse_trace(records, "image", lab.sha(body["request_id"]), lab.sha(IMAGE))
        self.assertEqual(set(data["stages"]), {"activated", "engine_ready", "warmup_graph",
                                               "warmup", "ready_200", "generation"})
        self.assertNotEqual(data["output_hash"], json.loads(lines[-1])["output_hash"])
        self.assertEqual(json.loads(lines[-1])["request_hash"], lab.sha("second_request"))
        for change in (dict(boot_id="wrong"), dict(sampled=False), dict(decoded="unknown"),
                       dict(checkpoint_cached=False), dict(elapsed_ms=285001), dict(request_hash="wrong"),
                       dict(png_sha256="wrong")):
            bad = json.dumps(json.loads(lines[-2]) | change)
            with self.assertRaises(ValueError):
                lab.parse_trace(records[:-2]+[dict(source="container", line=bad)], "image",
                                lab.sha(body["request_id"]), lab.sha(IMAGE))
        with self.assertRaises(ValueError):
            lab.parse_trace(records[1:], "image", lab.sha(body["request_id"]), lab.sha(IMAGE))

    def test_control_wakeup(self):
        instance = lab.Lab(self.plan, 18979)
        with (patch.object(instance, "zero", return_value=dict(end=1, workers="set")), patch.object(instance, "http"),
              patch.object(instance, "trial", return_value=dict(trial_ms=5)),
              patch.object(instance, "wakeups", side_effect=[1, 2]),
              self.assertRaisesRegex(ValueError, "control_wake")):
            instance.cold(dict(app="ep", deployment="dep"), "one")

    def test_endpoint_readback_and_zero(self):
        instance = lab.Lab(self.plan, 18979)
        c = dict(app="ep_test", flashboot="OFF", image="pinned", volume="v", region="EU-RO-1",
                 manifest="m", layout="image", pin="b"*64, idle=30)
        ep = dict(id=c["app"], image="pinned", version=3, type="LOAD_BALANCER", flashboot="OFF",
                  dataCenterIds=[c["region"]], mounts={"global": [dict(volumeId="v")]}, gpu=dict(pools=["ADA_24"]),
                  workers=dict(min=0, max=1, idleTimeout=30, initTimeout=600), timeout=300000,
                  env=dict(PORT_HEALTH="8001", RM_MANIFEST="m", RM_IMAGE_RUNTIME=c["pin"]))
        idle = dict(id="idle-worker", status="IDLE", startedAt="2026-12-20T02:42:57Z")
        quiet = dict(endpointVersion=3, workers=[idle], summary=dict(dict.fromkeys(lab.COUNTS, 0), total=1, idle=1))
        free = dict(spendRate=dict(current=0))
        clock = MagicMock(**{"monotonic.return_value": 100})
        clock.time.side_effect = [10, 11, 17, 18, 19]
        with (patch.object(instance, "gate"), patch.object(lab, "time", clock),
              patch.object(instance, "rp", side_effect=[ep, quiet.copy(), free, ep, quiet.copy(), free]) as rp):
            self.assertEqual(instance.zero(c)["end"], 18)
            self.assertEqual([call.args[0] for call in rp.call_args_list],
                             ["serverless/ep_test", "serverless/ep_test/workers", "account/limits"]*2)
        for bad in (dict(version=4), dict(flashboot="FLASHBOOT"), dict(image="other"),
                    dict(env=ep["env"] | dict(RM_ARCHIVE="")), dict(workers=ep["workers"] | dict(min=1))):
            with (patch.object(instance, "gate"), patch.object(instance, "rp", return_value=ep | bad),
                  self.assertRaisesRegex(ValueError, "endpoint_drift")):
                instance.endpoint(c)

    def test_archive_trial_sse(self):
        instance = lab.Lab(self.plan, 18979)
        c = dict(deployment="dep", app="ep", layout="archive", idle=25, gpu="L4", region="test",
                 version=4, flashboot="OFF")
        worker = dict(id="worker", gpuCount=1, isStale=False, gpuTypeId="L4", dataCenterId="test")
        lines = []
        for stage in ("archive_verified", "archive_unpacked", "activated", "engine_ready",
                      "warmup_graph", "warmup", "ready_200", "generation"):
            row = dict(stage=stage, boot_id="b"*32, elapsed_ms=4)
            if stage == "activated":
                row.update(layout="archive", verification_ms=1, runtime_ms=3, weight_bytes=6938081905)
            if stage == "generation":
                row.update(checkpoint_cached=True, sampled=True, decoded=True, request_hash=lab.sha("req"),
                           png_sha256=lab.sha(IMAGE), output_hash=lab.sha("output"))
            lines.append("data: "+json.dumps(dict(source="container", line=json.dumps(row))))
        from datetime import datetime, timezone
        now = datetime.now(timezone.utc).timestamp()
        worker["startedAt"] = datetime.fromtimestamp(now, timezone.utc).isoformat()
        with (patch.dict(os.environ, RUNPOD_API_KEY="offline-fixture"),
              patch.object(instance, "gate", return_value=dict(boots={})), patch.object(lab.time, "sleep"),
              patch.object(instance, "rp", return_value=dict(endpointVersion=4, workers=[worker])),
              patch.object(instance, "rows", side_effect=[[(1,)], []]) as dispatch,
              patch.object(instance, "execution_for", return_value=dict(request="req", handle="h")),
              patch.object(instance, "http", side_effect=[dict(job_id="job", pending=True),
                           dict(job_id="job", png=base64.b64encode(IMAGE).decode())]) as gateway,
              patch.object(httpx, "stream") as stream):
            response = stream.return_value.__enter__.return_value
            response.status_code = 200
            response.iter_lines.return_value = lines
            result = instance.trial(c, "flash-repeat", dict(end=time.time(), starts={"worker": datetime.fromtimestamp(now-60, timezone.utc).isoformat()}))
            self.assertEqual((dispatch.call_count, result["png_sha256"], gateway.call_args_list[0].args[1]["inputs"]["seed"]), (2, lab.sha(IMAGE), 44))
            with self.assertRaisesRegex(ValueError, "warm_worker"):
                instance.trace(c, worker, result)
            repeated = dict(result, request="next")
            response.iter_lines.return_value = lines + ["data: " + json.dumps(dict(
                source="container", line=json.dumps(row | dict(request_hash=lab.sha("next")))))]
            resumed = instance.trace(c | dict(flashboot="FLASHBOOT"), worker, repeated)
            self.assertEqual((resumed["reuse"], resumed["stages"], resumed["client_ready_ms"]),
                             ("flashboot_resume", {"generation": 4}, None))
            for zero, stamp in (({"starts": {}}, worker["startedAt"]),
                                (result["zero"], result["zero"]["starts"]["worker"])):
                with self.assertRaisesRegex(ValueError, "warm_worker"):
                    instance.trace(c | dict(flashboot="FLASHBOOT"), worker | dict(startedAt=stamp), dict(repeated, zero=zero))
            instance.seen.clear()
            with self.assertRaisesRegex(ValueError, "warm_worker"):
                instance.trace(c, worker, dict(result, issued_at=result["issued_at"] + 60))
        raw = Path("round.jsonl").read_text()
        self.assertNotIn("offline-fixture", raw)
        self.assertNotIn(lab.INPUT["prompt"], raw)
        self.assertIn("archive_unpacked", raw)
        self.assertEqual(json.loads(raw.splitlines()[-1])["reuse"], "unknown")

    def test_modal_customer_loopback(self):
        local = MODAL["Checks"]()
        self.addCleanup(local.doCleanups)
        local.setUp()
        f = local.f
        f.configure("B")
        f.fault, fetch, gateway = "no_snapshot", f.AppFetchLogs, f.gateway
        async def logs(req):
            reply = await fetch(req)
            text = ("Creating GPU memory snapshot for Function." if req.task_id.startswith("job")
                    else "Restoring Function from memory snapshot.")
            reply.batches[0].items.add(file_descriptor=lab.modal.zero.pb.FILE_DESCRIPTOR_INFO, data=text)
            return reply
        def serve(path, body, headers):
            if path.startswith("/v1/tasks/") and headers.get("Authorization"):
                f.sleep(4)
            return gateway(path, body, headers)
        delayed, timeout = f.FunctionGetMetrics, [True]
        async def metrics(req):
            if timeout and timeout.pop():
                raise lab.asyncio.TimeoutError
            reply = await delayed(req)
            if len(f.calls) == 2 and f.now - f.calls[-1][1] < 205:
                for series in reply.series:
                    series.points[-1].value = 1
            return reply
        self.enterContext(patch.object(f, "FunctionGetMetrics", metrics))
        self.plan["cases"]["modal"], self.plan["baseline"]["at"] = f.d, f.now-5
        with patch.object(lab, "time", f), patch.object(f, "AppFetchLogs", logs), patch.object(f, "gateway", serve):
            instance = lab.Lab(self.plan, local.port)
            with patch.object(instance, "gate"), patch.object(instance, "settle") as settle:
                instance.modal_customer(local.runner, f)
        self.assertEqual([x.args[0] for x in settle.call_args_list], ["b0", "b1"])
        self.assertEqual((f.orders, f.idle), ([RUN+"-b0", RUN+"-b1"], ["denied"]))
        self.assertEqual(f.paths.count("/v1/media/image"), 2)
        self.assertGreater(f.now-f.calls[-1][1], 180)

    def test_cross_cloud_order_and_rollback(self):
        instance = lab.Lab(self.plan, 18979)
        lb = dict(app="ep")
        order = []
        def submit(c, label, replay=False):
            order.append((c, label, replay))
            return dict(task=label)
        def finish(c, job):
            task = job["task"]
            return dict(task=task, request=task, media=task, output_hash=task)
        with (patch.object(instance, "zero"), patch.object(instance, "route"), patch.object(instance, "settled"),
              patch.object(instance, "http"), patch.object(instance, "wakeups", return_value=3),
              patch.object(instance, "in_flight", return_value=True) as pending,
              patch.object(instance, "submit", side_effect=submit), patch.object(instance, "finish", side_effect=finish),
              patch.object(instance, "replace") as replace):
            instance.cross(lb)
        self.assertEqual([v.args for v in replace.call_args_list], [(instance.d, lb), (lb, instance.d)])
        self.assertEqual(pending.call_count, 4)
        self.assertEqual(order, [(instance.d, "forward-old", False), (lb, "forward-new", False),
                                 (lb, "same", False), (lb, "same", True),
                                 (lb, "rollback-old", False), (instance.d, "rollback-new", False)])


if __name__ == "__main__":
    unittest.main(verbosity=2)
