"""Explicit operator-only CPU preparation. Never create/delete a volume or request a GPU.

Stage in an existing isolated volume, then verify from a second worker.
Use --archive DIGEST for an archive. For a preinstalled runtime use --baked
on both passes and --image-runtime DIGEST on the second pass only.
Only that read-only pass can publish a short-lived receipt.
"""
import argparse
import datetime as dt
from decimal import Decimal
import http.client
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "internal/compute/workloads"))
from prepared import FILES, HEX, PORTABLE, load_portable_files, manifest, weights


class IncompatibleModalPython(ValueError):
    pass


def require(value):
    if not value:
        raise ValueError("unverified preparation")


def valid_id(value):
    return re.fullmatch("[a-zA-Z0-9_-]{3,80}", value or "")


def validate(a):
    # This isolated CLI has no gateway proxy context. Never silently fall back
    # to direct access on a proxy-required connection.
    require(os.getenv("RELAYMUX_PREPARE_EGRESS") == "direct")
    require(a.approved_isolated_test and a.direct and os.getenv("RELAYMUX_M92_LIVE") == "1")
    require(valid_id(a.connection) and valid_id(a.volume) and valid_id(a.registry))
    require(re.fullmatch(r"[a-z0-9][a-z0-9-]{5,35}", a.run))
    require(re.fullmatch(r"ghcr\.io/[a-z0-9-]+/[a-z0-9._-]+@sha256:[a-f0-9]{64}", a.image))
    if getattr(a, "baked", False):
        require((a.platform == "runpod" or a.engine == "comfyui" or a.engine in PORTABLE) and not a.archive and
                (not a.image_runtime or HEX.fullmatch(a.image_runtime)))
    else:
        require(not getattr(a, "image_runtime", ""))
    require(a.engine in FILES and (not a.archive or HEX.fullmatch(a.archive)))
    require(a.engine not in PORTABLE or getattr(a, "baked", False))
    require(a.directory.is_absolute() and a.directory.is_dir() and not a.directory.resolve().is_relative_to(ROOT))
    if a.platform == "runpod":
        require(a.region in ("US-IL-1", "EU-RO-1") and a.flavor and valid_id(a.flavor))
    else:
        require(a.platform == "modal" and not a.region and not a.flavor and len(a.volume) <= 63)
        # Modal serializes this local function for the prepared worker image.
        # Reject incompatible bytecode before claiming a run or touching its receipt.
        if sys.version_info[:2] != (3, 11):
            raise IncompatibleModalPython("Modal CPU preparation requires Python 3.11. No job submitted.")


def modal_stage(a):
    # Run in an operator process isolated from the gateway and the user's CLI profile.
    import modal
    require(modal.__version__ == "1.7.1")
    volume = modal.Volume.from_name(a.volume, create_if_missing=False)
    volume.hydrate()
    auth = modal.Secret.from_name(a.registry, required_keys=["REGISTRY_USERNAME", "REGISTRY_PASSWORD"])
    auth.hydrate()
    image = modal.Image.from_registry(a.image, secret=auth).entrypoint([])
    app = modal.App("rm-cpu-" + a.run)
    baked = getattr(a, "baked", False)
    digest = a.image_runtime if baked else a.archive
    readonly = bool(digest) or a.engine in PORTABLE

    @app.function(image=image, volumes={"/rm-volume": volume.read_only() if readonly else volume},
                  cpu=(1, 2), memory=(2048, 8192), max_containers=1, retries=0,
                  timeout=720, startup_timeout=120, serialized=True, include_source=False)
    def prepare(engine, digest):
        from pathlib import Path
        from prepared import stage_cpu
        result = stage_cpu(Path("/rm-volume"), engine, digest, baked=baked)
        if not readonly:
            volume.commit()
        return result

    with app.run(detach=False):
        return prepare.remote(a.engine, digest)


