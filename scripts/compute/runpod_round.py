"""Isolated M9.2.5 lab. Activate pinned drafts serially under an independent cleanup watchdog."""
import argparse
import asyncio
import base64
import errno
import hashlib
import json
import os
from pathlib import Path
import re
import socket
import sys
import time
from decimal import Decimal, ROUND_CEILING
from urllib.parse import urlsplit

import httpx

sys.path.insert(0, str(Path(__file__).resolve().parent))
import modal_round as modal
from modal_zero import require

STOP, HARD, TAIL = 5_000_000, 6_000_000, 1_000_000
LIMITS = dict(matrix=2_850_000, modal=950_000, cross=950_000, shared=2_450_000)
RESOURCES, COUNTS, HEX = (modal.probe[k] for k in ("RESOURCES", "COUNTS", "HEX"))
amount, idle_workers, verify_zero = (modal.probe[k] for k in ("amount", "idle_workers", "verify_zero"))
parse_trace, compare, isolation = (modal.probe[k] for k in ("parse_trace", "compare", "isolation"))
INPUT = dict(prompt="A mountain lake at sunrise", width=512, height=512, seed=42)
ADMIN = modal.ADMIN + "deployments/"
ID = re.compile("[a-zA-Z0-9_-]{3,100}")


def check_cleanup(plan, report, since, *, retry=False):
    modal.probe["check_cleanup"](plan, report, since, HARD, retry=retry)


def sha(value):
    return hashlib.sha256(value if isinstance(value, bytes) else value.encode()).hexdigest()


def micro(value):
    usd = Decimal(str(value))
    require(usd.is_finite() and usd >= 0, "invalid_usd")
    return amount(int((usd * 1_000_000).to_integral_value(rounding=ROUND_CEILING)))


def authorize(args):
    require(args.approved_isolated_test and os.getenv("RELAYMUX_M92_LIVE") == "1", "disabled")
    require(re.fullmatch("m925-[a-z0-9-]{8,40}", args.run) and 1024 <= args.port <= 65535, "identity")
    require(os.getenv("RELAYMUX_PREPARE_EGRESS") == "direct" and modal.modal.__version__ == "1.7.1", "lab")
    require(all(os.getenv(k, "").strip() for k in ("MODAL_TOKEN_ID", "MODAL_TOKEN_SECRET",
                "RELAYMUX_A_KEY", "RELAYMUX_A_SESSION", "RELAYMUX_A_CSRF")), "isolated_credentials")
    management = os.getenv("RUNPOD_API_KEY", "")
    inference = os.getenv("RUNPOD_INFERENCE_KEY", "")
    require(management != inference and all(len(k) >= 12 and not any(c.isspace() for c in k)
            for k in (management, inference)), "separate_runpod_credentials")


