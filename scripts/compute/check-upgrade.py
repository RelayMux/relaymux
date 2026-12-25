"""Exercise signed Docker updates on disposable local resources, with no cloud access."""

import argparse
import os
from pathlib import Path
import subprocess
import tempfile
import uuid


ROOT = Path(__file__).resolve().parents[2]
PREFIX = "rmt2" + uuid.uuid4().hex[:12]
STATE = PREFIX + "_state"
TAGS = ("worker", "compute", "base", "updater", "startfail", "wrongversion")


def docker(*args, check=True, timeout=120):
    result = subprocess.run(["docker", *args], cwd=ROOT, capture_output=True, text=True, timeout=timeout)
    if check and result.returncode:
        raise RuntimeError(f"Docker {args[0]} exited with status {result.returncode}\n{result.stdout}\n{result.stderr}")
    return result.stdout.strip()


def owned_containers():
    return docker("ps", "-aq", "--filter", f"name=^{PREFIX}").split()


def owned_volumes():
    return [v for v in docker("volume", "ls", "-q").splitlines() if v.startswith(PREFIX)]


def cleanup():
    containers = owned_containers()
    if containers:
        docker("rm", "-fv", *containers)
    volumes = owned_volumes()
    if volumes:
        docker("volume", "rm", *volumes)
    for tag in TAGS:
        docker("image", "rm", f"{PREFIX}:{tag}", check=False)
    residue = docker("image", "ls", "-q", "--filter", f"reference={PREFIX}:*")
    if owned_containers() or owned_volumes() or residue:
        raise RuntimeError("Docker upgrade fixture left resources behind")


def fixture_images(args):
    for tag in ("compute", "base", "updater"):
        docker("tag", getattr(args, tag), f"{PREFIX}:{tag}")
    with tempfile.TemporaryDirectory(prefix="relaymux-upgrade-") as td:
        root = Path(td)
        arch = docker("info", "--format", "{{.Architecture}}")
        goarch = {"x86_64": "amd64", "aarch64": "arm64"}.get(arch)
        if goarch is None:
            raise RuntimeError("unsupported fixture Docker architecture")
        env = dict(os.environ, GOOS="linux", GOARCH=goarch, CGO_ENABLED="0")
        subprocess.run(["go", "test", "-c", "-o", str(root / "updater.test"), "./cmd/updater"],
                       env=env, cwd=ROOT, check=True, timeout=120)
        dockerfile = root / "Dockerfile"
        dockerfile.write_text(f"FROM {PREFIX}:updater AS service\nFROM {PREFIX}:updater\n"
                              "COPY --from=service /usr/local/bin/relaymux-updater /release-updater\n"
                              "COPY updater.test /usr/local/bin/relaymux-updater\nENV RELAYMUX_T2_FIXTURE=1\n",
                              encoding="utf-8")
        docker("build", "-q", "-t", f"{PREFIX}:worker", td)
        (root / "task_launcher.py").write_text("raise SystemExit(1)\n", encoding="utf-8")
        dockerfile.write_text(f"FROM {PREFIX}:compute\nCOPY task_launcher.py /opt/relaymux/tasks/task_launcher.py\n",
                              encoding="utf-8")
        docker("build", "-q", "-t", f"{PREFIX}:startfail", td)
        (root / "release-version").write_text("2.19.1\n", encoding="utf-8")
        dockerfile.write_text(f"FROM {PREFIX}:compute\nCOPY release-version /opt/relaymux/tasks/release-version\n",
                              encoding="utf-8")
        docker("build", "-q", "-t", f"{PREFIX}:wrongversion", td)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compute", required=True, help="local runtime-compute image built with VERSION=2.19.0")
    parser.add_argument("--base", required=True, help="local runtime image built with VERSION=2.19.0")
    parser.add_argument("--updater", required=True, help="local updater image")
    args = parser.parse_args()
    try:
        docker("image", "inspect", "--format", "{{.Id}}", "ghcr.io/relaymux/relaymux:0.2.0-compute")
        fixture_images(args)
        docker("volume", "create", STATE)
        result = docker("run", "--rm", "--name", PREFIX, "--network", "none", "--read-only",
                        "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                        "-v", "/var/run/docker.sock:/var/run/docker.sock:ro", "-v", f"{STATE}:/state",
                        "-e", f"RELAYMUX_T2_PREFIX={PREFIX}", f"{PREFIX}:worker",
                        "-test.v", "-test.run=^TestDockerUpgradeIntegration$", timeout=360)
        print(result)
        pin = docker("run", "--rm", "--name", PREFIX + "-pin", "--network", "none", "--tmpfs", "/data", "--user", "0:0",
                     "-v", f"{STATE}:/state:ro", "--entrypoint", "cat", args.compute, "/state/fixture-compute-pin.yml")
        with tempfile.TemporaryDirectory(prefix="relaymux-compose-pin-") as td:
            override = Path(td) / "gateway-image.yml"
            override.write_text(pin + "\n", encoding="utf-8")
            services = docker("compose", "-p", PREFIX, "-f", "deploy/docker-compose.prod.yml", "-f", str(override),
                              "--profile", "updater", "config", "--services").splitlines()
            if not {"relaymux", "compute-launcher", "updater"}.issubset(services):
                raise AssertionError("the committed pin does not recreate the launcher group")
    finally:
        cleanup()
    print("Docker integration resources verified clean.")


if __name__ == "__main__":
    main()
