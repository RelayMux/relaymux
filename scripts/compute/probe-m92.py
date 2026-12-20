"""Opt-in customer-side acceptance probe for a preconfigured loopback test gateway.

Never creates resources, switches routes, reads provider credentials or follows redirects.
Each invocation requires an explicit target and idempotency token. Keep access keys in env.
"""
import argparse
from datetime import datetime
import hashlib
import http.client
import json
import os
import re
import struct
import sys
import time
import zlib


def check(ok, reason):
    if not ok:
        raise ValueError(reason)


RESOURCES = ("apps", "containers", "modal_volumes", "secrets", "proxy_tokens", "endpoints",
             "pods", "global_volumes", "registries", "packages", "r2_prefixes")
COUNTS = ("running", "idle", "initializing", "throttled", "unhealthy", "total")
HEX = re.compile("[a-f0-9]{64}")


def amount(value):
    check(type(value) is int and 0 <= value < 2**63, "invalid_micro_usd")
    return value


def fresh_meters(h, start, now):
    # The operator heartbeat and RunPod meter stay live while Modal billing catches up.
    for field, window in (("at", 25), ("runpod_at", 25), ("modal_at", 120)):
        stamp = h.get(field, h["at"])
        if type(stamp) not in (int, float) or not start <= stamp <= now or now - stamp > window:
            return False
    return True


def idle_workers(view):
    counts = [amount(view["summary"][k]) for k in COUNTS]
    check(isinstance(view["workers"], list) and sum(counts[:-1]) == counts[-1] == len(view["workers"]),
            "worker_summary")
    if sum(counts[:1] + counts[2:-1]) or amount(view["rate_micro_hour"]):
        return None
    workers = []
    for worker in view["workers"]:
        key, start = worker["id"], worker["startedAt"]
        check(worker["status"] == "IDLE" and re.fullmatch("[A-Za-z0-9_-]{3,100}", key)
              and (start is None or isinstance(start, str) and timestamp(start) is not None), "idle_worker")
        workers.append((key, start))
    check(len({key for key, _ in workers}) == len(workers), "worker_identity")
    return tuple(sorted(workers))


def verify_zero(first, second, now):
    identities = idle_workers(first)
    check(first["id"] == second["id"] and first["version"] == second["version"]
            and first["end"] + 5 <= second["begin"] <= second["end"] <= now
            and 0 <= now - first["begin"] <= 60 and first["begin"] <= first["end"]
            and identities is not None and identities == idle_workers(second), "zero_unconfirmed")
    return identities


def timestamp(raw):
    if not isinstance(raw, str):
        return None
    try:
        value = datetime.fromisoformat(raw)
    except ValueError:
        return None
    return value.timestamp() if value.tzinfo else None


