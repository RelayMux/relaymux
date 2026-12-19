"""Opt-in customer-side acceptance probe for a preconfigured loopback test gateway.

Never creates resources, switches routes, reads provider credentials or follows redirects.
Each invocation requires an explicit target and idempotency token. Keep access keys in env.
"""
import argparse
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
    if event == "restored" and platform.get("mode") == "gpu":
        if platform.get("engine") == "engine_restart":
            return "restore_restart"
        request = sample.get("request")
        stages = platform.get("stages")
        if (platform.get("engine") != "engine_retained" or platform.get("snapshot") != "RESTORE"
                or platform.get("gpu") != "L4" or platform.get("new_container") is not True
                or not isinstance(stages, dict) or not {"revalidated", "engine_probe", "engine_retained", "generation"} <= stages.keys()
                or {"activated", "activation", "capture_ready", "engine_start", "engine_restart", "warmup",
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
