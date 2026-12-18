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


def probe(args):
    key = os.environ["RELAYMUX_A_KEY"]
    session = os.environ["RELAYMUX_A_SESSION"]
    deadline = time.monotonic() + 540
    check(key and session and re.fullmatch(r"[a-z0-9-]{1,64}", args.run), "missing test identity")

    def request(path, body=None, action="", admin=False, media=False):
        check(time.monotonic() < deadline, "deadline")
        conn = http.client.HTTPConnection("127.0.0.1", args.port, timeout=min(120, deadline - time.monotonic()))
        headers = {} if media else {"Authorization": "Bearer " + key}
        if admin:
            headers = {"Cookie": "relaymux_session=" + session}
        if body is not None:
            headers["Content-Type"] = "application/json"
            headers["Idempotency-Key"] = args.run + "-" + args.target + "-" + action
        conn.request("GET" if body is None else "POST", path, None if body is None else json.dumps(body), headers)
        response = conn.getresponse()
        check(response.status in (200, 202), "unexpected HTTP status")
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
    evidence = dict(target=args.target, deployment=dep["id"], model=args.model, artifact=art,
                    digests=inv["digests"][art], weights=build["Blueprint"]["Weights"])
    if args.target == "text":
        path = "/v1/chat/completions"
        body = {"model": args.model, "messages": [{"role": "user", "content": "List 50 prime numbers in order."}],
                "max_tokens": 128, "temperature": 0}
        result = request(path, body, "text")
        check(result["choices"][0]["message"]["content"], "empty response")
        start = time.monotonic()
        first, finish, chunks, done = None, None, 0, False
        with request(path, body | {"stream": True}, "stream") as response:
            check("text/event-stream" in response.getheader("Content-Type", ""), "not SSE")
            for line in response:
                check(time.monotonic() < deadline, "stream timeout")
                if not line.startswith(b"data:"):
                    continue
                raw = line[5:].strip()
                if raw == b"[DONE]":
                    done = True
                    break
                for choice in json.loads(raw).get("choices", []):
                    if choice.get("delta", {}).get("content"):
                        first = first or time.monotonic()
                        chunks += 1
                    if choice.get("finish_reason"):
                        finish = time.monotonic()
        check(done and first and finish and finish - first > .02 and chunks > 1, "no measurable incremental delivery")
        evidence.update(first_content_ms=round((first-start)*1000), finish_ms=round((finish-start)*1000), chunks=chunks)
    else:
        body = dict(model=args.model, prompt="A mountain lake at sunrise", width=512, height=512, seed=42)
        task = request("/v1/images/generations", body, "sdxl")
        check(re.fullmatch(r"[A-Za-z0-9_-]+", task["id"]), "invalid task ID")
        while True:
            time.sleep(2)
            view = request("/v1/tasks/" + task["id"])
            if view["status"] == "completed":
                break
            check(view["status"] in ("queued", "submitting", "in_progress"), "inference failed")
        path = view["result"]["image"]["url"]
        check(path.startswith("/v1/media/"), "media outside custody")
        png = request(path, media=True)
        side = 768 if args.target == "resize" else 512
        check_png(png, side)
        evidence.update(task=task["id"], png_sha256=hashlib.sha256(png).hexdigest(), width=side, height=side)
    check(active()["id"] == dep["id"], "route changed during measurement")
    print(json.dumps(evidence))


if __name__ == "__main__":
    if os.environ.get("RELAYMUX_M92_LIVE") != "1":
        sys.exit("Live acceptance disabled. Separate paid approval required.")
    parser = argparse.ArgumentParser()
    parser.add_argument("--target", choices=["modal", "lb", "pod", "resize", "text"], required=True)
    parser.add_argument("--run", required=True)
    parser.add_argument("--model", required=True)
    parser.add_argument("--blueprint", required=True)
    parser.add_argument("--port", type=int, default=18979)
    parser.add_argument("--approved-isolated-test", action="store_true", required=True)
    try:
        probe(parser.parse_args())
    except Exception as error:
        # Avoid displaying signed URLs, headers, account details or upstream response bodies.
        sys.exit("Probe failed (" + type(error).__name__ + "). Inspect the test gateway audit log.")