def cold_trace(records, layout, request, png, issued, seen, flashboot, worker_started, resume_from=None):
    """Select the boot that actually serviced this request, including on reused hosts."""
    boots, system = {}, []
    for entry in records:
        if entry.get("source") == "system":
            stamp = timestamp(entry.get("ts"))
            if stamp is not None and stamp >= issued:
                system.append((stamp, entry["line"].lower()))
            continue
        if entry.get("source") != "container":
            continue
        try:
            row = json.loads(entry["line"])
        except ValueError:
            continue
        boot = row.get("boot_id") if isinstance(row, dict) else None
        if not isinstance(boot, str) or not re.fullmatch("[a-f0-9]{32}", boot):
            continue
        chain = boots.setdefault(boot, [])
        if row.get("stage") == "generation" and row.get("request_hash") == request:
            if flashboot == "FLASHBOOT" and boot in seen and resume_from and resume_from[1] == boot:
                before, after = timestamp(resume_from[0]), timestamp(worker_started)
                check(before is not None and after is not None and before < after
                      and issued - 2 <= after <= time.time(), "warm_worker")
                check(row["png_sha256"] == png and HEX.fullmatch(row["output_hash"]), "generation_identity")
                for key in ("checkpoint_cached", "sampled", "decoded"):
                    check(row[key] is True, "generation_" + key)
                elapsed = amount(row["elapsed_ms"])
                check(elapsed <= 285000, "worker_window")
                return dict(boot=boot, stages={"generation": elapsed}, reuse="flashboot_resume",
                            client_ready_ms=None, pull_ms=None, worker_started=worker_started,
                            prior_worker_started=resume_from[0], output_hash=row["output_hash"],
                            request_hash=request, png_sha256=png)
            activated = next((x for x in chain if x[1].get("stage") == "activated"), None)
            check(boot not in seen and activated is not None
                  and not any(x[1].get("stage") == "generation" for x in chain), "warm_worker")
            at = timestamp(activated[0].get("ts"))
            started = at - amount(activated[1]["elapsed_ms"])/1000 if at is not None else timestamp(worker_started)
            check(started is not None and issued - 2 <= started <= time.time(), "warm_worker")
            data = parse_trace([x[0] for x in chain] + [entry], layout, request, png)
            ready_ms = round((started-issued)*1000) + data["stages"]["ready_200"]
            check(0 <= ready_ms <= 120000, "lb_window")
            pulls = [t for t, msg in system if "pulling" in msg]
            finish = max((t for t, msg in system if "downloaded" in msg and t <= started + 2), default=None)
            begin = max((t for t in pulls if finish is not None and t <= finish), default=None)
            pull = finish - begin if begin is not None else None
            restored = flashboot == "FLASHBOOT" and any(
                "flashboot" in msg and any(x in msg for x in ("restored", "restore complete", "cache hit"))
                and not any(x in msg for x in ("fail", "error", "miss")) and t <= started + 2
                for t, msg in system)
            data.update(reuse="flashboot_hit" if restored else "unknown" if pull is None else
                        "host_cache" if pull < 1 else "full_cold",
                        pull_ms=None if pull is None else round(pull*1000), client_ready_ms=ready_ms)
            return data
        chain.append((entry, row))
    raise ValueError("trace_no_request")


def parse_trace(records, layout, request_hash, png_sha256):
    stages, boot = {}, None
    order = ["archive_verified", "archive_unpacked"] if layout == "archive" else []
    order += ["activated", "engine_ready", "warmup_graph", "warmup", "ready_200", "generation"]
    for record in records:
        if record.get("source") != "container":
            continue
        try:
            row = json.loads(record["line"])
        except ValueError:
            continue
        if not isinstance(row, dict) or "boot_id" not in row:
            continue
        boot = boot or row["boot_id"]
        name = row["stage"]
        if name == "warmup_diagnostic":
            check("engine_ready" in stages and "warmup" not in stages and row["boot_id"] == boot, "warmup_trace")
            continue
        check(re.fullmatch("[a-f0-9]{32}", boot) and row["boot_id"] == boot
                and len(stages) < len(order) and name == order[len(stages)], "trace_sequence")
        stages[name] = amount(row["elapsed_ms"])
        if name == "activated":
            check(row["layout"] == layout and row["weight_bytes"] == 6938081905, "activation")
            timing = {k: amount(row[k]) for k in ("verification_ms", "runtime_ms")}
        if name == "generation":
            check(row["request_hash"] == request_hash and row["png_sha256"] == png_sha256
                    and HEX.fullmatch(row["output_hash"]) and all(row[k] is True for k in
                    ("checkpoint_cached", "sampled", "decoded")), "generation")
            check(stages["ready_200"] <= 120000 and stages[name] <= 285000, "worker_window")
            return dict(boot=boot, stages=stages, **timing, output_hash=row["output_hash"],
                        request_hash=request_hash, png_sha256=png_sha256)
    raise ValueError("trace_incomplete")