class Budget:
    def __init__(self, plan):
        self.run, self.base, self.peak = plan["run"], plan["baseline"], 0
        self.active, self.closed = {}, set()
        prior = plan.get("settled_micro", dict.fromkeys(LIMITS, 0))
        require(prior.keys() == LIMITS.keys(), "prior_groups")
        self.settled = {k: amount(v) for k, v in prior.items()}
        self.meters = [0, 0, 0]
        self.charged = dict.fromkeys(LIMITS, 0)
        self.reserves = plan["reserve_micro"]
        self.rates = plan["rate_micro_per_sec"]
        for key in ("runpod_balance", "modal_meter", "modal_bill", "other_meter"):
            amount(self.base[key])
        require(self.base["runpod_balance"] > 0 and 0 < self.base["at"] <= time.time(), "baseline")

    def check(self, h, group=None, call_id=None, platform=None, idle=0):
        require(h["run"] == self.run and h["armed"] is True and h["isolated"] is True and not h["reason"]
                and modal.probe["fresh_meters"](h, self.base["at"], time.time()), "watchdog")
        rp = self.base["runpod_balance"] - amount(h["runpod_balance"])
        usage = max(amount(h[k]) - self.base[k] for k in ("modal_meter", "modal_bill"))
        other = amount(h["other_meter"]) - self.base["other_meter"]
        require(min(rp, usage, other) >= 0, "meter_reset")
        self.meters = list(map(max, self.meters, (rp, usage, other)))
        for k in LIMITS:
            self.charged[k] = max(self.charged[k], amount(h["projected"][k]))
        self.peak = max(self.peak, sum(self.meters) + amount(h["unbilled"]),
                        sum(self.charged.values()), sum(self.settled.values()))
        self.cleanup = max(TAIL, amount(h["cleanup"]))
        if group is None:
            return self.exposure()
        require(call_id and call_id not in self.active and call_id not in self.closed, "duplicate_call")
        require(group == "cross" or (group, platform) in (("matrix", "runpod"), ("modal", "modal")), "group")
        minimum, seconds = {"runpod": (373, 600), "modal": (250, 900)}[platform]
        rate, reserve = amount(self.rates[platform]), amount(self.reserves[platform])
        require(rate >= minimum and max(rate*(seconds+amount(idle)+30), amount(h["worst_next"][platform]))
                <= reserve and h["worst_next"][platform] > 0, "quote")
        total = self.exposure(group, reserve)
        self.active[call_id] = dict(group=group, reserve_micro=reserve, rate_micro_per_sec=rate,
                                    started_at=time.monotonic_ns(), idle=idle)
        return total

    def elapsed(self, entry, idle=0):
        ns = amount(time.monotonic_ns() - entry["started_at"])
        return ((ns + (30+idle)*10**9)*entry["rate_micro_per_sec"] + 10**9-1)//10**9

    def exposure(self, group=None, reserve=0):
        pending = dict.fromkeys(LIMITS, 0)
        for entry in self.active.values():
            pending[entry["group"]] += max(entry["reserve_micro"], self.elapsed(entry))
        if group:
            pending[group] += reserve
        total = self.peak + sum(pending.values())
        require(total + self.cleanup <= HARD, "hard_limit")
        require(total < STOP, "stop_line")
        require(all(max(self.charged[k], self.settled[k])+pending[k] <= cap for k, cap in LIMITS.items()),
                "stage_limit")
        return total

    def settle(self, call_id, *, terminal, zero=False):
        entry = self.active[call_id]
        group = entry["group"]
        require(terminal is True and (zero is True or group == "cross"), "unsettled")
        cost = self.elapsed(entry, 0 if zero is True else entry["idle"])
        self.settled[group] += cost
        self.closed.add(call_id)
        del self.active[call_id]
        self.peak = max(self.peak, sum(self.settled.values()))
        self.exposure()
        return cost