def request(host, path, token, method="GET", body=None, *, absent_ok=False):
    conn = http.client.HTTPSConnection(host, timeout=18)
    try:
        headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
        conn.request(method, path, json.dumps(body).encode() if body is not None else None, headers)
        r = conn.getresponse()
        if r.status == 404 and absent_ok:
            return None
        require(200 <= r.status < 300)
        data = r.read(2 << 20)
        return json.loads(data, parse_float=Decimal) if data else {}
    finally:
        conn.close()


def pod_stage(a):
    api_key = os.environ["RUNPOD_API_KEY"]
    require(len(api_key) >= 12)

    def api(path, *args, **kwargs):
        return request("api.runpod.io", "/v2/" + path, api_key, *args, **kwargs)

    name = "rm-cpu-" + a.run
    require(api("global-volumes/" + a.volume)["id"] == a.volume)
    require(api("registries/" + a.registry)["id"] == a.registry)
    items = api("pods")
    require(not items["pagination"]["hasNextPage"] and not items["pods"])
    cpus = api("catalog/cpus?include=AVAILABILITY&product=POD")["cpus"]
    cpu = next(v for v in cpus if v["id"] == a.flavor)
    require(cpu["vcpu"]["min"] <= 4 <= cpu["vcpu"]["max"] and cpu["maxContainerDiskGbPerVcpu"] * 4 >= 50)
    require(0 < cpu["price"]["securePerVcpu"] * 4 <= Decimal("0.40"))
    require(any(d["id"] == a.region and d["availability"] in {"LOW", "MEDIUM", "HIGH"}
                for d in cpu.get("dataCenters", [])))
    token = secrets.token_hex(32)
    stop = dt.datetime.now(dt.timezone.utc) + dt.timedelta(minutes=20)
    body = {"name": name, "cloud": "SECURE", "image": a.image, "registry": a.registry,
            "cpu": {"id": a.flavor, "vcpuCount": 4}, "disk": 50, "ports": ["8000/http"],
            "mounts": {"global": [{"volumeId": a.volume, "path": "/runpod-volume"}]},
            "restarts": {"policy": "NEVER"}, "dataCenterIds": [a.region],
            "stopAt": stop.strftime("%Y-%m-%dT%H:%M:%SZ"),
            "env": {"RM_ENGINE": a.engine, "RM_ARCHIVE": a.archive,
                    "RM_LAYOUT": "image" if getattr(a, "baked", False) else "archive",
                    "RM_IMAGE_RUNTIME": getattr(a, "image_runtime", ""),
                    "RM_CPU_TOKEN": token, "RM_CACHE_ROOT": "/runpod-volume"}}
    deadline = time.monotonic() + 900
    result = api("pods", "POST", body)
    pod = result["id"]
    require(re.fullmatch("[a-z0-9-]{3,56}", pod) and result["name"] == name)
    path = "pods/" + pod

    def owned():
        current = api(path, absent_ok=True)
        if current is not None:
            require(current["id"] == pod and current["name"] == name and current["image"] == a.image)
        return current

    try:
        while time.monotonic() < deadline:
            info = owned()
            require(info and info["status"] not in ("EXITED", "TERMINATED", "FAILED"))
            if info["status"] == "RUNNING":
                require(info["dataCenterId"] == a.region and not info.get("gpu")
                        and 0 < info["cost"] <= Decimal("0.40"))
                require(any(m["volumeId"] == a.volume and m["path"] == "/runpod-volume"
                            for m in info["mounts"]["global"]))
                try:
                    status = request(pod + "-8000.proxy.runpod.net", "/status", token)
                except (OSError, http.client.HTTPException, ValueError):
                    # Only the read-only readiness query can repeat. Never retry Pod creation.
                    status = {"state": "preparing"}
                if status.get("state") == "verified":
                    return status["result"]
                require(status.get("state") == "preparing")
            time.sleep(6)
        raise TimeoutError("CPU deadline")
    finally:
        if owned() is not None:
            api(path, "DELETE")
        for _ in range(16):
            current = owned()
            if current is None or current["status"] == "TERMINATED":
                break
            time.sleep(3)
        else:
            raise RuntimeError("CPU cleanup unconfirmed")