def check_cleanup(plan, report, since, hard, *, retry=False):
    check(report["run"] == plan["run"] and since <= report["at"] <= time.time()
            and report["independent"] is True and report["gateway_stopped"] is True
            and report["shared_volume_unchanged"] is True and amount(report["rate_micro_hour"]) == 0
            and amount(report["total_micro"]) <= hard, "cleanup_incomplete")
    compute = ("apps", "containers", "endpoints", "pods")
    check(report.get("compute_only", False) is retry, "cleanup_scope")
    for kind in compute if retry else RESOURCES:
        ids = plan["resources"][kind]
        checked = report["checked"][kind]
        check(isinstance(ids, list) and len(set(ids)) == len(ids) and all(HEX.fullmatch(x) for x in ids)
                and isinstance(checked, list) and all(HEX.fullmatch(x) for x in checked)
                and set(checked) >= set(ids) and amount(report["remaining"][kind]) == 0,
                "cleanup_inventory")
    if retry:
        for kind in ("packages", "global_volumes", "modal_volumes"):
            saved = report["retained"][kind]
            check(plan["resources"][kind] and sorted(saved) == sorted(plan["resources"][kind]), "asset_drift")
        return
    check(plan["resources"]["packages"] and all(report["ghcr"][key] == 404
            for key in report["checked"]["packages"]), "package_remains")


def compare(left, right, flash=False):
    for key in ("volume", "region", "gpu", "idle", "manifest", "blueprint", "connection"):
        check(left[key] == right[key], "matrix_drift")
    if flash:
        check(left["flashboot"] == "OFF" and right["flashboot"] == "FLASHBOOT"
                and all(left[k] == right[k] for k in ("image", "layout", "pin")), "flashboot_drift")
    else:
        check(left["layout"] == "archive" and right["layout"] == "image"
                and left["flashboot"] == right["flashboot"] == "OFF", "layout_drift")


def check_plan(p, inv, deployment):
    for kind in RESOURCES:
        ids = p["resources"][kind]
        check(isinstance(ids, list) and all(HEX.fullmatch(x) for x in ids)
                and (ids or kind in ("pods", "containers", "endpoints")), "inventory")
    cases = p["cases"]
    phase = p.get("phase")
    expected = {"modal", "off-image"}
    if phase != "cutover":
        expected.add("flash-image")
    if phase not in ("closing", "cutover"):
        expected.update(("image", "archive", "flash-archive", "off-archive"))
    check(set(cases) == expected
            and len({c["deployment"] for c in cases.values()}) == len(cases)
            and not p["resources"]["endpoints"], "cases")
    for label, c in cases.items():
        check(re.fullmatch("cdp_[A-Za-z0-9_-]{24}", c["deployment"])
                and re.fullmatch("build-[0-9a-f]{64}", c["artifact"]), "binding")
        check_case(p, label, c, deployment(c["deployment"]), inv)
    if phase == "cutover":
        return
    if phase == "closing":
        compare(cases["off-image"], cases["flash-image"], flash=True)
        return
    compare(cases["archive"], cases["image"])
    for k in ("archive", "image"):
        check(cases[k]["artifact"] == cases["off-"+k]["artifact"], "repeat_drift")
        compare(cases[k], cases["flash-"+k], flash=True)