class Lab(modal.Lab):
    """Reuse the Modal lab's loopback admin transport and read-only SQLite checks."""
    def __init__(self, plan, port, *, approved=False):
        self.run, self.port, self.plan = plan["run"], port, plan
        self.args = argparse.Namespace(run=self.run, port=port, approved_isolated_test=approved)
        self.group, self.d, self.budget = "B", plan["cases"]["modal"], Budget(plan)
        self.deadline = time.monotonic() + 3600
        self.seen, self.jobs, self.endpoints = set(), {}, []
        self.worker_boots = {}

    def gate(self, group=None, label=None, target=None):
        authorize(self.args)
        require(not Path("HALT").exists() and time.monotonic() < self.deadline, "halt")
        h = modal.read("heartbeat")
        require(h["cleanup_ready"] is True and h["credentials_verified"] is True, "watchdog_not_ready")
        platform = "modal" if target is self.d else "runpod"
        exposure = self.budget.check(h, group, label, platform, target["idle"] if target else 0)
        if group:
            modal.log("reserve", label=label, platform=platform, group=group, exposure=exposure)
        return h

    def release(self):
        self.gate()  # Only settle after the verified pair.

    def settle(self, label, *, zero=True):
        cost = self.budget.settle(label, terminal=True, zero=zero)
        modal.log("settle", label=label, micro=cost)
        self.gate()

    def rp(self, path, *, absent=False):
        authorize(self.args)
        with httpx.Client(trust_env=False, timeout=10) as client:
            reply = client.get("https://api.runpod.io/v2/" + path,
                               headers={"Authorization": "Bearer " + os.environ["RUNPOD_API_KEY"]})
            require(reply.status_code == (404 if absent else 200), "runpod_status")
            if not absent:
                return json.loads(reply.content, parse_float=Decimal)

    def preflight(self):
        p = self.plan
        require("settled_micro" in p, "prior_groups")
        h = self.gate()
        require(p["isolated"] is True and sha(os.environ["MODAL_TOKEN_ID"]) == p["modal_identity"]
                and sha(self.rp("account")["id"]) == p["runpod_account"], "wrong_account")
        balance = micro(self.rp("billing/balance")["balanceAmount"])
        meter = micro(modal.cli_json("billing", "summary")["metered_cost"])
        self.budget.check(dict(h, runpod_balance=min(h["runpod_balance"], balance),
                               modal_meter=max(h["modal_meter"], meter)))
        require(balance >= HARD - self.budget.peak and self.rows("SELECT COUNT(*) FROM models WHERE id=?", (modal.MODEL,)) == [(0,)],
                "preflight")
        modal.probe["check_plan"](p, self.http(modal.ADMIN+"workloads"),
                                  lambda key: self.http(ADMIN+key)["deployment"])
        self.gate()

    def endpoint(self, c):
        self.gate()
        modal.probe["check_endpoint"](c, self.rp("serverless/" + c["app"]))

    def activate(self, name):
        c = self.plan["cases"][name]
        self.gate()
        modal.probe["single_endpoint"](self.rp("serverless"), None)
        request = dict(run=self.run, deployment=c["deployment"], artifact=c["artifact"], revision=c["revision"])
        modal.save("select-"+name, request)
        end = time.monotonic()+300
        while not Path("selected-"+name+".json").exists():
            self.gate()
            require(time.monotonic() < end, "selection_timeout")
            time.sleep(1)
        require(modal.read("selected-"+name) == request, "selection_drift")
        modal.probe["single_endpoint"](self.rp("serverless"), None)
        label = "init-"+name
        self.gate("matrix", label, c)
        key = self.run+"-"+label
        modal.claim("deploy-"+name, key)
        path = ADMIN+c["deployment"]
        dep = self.http(path+"/deploy", dict(idempotency_key=key), timeout=75)["deployment"]
        app = dep["remote_app_id"]
        require(ID.fullmatch(app) and app not in self.endpoints, "endpoint_id")
        self.endpoints.append(app)
        self.plan["resources"]["endpoints"].append(sha(app))
        c["app"] = app
        modal.save("dep-"+name, c)
        modal.probe["single_endpoint"](self.rp("serverless"), app)
        self.endpoint(c)
        for op in ("reconcile", "health"):
            self.gate()
            dep = self.http(path+"/"+op, dict(idempotency_key=key+"-"+op))["deployment"]
            require((dep["id"], dep["artifact_id"], dep["revision"], dep["remote_app_id"]) ==
                    (c["deployment"], c["artifact"], c["revision"], app), "deployment_drift")
        require(dep["lifecycle_state"] == "deployed" and dep["health_status"] == "control_ready", "control")
        self.zero(c, since=time.time(), timeout=600)
        self.settle(label)
        return c

    def retire(self, c):
        self.gate()
        path = ADMIN+c["deployment"]
        require(not self.http(path).get("pending_executions") and not self.budget.active, "still_pending")
        result = self.http(path+"/drain-stop", dict(idempotency_key=self.run+"-stop-"+c["deployment"]), timeout=75)
        require(result["deployment"]["lifecycle_state"] == "stopped", "not_stopped")
        self.rp("serverless/"+c["app"], absent=True)
        Path("retired-"+c["deployment"]).touch(exist_ok=False)
        modal.log("retired", endpoint=sha(c["app"]), status=404)

    def zero(self, c, *, since=0, timeout=120):
        end, first = time.monotonic()+c["idle"]+timeout, None
        while time.monotonic() < end:
            self.endpoint(c)
            begin = time.time()
            if since and begin < since+c["idle"]+5:
                time.sleep(1)
                continue
            v = self.rp("serverless/"+c["app"]+"/workers")
            rate = micro(self.rp("account/limits")["spendRate"]["current"])
            require(v["endpointVersion"] == c["version"], "version_drift")
            v.update(id=c["app"], version=c["version"], begin=begin, end=time.time(), rate_micro_hour=rate)
            identity = idle_workers(v)
            if identity is not None and first and identity == idle_workers(first):
                verify_zero(first, v, time.time())
                digest = sha(json.dumps(identity))
                modal.log("zero", endpoint=sha(c["app"]), begin=first["begin"], end=v["end"],
                          idle=len(identity), worker_set=digest, rate_micro_hour=rate)
                return dict(end=v["end"], workers=digest, starts=dict(identity))
            first = v if identity is not None else None
            time.sleep(5.1)
        raise ValueError("zero_timeout")

    def trace(self, c, worker, result):
        require(ID.fullmatch(worker["id"]) and worker["isStale"] is False and worker["gpuCount"] == 1
                and worker["gpuTypeId"] == c["gpu"] and worker["dataCenterId"] == c["region"], "wrong_worker")
        url = "https://api.runpod.io/v2/serverless/"+c["app"]+"/workers/"+worker["id"]+"/logs?tail=5000"
        self.gate()
        with httpx.stream("GET", url, trust_env=False, timeout=10,
                          headers={"Authorization": "Bearer "+os.environ["RUNPOD_API_KEY"]}) as response:
            require(response.status_code == 200, "logs")
            end = time.monotonic()+20

            def records():
                for line in response.iter_lines():
                    require(time.monotonic() < end, "logs_timeout")
                    if line.startswith("data:"):
                        yield json.loads(line[5:])

            key = c["app"], worker["id"]
            prior = result["zero"]["starts"].get(worker["id"]), self.worker_boots.get(key)
            data = modal.probe["cold_trace"](records(), c["layout"], sha(result["request"]), result["png_sha256"],
                                             result["issued_at"], self.seen, c["flashboot"], worker.get("startedAt"), prior)
            self.seen.add(data["boot"])
            self.worker_boots[key] = data["boot"]
            return data

    def trial(self, c, label, zero=None):
        path = ADMIN+c["deployment"]+"/trial"
        heartbeat = self.gate("modal" if c is self.d else "matrix", label, c)
        if c is not self.d:
            self.seen.update(heartbeat["boots"].get(c["app"], []))
        issued = time.time()
        require(c is self.d or zero is not None and 0 <= issued-zero["end"] <= 60, "stale_zero")
        key = self.run+"-"+label
        modal.claim(label, key)
        start = time.monotonic()
        inputs = dict(INPUT, seed=43 if c is self.d else {"flash-repeat": 44}.get(label, INPUT["seed"]))
        reply = self.http(path, dict(inputs=inputs, idempotency_key=key), (202,))
        self.jobs[label] = job = reply["job_id"]
        accepted = round((time.monotonic()-start)*1000)
        require(job and reply["pending"] is True, "trial")
        while time.monotonic()-start < 405:
            time.sleep(2)
            self.gate()
            if c is not self.d and self.rows("SELECT 1 FROM compute_executions WHERE owner_id=? AND phase='dispatch'", (job,)):
                continue
            reply = self.http(path, dict(lookup=True, job_id=job), (200, 202))
            require(reply["job_id"] == job, "job_drift")
            if reply.get("pending"):
                continue
            png = base64.b64decode(reply["png"], validate=True)
            modal.probe["check_png"](png, 512)
            ms = round((time.monotonic()-start)*1000)
            data = dict(issued_at=issued, accepted_ms=accepted, trial_ms=ms, png_sha256=sha(png),
                        zero=zero, **self.execution_for(c, job))
            if c is not self.d:
                view = self.rp("serverless/"+c["app"]+"/workers")
                require(view["endpointVersion"] == c["version"], "version_drift")
                require(ms <= 405000, "lb_window")
                for worker in sorted(view["workers"], key=lambda w: w.get("startedAt") or "", reverse=True):
                    if worker["isStale"]:
                        continue
                    try:
                        trace = self.trace(c, worker, data)
                    except (ValueError, httpx.ReadTimeout) as exc:
                        if isinstance(exc, ValueError) and str(exc) != "trace_no_request":
                            raise
                        continue
                    modal.log("trial", label=label, worker=sha(worker["id"]), accepted_ms=accepted,
                              trial_ms=ms, flashboot=c["flashboot"], **trace)
                    break
                else:
                    raise ValueError("trace_no_request")
            return data
        raise ValueError("trial_timeout")

    def execution_for(self, c, task):
        row, = self.rows("SELECT request_id,handle,phase,deployment_id,artifact_id,revision "
                         "FROM compute_executions WHERE owner_id=?", (task,))
        require(row[2:] == ("completed", c["deployment"], c["artifact"], c["revision"])
                and row[0] and row[1], "execution")
        return dict(request=row[0], handle=row[1])

    def wakeups(self, c):
        since, end = time.time(), time.monotonic()+25
        while time.monotonic() < end:
            h = self.gate()
            if h["worker_at"].get(c["app"], 0) >= since:
                return amount(h["wakeups"][c["app"]])
            time.sleep(.5)
        raise ValueError("stale_worker_history")

    def cold(self, c, label):
        prior = self.zero(c)
        result = self.trial(c, label, prior)
        quiet = self.zero(c, since=time.time())
        before = self.wakeups(c)
        self.http(ADMIN+c["deployment"]+"/health", dict(idempotency_key=self.run+"-control-"+label))
        require(self.zero(c)["workers"] == quiet["workers"] and self.wakeups(c) == before, "control_wake")
        self.settle(label)
        return result["trial_ms"]

    def reconcile_window(self, c, label, reason="worker_window"):
        key = self.run+"-"+label
        require(Path(label+".claim").read_text() == key, "claim_drift")
        request = sha(json.dumps([c["deployment"], key], separators=(",", ":")))
        limit = time.monotonic()+180
        while True:
            self.gate()
            reply = self.http(ADMIN+c["deployment"]+"/trial", dict(lookup=True, idempotency_key=key), (200, 202))
            job = reply["job_id"]
            require(job == self.jobs[label], "job_drift")
            if not reply.get("pending"):
                break
            require(time.monotonic() < limit, "trial_unresolved")
            time.sleep(2)
        result = self.execution_for(c, job)
        require(result["request"] == request, "trial_identity")
        self.zero(c, since=time.time())
        self.settle(label)
        modal.log("window_exceeded", label=label, request_hash=sha(request), reason=reason)

    def candidate(self, c, label):
        try:
            return self.cold(c, label)
        except ValueError as exc:
            if str(exc) not in ("lb_window", "trial_timeout", "worker_window", "warm_worker"):
                raise
            self.reconcile_window(c, label, str(exc))
            return None

    def matrix(self):
        cases = self.plan["cases"]
        samples = {}
        for name in ("archive", "image"):
            c = self.activate(name)
            samples[name] = self.candidate(c, name)
            self.retire(c)
        valid = [k for k, ms in samples.items() if ms is not None]
        require(valid, "no_candidate")
        winner = min(valid, key=samples.get)
        modal.log("candidate", layout=winner, archive_ms=samples["archive"], image_ms=samples["image"])
        flash = self.activate("flash-"+winner)
        compare(cases[winner], flash, flash=True)
        self.cold(flash, "flash-first")
        self.cold(flash, "flash-repeat")
        self.retire(flash)
        off = self.activate("off-"+winner)
        compare(off, flash, flash=True)
        self.cold(off, "off-repeat")
        return off

    def route(self, c):
        dep, = [d for d in self.http(modal.ADMIN+"deployments")["data"]
                if d["lifecycle_state"] == "published" and d["published_model_id"] == modal.MODEL]
        require(dep["id"] == c["deployment"] and dep["revision"] == c["revision"]
                and dep["artifact_id"] == c["artifact"] and dep["remote_app_id"] == c["app"]
                and dep["health_status"] == "healthy", "route")

    def replace(self, old, new):
        self.gate()
        if old:
            self.route(old)
        cost = dict(v=1, currency="USD", items=[dict(meter="calls", basis=1, tiers=[dict(price_micro=100)])])
        retail = dict(v=1, items=[dict(meter="calls", basis=1, tiers=[dict(price_micro=0)])])
        self.http(ADMIN+new["deployment"]+"/publish", dict(model_id=modal.MODEL, billing_mode="items",
                  access_mode="whitelist_only", allow_lossy_failover=True, cost_spec_json=json.dumps(cost),
                  retail_spec_json=json.dumps(retail), replace_deployment_id=old["deployment"] if old else ""))
        self.route(new)

    def submit(self, c, label, replay=False, zero_at=None):
        self.route(c)
        self.gate(None if replay else "modal" if zero_at is not None else "cross", label, c)
        key = self.run+"-"+label
        if not replay:
            modal.claim(label, key)
        issued = time.time()
        require(zero_at is None or 0 <= issued-zero_at <= 60, "expired_zero")
        r = self.http("/v1/images/generations", dict(INPUT, model=modal.MODEL), (202,), access="customer", key=key)
        require(ID.fullmatch(r["id"]), "submit")
        return dict(task=r["id"], issued_at=issued, hot=label if zero_at is None and not replay else None)

    def finish(self, c, order):
        task = order["task"]
        end = time.monotonic()+405
        while time.monotonic() < end:
            self.gate()
            view = self.http("/v1/tasks/"+task, access="customer")
            if view["status"] == "completed":
                break
            require(view["status"] in ("queued", "submitting", "in_progress"), "customer_failed")
            time.sleep(1)
        else:
            raise ValueError("customer_timeout")
        path = view["result"]["image"]["url"]
        require(path.startswith("/v1/media/"), "media")
        png = self.http(path, access="public")
        modal.probe["check_png"](png, 512)
        result = self.execution_for(c, task)
        if c is not self.d:
            key = sha(result["request"])
            limit = time.monotonic()+25
            while not (trace := self.gate()["outputs"].get(key)):
                require(time.monotonic() < limit, "output_evidence_missing")
                time.sleep(.5)
            require(trace["endpoint"] == sha(c["app"]) and trace["png_sha256"] == sha(png)
                    and HEX.fullmatch(trace["output_hash"]), "wrong_output")
            result["output_hash"] = trace["output_hash"]
        usage = self.rows("SELECT u.charge_micro,u.status_code FROM usage_records u JOIN async_tasks a "
                          "ON u.request_id=a.request_id WHERE a.id=? AND a.status='completed' "
                          "AND u.request_id=? AND u.model_id=?", (task, result["request"], modal.MODEL))
        require(len(usage) == 1 and usage[0][0] == 0 and 200 <= usage[0][1] < 300, "ledger")
        modal.log("delivery", task=sha(task), request_hash=sha(result["request"]), png_sha256=sha(png),
                  deployment=sha(c["deployment"]), delivered_ms=round((time.time()-order["issued_at"])*1000))
        if order["hot"]:
            self.settle(order["hot"], zero=False)
        return dict(result, task=task, media=sha(urlsplit(path).path), png_sha256=sha(png))

    def modal_customer(self, runner, stub):
        self.path = ADMIN+self.d["deployment"]
        flow = modal.Round(self, stub, runner, window=300)
        modal.cli_idle(self.d["app"])
        capture = self.trial(self.d, "b0")

        def observe(label, result, previous):
            view = runner.run(flow.wait_zero(label, time.time()))
            evidence = runner.run(asyncio.wait_for(modal.zero.attribution(
                stub, self.d, view, previous, result["handle"], result["issued_at"]), 15))
            require(evidence["png_sha256"] == result["png_sha256"]
                    and evidence["request_hash"] == sha(result["request"]), "modal_identity")
            modal.log("modal", label=label, event_type=evidence["event"], stages=evidence["stages"],
                      snapshot=evidence["snapshot"], platform_snapshot=evidence["platform_snapshot"])
            self.settle(label)
            return view, evidence

        before, first = observe("b0", capture, None)
        require(first["event"] == "created", "capture")
        self.replace(None, self.d)
        self.settled("published")
        order = self.submit(self.d, "b1", zero_at=before["begin"])
        result = self.finish(self.d, order)
        ms = round((time.time()-order["issued_at"])*1000)
        self.settled("published")
        current, evidence = observe("b1", order | result, before)
        ids = dict(run=self.run, **{k: self.d[k] for k in ("deployment", "artifact", "revision")})
        sample = dict(ids, **result, issued_at=order["issued_at"], zero_at=before["begin"],
                      zero="operator_verified", success=True, target="modal", delivered_ms=ms)
        require(modal.probe["classify"](sample, dict(evidence, **ids)) == "direct_restore", "restore")
        self.history(result, control=True)
        runner.run(flow.wait_zero("b1-control", current["begin"], current))

    def in_flight(self, c, task):
        h = self.gate()
        rows = self.rows("SELECT request_id,phase FROM compute_executions WHERE owner_id=? AND deployment_id=? "
                         "AND artifact_id=? AND revision=?", (task, c["deployment"], c["artifact"], c["revision"]))
        if not rows:
            return False
        (request, phase), = rows
        require(phase in ("dispatch", "accepted", "running"), "missed_switch")
        # On a load balancer the HTTP acknowledgement follows completion. Require the
        # watchdog's independent R2 claim read before counting a dispatch as in flight.
        return phase in ("running", "accepted") or (isinstance(h["active_claims"], list)
                                                    and sha(request) in h["active_claims"])

    def switch(self, old, new, label):
        pending = self.submit(old, label+"-old")
        end = time.monotonic()+180
        while not self.in_flight(old, pending["task"]):
            require(time.monotonic() < end, "dispatch_timeout")
            time.sleep(.25)
        self.replace(old, new)
        require(self.in_flight(old, pending["task"]), "missed_switch")
        fresh = self.submit(new, label+"-new")
        self.finish(old, pending)
        result = self.finish(new, fresh)
        self.route(new)
        modal.log("switch", direction=label, old=sha(pending["task"]), new=sha(fresh["task"]))
        return result

    def cross(self, lb):
        first = self.switch(self.d, lb, "forward")
        second = self.finish(lb, self.submit(lb, "same"))
        quiet = self.zero(lb, since=time.time())
        before = self.wakeups(lb)
        replay = self.finish(lb, self.submit(lb, "same", replay=True))
        isolation(first, second, replay)
        self.http("/v1/tasks/"+first["task"], statuses=(401, 403), access="public")
        require(self.zero(lb)["workers"] == quiet["workers"] and self.wakeups(lb) == before, "replay_wake")
        self.switch(lb, self.d, "rollback")
        self.settled("published")

    def cleanup(self):
        since, retry = time.time(), sys.exc_info()[0] is not None
        modal.save("cleanup-request", dict(run=self.run, at=since, compute_only=retry))
        end = time.monotonic()+240
        while not Path("cleanup.json").is_file():
            require(time.monotonic() < end, "cleanup_missing")
            time.sleep(2)
        check_cleanup(self.plan, modal.read("cleanup"), since, retry=retry)
        with socket.socket() as sock:
            sock.settimeout(6)
            require(sock.connect_ex(("127.0.0.1", self.port)) == errno.ECONNREFUSED, "gateway_not_confirmed_stopped")
        if getattr(self, "verified_account", False):
            for app in self.endpoints:
                self.rp("serverless/"+app, absent=True)
        modal.log("compute_cleared" if retry else "cleanup_verified", run=self.run)

    def execute(self):
        authorize(self.args)
        modal.claim("round", self.run)
        try:
            self.preflight()
            self.verified_account = True
            lb = self.matrix()
            self.gate()
            with asyncio.Runner() as runner:
                client = runner.run(asyncio.wait_for(modal._Client.from_env(), 20))
                self.modal_customer(runner, client._stub)
            self.cross(lb)
            self.gate()
        except BaseException as error:
            Path("HALT").touch()
            modal.log("halt", category=type(error).__name__)
            raise
        finally:
            self.cleanup()


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--approved-isolated-test", required=True, action="store_true")
    parser.add_argument("--run", required=True)
    parser.add_argument("--port", type=int, default=18979)
    args = parser.parse_args()
    authorize(args)
    plan = modal.read("experiment")
    require(plan["run"] == args.run and not any(Path(k).exists() for k in
            ("cleanup.json", "cleanup-request.json", "HALT", "round.claim")), "stale_lab")
    Lab(plan, args.port, approved=args.approved_isolated_test).execute()


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        sys.exit("Stopped (" + type(exc).__name__ + "). Verify original executions, cleanup and billing.")