def execute(a):
    validate(a)
    key = a.connection + "-" + a.engine
    receipt = a.directory / (key + ".json")
    claim = a.directory / (key + ".running")
    history = a.directory / (a.run + ".claim")
    candidate = a.directory / (key + ".candidate")
    field = "image_runtime" if getattr(a, "baked", False) else "archive"
    previous = getattr(a, field)
    identity = os.environ["RUNPOD_API_KEY" if a.platform == "runpod" else "MODAL_TOKEN_ID"]
    require(identity)
    account = hashlib.sha256((a.connection + "\n" + identity).encode()).hexdigest()
    binding = dict(version=2, account=account, platform=a.platform, region=a.region or "auto", manifest=manifest(a.engine), connection_id=a.connection, volume=a.volume,
                   image=a.image, engine=a.engine)
    # A checksum from the volume itself is not authority to execute an archive.
    # Only a prior successful CPU build can supply this out-of-band digest.
    if previous:
        require(not candidate.is_symlink() and candidate.is_file())
        require(json.loads(candidate.read_bytes()) == {**binding, field: previous})
    # Fail closed on an interrupted job. Reconcile its deterministic name first.
    with history.open("x", encoding="utf8") as f:
        json.dump({"connection": a.connection, "volume": a.volume, "platform": a.platform,
                   "engine": a.engine, "image": a.image, "started": int(time.time())}, f)
    with claim.open("x", encoding="utf8") as f:
        f.write(a.run)
    receipt.unlink(missing_ok=True)
    start = time.monotonic()
    result = {"modal": modal_stage, "runpod": pod_stage}[a.platform](a)
    require(set(result) & {"archive", "image_runtime"} == {field})
    files = FILES[a.engine]
    expected = weights(a.engine)
    size = sum(v[1] for v in files.values())
    digest = result[field]
    require(result["manifest"] == binding["manifest"])
    require(HEX.fullmatch(digest) and result["engine"] == a.engine and result["weights"] == expected)
    require(result["weight_bytes"] == size and 0 <= result["downloaded"] <= size)
    require(time.monotonic() - start <= 900)
    if not previous:
        data = {**binding, field: digest}
        destination = candidate
    else:
        require(previous == digest and result["downloaded"] == 0)
        destination = receipt
        data = dict({**binding, field: digest}, weights=expected, weight_bytes=size, verified_at=int(time.time()))
    with tempfile.NamedTemporaryFile(dir=a.directory, mode="w", delete=False) as f:
        json.dump(data, f)
    os.replace(f.name, destination)
    claim.unlink()
    print(json.dumps(dict({field: digest}, verified=bool(previous), weight_bytes=size,
                          downloaded=result["downloaded"], seconds=int(time.monotonic() - start))))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--approved-isolated-test", action="store_true", required=True)
    parser.add_argument("--direct", action="store_true", required=True)
    for key in ("platform", "run", "connection", "volume", "registry", "image", "engine"):
        parser.add_argument("--" + key, required=True)
    parser.add_argument("--directory", type=Path, required=True)
    parser.add_argument("--region")
    parser.add_argument("--flavor")
    parser.add_argument("--baked", action="store_true")
    parser.add_argument("--image-runtime", default="")
    parser.add_argument("--archive", default="")
    parser.add_argument("--portable-files", type=Path)
    a = parser.parse_args()
    if a.portable_files:
        load_portable_files(a.portable_files)
    with tempfile.TemporaryDirectory() as home:
        if a.platform == "modal":
            require(os.getenv("MODAL_TOKEN_ID") and os.getenv("MODAL_TOKEN_SECRET"))
        os.environ.update(HOME=home, USERPROFILE=home, MODAL_CONFIG_PATH=str(Path(home) / "modal.toml"))
        execute(a)


if __name__ == "__main__":
    try:
        main()
    except IncompatibleModalPython as exc:
        sys.exit(str(exc))
    except Exception as exc:
        sys.exit("CPU preparation failed (" + type(exc).__name__ + "). Reconcile rm-cpu-<run> and billing before retry.")