def check_case(plan, name, c, dep, inv):
    check((dep["id"], dep["artifact_id"], dep["revision"]) ==
          (c["deployment"], c["artifact"], c["revision"]), "deployment")
    build = inv["builds"][c["artifact"]]
    cfg = json.loads(build["Artifact"]["runtime_spec_json"])
    target = build["Target"]
    asset = target["prepared"]
    check(target["Mode"] == "serverless" and cfg["min_workers"] == 0 and cfg["max_workers"] == 1
          and cfg["concurrency"] == 1 and asset["version"] == 2 and asset["engine"] == "comfyui"
          and asset["weight_bytes"] == 6938081905 and re.fullmatch(r"[^@]+@sha256:[0-9a-f]{64}", target["image"])
          and inv["digests"][c["artifact"]]["blueprint"] == c["blueprint"] == plan["blueprint"]
          and dep["connection_id"] == target["ConnectionID"], "workload_drift")
    c["idle"] = cfg["idle_seconds"]
    if name == "modal":
        check(dep["lifecycle_state"] == "deployed" and dep["health_status"] == "control_ready"
              and dep["remote_app_id"] == c["app"] and re.fullmatch("[a-zA-Z0-9_-]{3,100}", c["app"])
              and c["idle"] == 10 and dep["driver"] == "modal" and target["GPU"] == "L4"
              and c["mode"] == cfg["snapshot_mode"] == "gpu"
              and hashlib.sha256(c["app"].encode()).hexdigest() in plan["resources"]["apps"], "modal_target")
        return
    check(dep["driver"] == "runpod" and target["GPU"] == "ADA_24" and dep["lifecycle_state"] == "draft"
          and not dep["remote_app_id"] and not c.get("app") and "version" not in c
          and hashlib.sha256(asset["volume"].encode()).hexdigest() in plan["resources"]["global_volumes"],
          "runpod_target")
    image = asset.get("image_runtime")
    check(bool(image) != bool(asset.get("archive")), "ambiguous_layout")
    c.update(layout="image" if image else "archive", pin=image or asset["archive"], image=target["image"],
             volume=asset["volume"], region=target["Region"], connection=target["ConnectionID"],
             manifest=asset["manifest"], flashboot=cfg["flashboot"], gpu=plan["actual_gpu"])


def single_endpoint(view, app):
    check(view["pagination"]["hasNextPage"] is False and isinstance(view["endpoints"], list)
          and [v["id"] for v in view["endpoints"]] == ([app] if app else []), "endpoint_overlap")


def reuse_type(signal, c, issued):
    reuse = signal.get("event", "unknown")
    if (signal.get("endpoint") != hashlib.sha256(c["app"].encode()).hexdigest() or not HEX.fullmatch(signal.get("evidence", ""))
            or not issued <= signal.get("at", 0) <= time.time()
            or reuse not in ("full_cold", "host_cache", "flashboot_hit")
            or reuse == "flashboot_hit" and c["flashboot"] != "FLASHBOOT"):
        reuse = "unknown"
    return reuse


def check_endpoint(c, r):
    w, env = r["workers"], r["env"]
    check(r["id"] == c["app"] and r["image"] == c["image"] and r["type"] == "LOAD_BALANCER"
            and type(r["version"]) is int and r["version"] >= 1
            and r["flashboot"] == c["flashboot"] and r["dataCenterIds"] == [c["region"]]
            and r["mounts"]["global"] == [{"volumeId": c["volume"]}] and r["gpu"]["pools"] == ["ADA_24"]
            and (w["min"], w["max"], w["idleTimeout"], w["initTimeout"]) == (0, 1, c["idle"], 600)
            and r["timeout"] == 300000 and env["PORT_HEALTH"] == "8001" and env["RM_MANIFEST"] == c["manifest"]
            and env.get("RM_IMAGE_RUNTIME") == (c["pin"] if c["layout"] == "image" else None)
            and env.get("RM_ARCHIVE") == (c["pin"] if c["layout"] == "archive" else None)
            and r["version"] == c.setdefault("version", r["version"]), "endpoint_drift")


def isolation(first, second, replay):
    for key in ("task", "request", "media", "output_hash"):
        check(first[key] and second[key] and first[key] != second[key], "output_collision")
    check(second == replay, "replay_drift")


def check_png(png, side):
    """Verify the RGB/RGBA, non-interlaced image contract without decoding arbitrary formats."""
    check(png.startswith(b"\x89PNG\r\n\x1a\n"), "invalid PNG")
    offset, channels, compressed = 8, 0, bytearray()
    while offset + 12 <= len(png):
        length, tag = struct.unpack_from(">I4s", png, offset)
        end = offset + 8 + length
        check(end + 4 <= len(png), "truncated image")
        data = png[offset+8:end]
        check(zlib.crc32(tag + data) == struct.unpack_from(">I", png, end)[0], "image checksum")
        if tag == b"IHDR":
            check(offset == 8 and length == 13 and data[:8] == struct.pack(">II", side, side),
                  "wrong dimensions")
            check(data[8] == 8 and data[9] in (2, 6) and data[10:] == bytes(3), "unexpected image type")
            channels = 3 if data[9] == 2 else 4
        elif tag == b"IDAT":
            check(channels, "missing image header")
            compressed.extend(data)
        elif tag == b"IEND":
            check(not data and end + 4 == len(png), "trailing content")
            stride = side * channels + 1
            z = zlib.decompressobj()
            pixels = z.decompress(compressed, side * stride + 1)
            check(z.eof and not z.unused_data and len(pixels) == side * stride, "incomplete pixels")
            check(all(f <= 4 for f in pixels[::stride]), "invalid row filter")
            return
        offset = end + 4
    raise ValueError("missing image end")


def classify(sample, platform):
    """Join one trial or customer result to its operator-only invocation record."""
    for key in ("run", "deployment", "artifact", "revision"):
        check(sample.get(key) and sample[key] == platform.get(key), "wrong invocation")
    if sample.get("zero") != "operator_verified" or sample.get("success") is not True:
        return "unknown"
    zero, issued = sample.get("zero_at"), sample.get("issued_at")
    if type(zero) not in (int, float) or type(issued) not in (int, float) or not 0 <= issued - zero <= 60:
        return "unknown"
    for field in ("gpu", "container"):
        value = platform.get(field)
        if not isinstance(value, str) or value.strip().lower() in ("", "unknown"):
            return "unknown"
    if platform["container"] != platform.get("trace_container"):
        return "unknown"
    if sample.get("target") == "text":
        if (sample.get("chunks", 0) <= 1 or sample.get("completion_tokens", 0) <= 0
                or "first_content_ms" not in sample
                or sample.get("finish_ms", 0) - sample["first_content_ms"] <= 20):
            return "unknown"
    elif not re.fullmatch("[a-f0-9]{64}", sample.get("png_sha256") or ""):
        return "unknown"
    elif sample.get("trial") is True:
        if not sample.get("trial_ms") or sample.get("width") != 512 or sample.get("height") != 512:
            return "unknown"
    elif not sample.get("delivered_ms"):
        return "unknown"
    event = platform.get("event")
    if sample.get("target") == "lb":
        if event == "flashboot_hit" and platform.get("flashboot") == "FLASHBOOT":
            return event
        return event if event in ("host_cache", "full_cold") else "unknown"
    if sample.get("target") not in ("modal", "text"):
        return "unknown"
    snapshot, marker = platform.get("snapshot"), platform.get("platform_snapshot")
    if marker is not None and (marker not in ("SNAPSHOT", "RESTORE") or snapshot not in ("UNSPECIFIED", marker)):
        return "unknown"
    behavior = marker if snapshot == "UNSPECIFIED" else snapshot
    stages = platform.get("stages")
    if event in ("created", "rebuilt"):
        if behavior != "SNAPSHOT" or not isinstance(stages, dict) or "capture_ready" not in stages:
            return "unknown"
    if event == "full_cold" and behavior != "NONE":
        return "unknown"
    if event == "restored" and platform.get("mode") == "gpu":
        if (behavior != "RESTORE" or not isinstance(stages, dict) or "revalidated" not in stages
                or {"activated", "activation", "capture_ready"} & stages.keys()):
            return "unknown"
        if platform.get("engine") == "engine_restart":
            return "restore_restart"
        request = sample.get("request")
        if (platform.get("engine") != "engine_retained"
                or platform.get("gpu") != "L4" or platform.get("new_container") is not True
                or not {"engine_probe", "engine_retained", "generation"} <= stages.keys()
                or {"engine_start", "engine_restart", "warmup",
                    "warmup_graph", "engine_ready", "probe_timeout", "archive_unpacked", "archive_verified"} & stages.keys()
                or any(type(ms) is not int or ms < 0 for ms in stages.values())
                or not isinstance(request, str) or not request or not sample.get("handle")
                or platform.get("handle") != sample["handle"]
                or platform.get("request_hash") != hashlib.sha256(request.encode()).hexdigest()
                or platform.get("png_sha256") != sample.get("png_sha256")):
            return "unknown"
        if platform.get("checkpoint_cached") is False:
            return "checkpoint_miss"
        if all(platform.get(key) is True for key in ("checkpoint_cached", "sampled", "decoded")):
            return "direct_restore"
    return event if event in ("created", "full_cold", "rebuilt") else "unknown"


def probe(args, evidence=None, *, authorize_image=None, on_accept=None):
    """An operator can supply one fresh in-memory zero record after the read-only route checks."""
    key = os.environ["RELAYMUX_A_KEY"]
    session = os.environ["RELAYMUX_A_SESSION"]
    deadline = time.monotonic() + 1560
    if authorize_image is not None:
        check(args.target == "modal" and not args.zero_record, "ambiguous authorization")
    check(key and session and re.fullmatch(r"[a-z0-9-]{1,64}", args.run), "missing test identity")

    def request(path, body=None, action="", admin=False, media=False):
        nonlocal start
        check(time.monotonic() < deadline, "deadline")
        conn = http.client.HTTPConnection("127.0.0.1", args.port, timeout=min(120, deadline - time.monotonic()))
        headers = {} if media else {"Authorization": "Bearer " + key}
        if admin:
            headers = {"Cookie": "relaymux_session=" + session}
        if body is not None:
            headers["Content-Type"] = "application/json"
            headers["Idempotency-Key"] = args.run + "-" + args.target + "-" + action
        payload = None if body is None else json.dumps(body)
        if action == "sdxl":
            issued = time.time()
            if "zero_at" in evidence:
                check(0 <= issued - evidence["zero_at"] <= 60, "expired before POST")
            evidence.update(issued_at=issued)
            start = time.monotonic()
        conn.request("GET" if body is None else "POST", path, payload, headers)
        response = conn.getresponse()
        check(response.status == (202 if action == "sdxl" else 200), "unexpected HTTP status")
        if action == "stream":
            return response
        data = response.read(16 << 20)
        conn.close()
        return data if media else json.loads(data)

    def active():
        rows = request("/api/v1/admin/compute/deployments", admin=True)["data"]
        live = [d for d in rows if d["lifecycle_state"] == "published" and d["published_model_id"] == args.model]
        check(len(live) == 1 and live[0]["health_status"] == "healthy", "ambiguous or unhealthy route")
        return live[0]

    dep = active()
    inv = request("/api/v1/admin/compute/workloads", admin=True)
    art = dep["artifact_id"]
    build = inv["builds"][art]
    expected = {"modal": ("modal", "serverless"), "lb": ("runpod", "serverless"),
                "pod": ("runpod", "dedicated"), "resize": ("runpod", "dedicated"),
                "text": ("modal", "serverless")}
    check(expected[args.target] == (dep["driver"], build["Target"]["Mode"]), "wrong target")
    check(inv["digests"][art]["blueprint"] == args.blueprint, "wrong blueprint")
    if evidence is None:
        evidence = {}
    evidence.update(target=args.target, deployment=dep["id"], revision=dep["revision"], model=args.model, artifact=art,
                    digests=inv["digests"][art], weights=build["Blueprint"]["Weights"])
    evidence.update(run=args.run, region=build["Target"]["Region"],
                    gpu_requested=build["Target"]["GPU"], zero="unknown", recovery="unknown")
    if authorize_image is not None or args.zero_record:
        if authorize_image is not None:
            record = authorize_image(dict(evidence))
            deadline = time.monotonic() + 360
        else:
            with open(args.zero_record, encoding="utf8") as f:
                record = json.load(f)
        check(build["Target"]["Mode"] == "serverless"
              and record["deployment"] == dep["id"] and record["artifact"] == art and record["revision"] == dep["revision"]
              and record["running"] == record["starting"] == 0
              and 0 <= time.time() - record["observed_at"] <= 60, "invalid zero observation")
        evidence.update(zero="operator_verified", zero_at=record["observed_at"])
    if args.target == "text":
        evidence.update(issued_at=time.time())
        path = "/v1/chat/completions"
        body = {"model": args.model, "messages": [{"role": "user", "content": "List 50 prime numbers in order."}],
                "max_tokens": 128, "temperature": 0}
        start = time.monotonic()
        first, finish, chunks, done, usage = None, None, 0, False, None
        with request(path, body | {"stream": True, "stream_options": {"include_usage": True}}, "stream") as response:
            check("text/event-stream" in response.getheader("Content-Type", ""), "not SSE")
            for line in response:
                check(time.monotonic() < deadline, "stream timeout")
                if not line.startswith(b"data:"):
                    continue
                raw = line[5:].strip()
                if raw == b"[DONE]":
                    done = True
                    break
                event = json.loads(raw)
                usage = event.get("usage") or usage
                for choice in event.get("choices", []):
                    if choice.get("delta", {}).get("content"):
                        first = first or time.monotonic()
                        chunks += 1
                    if choice.get("finish_reason"):
                        finish = time.monotonic()
        check(usage and usage.get("completion_tokens", 0) > 0, "missing final usage")
        check(done and first and finish and finish - first > .02 and chunks > 1, "no measurable incremental delivery")
        evidence.update(completion_tokens=usage["completion_tokens"], first_content_ms=round((first-start)*1000), finish_ms=round((finish-start)*1000), chunks=chunks)
        result = request(path, body, "text")
        check(result["choices"][0]["message"]["content"], "empty response")
    else:
        body = dict(model=args.model, prompt="A mountain lake at sunrise", width=512, height=512, seed=42)
        task = request("/v1/images/generations", body, "sdxl")
        evidence.update(accepted_ms=round((time.monotonic()-start)*1000))
        check(re.fullmatch(r"[A-Za-z0-9_-]+", task["id"]), "invalid task ID")
        evidence.update(task=task["id"])
        if on_accept is not None:
            on_accept(dict(evidence))
        while True:
            time.sleep(2)
            view = request("/v1/tasks/" + task["id"])
            if view["status"] == "completed":
                break
            check(view["status"] in ("queued", "submitting", "in_progress"), "inference failed")
        evidence.update(completed_ms=round((time.monotonic()-start)*1000))
        path = view["result"]["image"]["url"]
        check(path.startswith("/v1/media/"), "media outside custody")
        png = request(path, media=True)
        side = 768 if args.target == "resize" else 512
        check_png(png, side)
        evidence.update(delivered_ms=round((time.monotonic()-start)*1000))
        evidence.update(png_sha256=hashlib.sha256(png).hexdigest(), width=side, height=side)
    end = active()
    check((end["id"], end["revision"], end["artifact_id"]) == (dep["id"], dep["revision"], art), "route changed during measurement")
    evidence.update(success=True)
    if authorize_image is None:
        print(json.dumps(evidence))


if __name__ == "__main__":
    if len(sys.argv) == 4 and sys.argv[1] == "--classify":
        with open(sys.argv[2], encoding="utf8") as sample, open(sys.argv[3], encoding="utf8") as platform:
            print(json.dumps({"recovery": classify(json.load(sample), json.load(platform))}))
        sys.exit(0)
    if os.environ.get("RELAYMUX_M92_LIVE") != "1":
        sys.exit("Live acceptance disabled. Separate paid approval required.")
    parser = argparse.ArgumentParser()
    parser.add_argument("--target", choices=["modal", "lb", "pod", "resize", "text"], required=True)
    parser.add_argument("--zero-record")
    parser.add_argument("--run", required=True)
    parser.add_argument("--model", required=True)
    parser.add_argument("--blueprint", required=True)
    parser.add_argument("--port", type=int, default=18979)
    parser.add_argument("--approved-isolated-test", action="store_true", required=True)
    evidence = {}
    try:
        probe(parser.parse_args(), evidence)
    except Exception as error:
        print(json.dumps(dict(evidence, success=False, error=type(error).__name__)))
        # Avoid displaying signed URLs, headers, account details or upstream response bodies.
        sys.exit("Probe failed (" + type(error).__name__ + "). Inspect the test gateway audit log.")
