#!/usr/bin/env python3
"""
RelayMux versioned allowlisted Modal CLI Runner (Mod 9 compute).

Security invariants:
- Pure Python 3 stdlib; reads single JSON request from stdin (zero plaintext request files on disk).
- Strict action allowlist: verify_connection, deploy, inspect, stop (no arbitrary code or shell).
- Fixed argv execution (shell=False) against an explicit modal CLI binary path.
- Ephemeral per-job HOME/TMPDIR cleaned up in finally (never shares host ~/.modal.toml).
- Trusted artifact integrity: deploy only executes a file inside artifact_dir matching expected_sha256.
- Independent Fail-Closed proxy enforcement: proxy_required without a reachable valid http/socks5/socks5h
  proxy aborts before spawning modal, guaranteeing zero direct bytes to any remote endpoint.
- Per-account anti-correlation: every modal process sees the account's synthetic hostname (UTS namespace
  as root, MODAL_OVERRIDE_HEADERS otherwise), neutral temp paths, and namespaced remote resource names.
"""

from __future__ import annotations

import base64
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets as pysecrets
import shutil
import socket
import ssl
import struct
import subprocess
import sys
import tempfile
from typing import Any
from urllib.parse import quote, unquote, urlsplit

RUNNER_VERSION = "1.3.0"
ALLOWED_ACTIONS = frozenset({"verify_connection", "deploy", "inspect", "stop"})
ALLOWED_PROXY_SCHEMES = frozenset({"http", "socks5", "socks5h"})
APP_NAME_RE = re.compile(r"^[a-z0-9][a-z0-9-]{1,62}$")
SECRET_NAME_RE = re.compile(r"^[a-zA-Z0-9][a-zA-Z0-9._-]{1,62}$")
SHA256_RE = re.compile(r"^[0-9a-f]{64}$")
HOSTNAME_RE = re.compile(r"^[a-z0-9][a-z0-9-]{2,62}$")
DEFAULT_EGRESS_IP_PROBE_URL = "https://api.ipify.org"
MODAL_URL_RE = re.compile(r"https://[a-z0-9-]+--[a-z0-9-]+(?:\.[a-z0-9-]+)*\.modal\.run", re.IGNORECASE)
MODAL_ENDPOINT_LOG_RE = re.compile(r"(?:https?://)?(?:[a-z0-9-]+\.)*modal\.run\b", re.IGNORECASE)
GENERIC_SECRET_RE = re.compile(r"\b(?:ak|as|wk|ws|sk|hf)[-_][A-Za-z0-9._-]{6,}\b")
PROXY_CRED_RE = re.compile(r"\b((?:https?|socks5h?)://)([^/\s:@\"'<>]+(?::[^/\s@\"'<>]*)?)@", re.IGNORECASE)
RESERVED_ENV = frozenset({
    "PATH", "HOME", "TMPDIR", "TEMP", "TMP", "XDG_CONFIG_HOME", "XDG_CACHE_HOME",
    "LD_PRELOAD", "PYTHONPATH", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY",
    "MODAL_TOKEN_ID", "MODAL_TOKEN_SECRET", "MODAL_DISABLE_API_PROXY", "MODAL_OVERRIDE_HEADERS",
    "HF_TOKEN", "HUGGING_FACE_HUB_TOKEN",
})


class UnconfirmedMutation(RuntimeError):
    """A cloud action may have taken effect and must be observed before retry."""


def scrub(text: str, secrets: list[str]) -> str:
    out = text or ""
    for sec in secrets:
        if sec and len(sec) >= 4:
            out = out.replace(sec, "[redacted]")
            enc = quote(sec, safe="")
            if enc != sec and len(enc) >= 4:
                out = out.replace(enc, "[redacted]")
    out = PROXY_CRED_RE.sub(r"\1[redacted]@", out)
    out = GENERIC_SECRET_RE.sub("[redacted]", out)
    out = re.sub(r"\x1b\[[0-9;]*[a-zA-Z]", "", out)
    return out


def normalize_proxy(raw_url: str) -> dict[str, Any]:
    raw = str(raw_url or "").strip()
    if not raw or any(ch in raw for ch in ("\r", "\n", "\x00")):
        raise ValueError("invalid or empty proxy_url")
    parsed = urlsplit(raw)
    raw_scheme = (parsed.scheme or "").lower()
    if raw_scheme == "https":
        raise ValueError("Modal CLI does not support https:// proxy scheme; use http:// or socks5h://")
    if raw_scheme not in ALLOWED_PROXY_SCHEMES:
        raise ValueError(f"unsupported proxy scheme '{raw_scheme or 'empty'}' (allowed: http, socks5, socks5h)")
    scheme = "socks5h" if raw_scheme == "socks5" else raw_scheme
    host = (parsed.hostname or "").strip().strip("[]")
    if not host:
        raise ValueError("proxy_url missing hostname")
    port = parsed.port if parsed.port is not None else (80 if scheme == "http" else 1080)
    if not (1 <= int(port) <= 65535):
        raise ValueError(f"proxy port out of range: {port}")
    username = unquote(parsed.username) if parsed.username is not None else ""
    password = unquote(parsed.password) if parsed.password is not None else ""
    has_auth = bool(username or password)
    host_fmt = f"[{host}]" if ":" in host else host
    cred = f"{quote(username, safe='')}:{quote(password, safe='')}@" if (has_auth and password) else (f"{quote(username, safe='')}@" if has_auth else "")
    normalized = f"{scheme}://{cred}{host_fmt}:{port}"
    masked = f"{scheme}://{'[redacted]@' if has_auth else ''}{host_fmt}:{port}"
    auth_header = f"Basic {base64.b64encode(f'{username}:{password}'.encode('utf-8')).decode('ascii')}" if (has_auth and scheme == "http") else ""
    secrets = [s for s in (raw, normalized, password, auth_header, username if has_auth and len(username) >= 6 else "") if s]
    return {
        "scheme": scheme, "host": host, "port": int(port),
        "username": username, "password": password, "has_auth": has_auth,
        "auth_header": auth_header, "normalized_url": normalized, "masked_url": masked,
        "secrets": secrets,
    }


def _recv_exact(sock: socket.socket, n: int) -> bytes:
    buf = bytearray()
    while len(buf) < n:
        chunk = sock.recv(n - len(buf))
        if not chunk:
            raise ConnectionError("proxy closed connection during handshake")
        buf.extend(chunk)
    return bytes(buf)


def open_proxy_tunnel(proxy: dict[str, Any], target_host: str, target_port: int, timeout_sec: float = 5.0) -> socket.socket:
    """Connects strictly to the proxy endpoint and returns an established tunnel to the target."""
    sock = socket.create_connection((proxy["host"], proxy["port"]), timeout=timeout_sec)
    try:
        sock.settimeout(timeout_sec)
        if proxy["scheme"] == "socks5h":
            sock.sendall(b"\x05\x02\x00\x02" if proxy["has_auth"] else b"\x05\x01\x00")
            ver, method = _recv_exact(sock, 2)
            if ver != 5:
                raise RuntimeError("invalid SOCKS5h proxy response")
            if method == 2:
                u_b, p_b = proxy["username"].encode("utf-8"), proxy["password"].encode("utf-8")
                sock.sendall(b"\x01" + bytes([len(u_b)]) + u_b + bytes([len(p_b)]) + p_b)
                _, st = _recv_exact(sock, 2)
                if st != 0:
                    raise RuntimeError("SOCKS5h proxy authentication failed")
            elif method != 0:
                raise RuntimeError("SOCKS5h proxy rejected auth method")
            clean_host = target_host.strip("[]")
            try:
                ip_obj = ipaddress.ip_address(clean_host)
                addr_part = (b"\x01" if ip_obj.version == 4 else b"\x04") + ip_obj.packed
            except ValueError:
                hb = clean_host.encode("utf-8")
                addr_part = b"\x03" + bytes([len(hb)]) + hb
            sock.sendall(b"\x05\x01\x00" + addr_part + struct.pack("!H", int(target_port)))
            rep = _recv_exact(sock, 4)
            if rep[0] != 5 or rep[1] != 0:
                raise RuntimeError(f"SOCKS5h CONNECT rejected (0x{rep[1]:02x})")
        else:
            host_fmt = f"[{target_host}]" if ":" in target_host else target_host
            auth_line = f"Proxy-Authorization: {proxy['auth_header']}\r\n" if proxy["auth_header"] else ""
            req = f"CONNECT {host_fmt}:{target_port} HTTP/1.1\r\nHost: {host_fmt}:{target_port}\r\n{auth_line}Proxy-Connection: close\r\n\r\n"
            sock.sendall(req.encode("latin1"))
            head = sock.recv(4096).decode("latin1", errors="replace")
            status_line = head.split("\r\n", 1)[0]
            if not re.match(r"^HTTP/\d\.\d\s+200\b", status_line):
                raise RuntimeError(f"HTTP proxy rejected CONNECT ({status_line or 'empty'})")
        return sock
    except BaseException:
        sock.close()
        raise


def verify_proxy_fail_closed(proxy: dict[str, Any], target_host: str, target_port: int, timeout_sec: float = 5.0) -> None:
    """Verifies the tunnel handshake before spawning modal."""
    open_proxy_tunnel(proxy, target_host, target_port, timeout_sec).close()


def probe_egress_ip(proxy: dict[str, Any] | None, url: str, timeout_sec: float = 8.0) -> str:
    """Reads the public egress IP through the bound proxy; with a proxy there is no direct fallback."""
    parts = urlsplit(url)
    scheme = (parts.scheme or "").lower()
    host = parts.hostname or ""
    if scheme not in ("http", "https") or not host:
        raise ValueError("invalid egress_ip_probe_url")
    port = parts.port or (443 if scheme == "https" else 80)
    if proxy:
        sock = open_proxy_tunnel(proxy, host, port, timeout_sec)
    else:
        sock = socket.create_connection((host, port), timeout=timeout_sec)
    try:
        sock.settimeout(timeout_sec)
        if scheme == "https":
            sock = ssl.create_default_context().wrap_socket(sock, server_hostname=host)
        path = (parts.path or "/") + (f"?{parts.query}" if parts.query else "")
        sock.sendall(f"GET {path} HTTP/1.1\r\nHost: {host}\r\nUser-Agent: curl/8.5.0\r\nAccept: */*\r\nConnection: close\r\n\r\n".encode("latin1"))
        buf = bytearray()
        while len(buf) < 65536:
            chunk = sock.recv(4096)
            if not chunk:
                break
            buf.extend(chunk)
    finally:
        sock.close()
    head, _, body = bytes(buf).partition(b"\r\n\r\n")
    if not re.match(rb"^HTTP/\d(?:\.\d)?\s+200\b", head):
        raise RuntimeError("egress IP probe returned a non-200 status")
    return str(ipaddress.ip_address(body.decode("ascii", errors="replace").strip()))


def real_host_tokens() -> set[str]:
    name = (socket.gethostname() or "").strip().lower()
    return {name, name.split(".", 1)[0]} - {""}


def resolve_synthetic_hostname(raw: str) -> str:
    host = str(raw or "").strip().lower()
    if not host:
        host = "node-" + pysecrets.token_hex(3)
    if not HOSTNAME_RE.fullmatch(host) or host in real_host_tokens():
        raise ValueError("synthetic_hostname is invalid or equals the real host name")
    return host


def uts_unshare_bin() -> str | None:
    if not sys.platform.startswith("linux") or not hasattr(os, "geteuid") or os.geteuid() != 0:
        return None
    return shutil.which("unshare")


def wrap_modal_argv(argv: list[str], env: dict[str, str], synthetic_hostname: str) -> tuple[list[str], dict[str, str], str]:
    """Hides the real host name behind the account's synthetic `x-modal-node` identity."""
    unshare = uts_unshare_bin()
    if unshare:
        script = 'hostname "$1" && shift && exec "$@"'
        return [unshare, "--uts", "--", "sh", "-c", script, "_", synthetic_hostname, *argv], env, "uts_unshare"
    wrapped = dict(env)
    headers: dict[str, str] = {}
    try:
        parsed = json.loads(wrapped.get("MODAL_OVERRIDE_HEADERS") or "{}")
        if isinstance(parsed, dict):
            headers.update({str(k): str(v) for k, v in parsed.items()})
    except ValueError:
        pass
    headers["x-modal-node"] = synthetic_hostname
    wrapped["MODAL_OVERRIDE_HEADERS"] = json.dumps(headers, separators=(",", ":"))
    return list(argv), wrapped, "override_headers"


class ModalCLI:
    """Runs every modal subprocess under the same isolated environment and host identity."""

    def __init__(self, exe: str, env: dict[str, str], synthetic_hostname: str) -> None:
        self.exe, self.env, self.host = exe, env, synthetic_hostname
        self.mode = wrap_modal_argv([], env, synthetic_hostname)[2]

    def run(self, args: list[str], timeout: int, env: dict[str, str] | None = None, text: bool = True) -> subprocess.CompletedProcess:
        argv, cmd_env, _ = wrap_modal_argv([self.exe, *args], env if env is not None else self.env, self.host)
        kwargs: dict[str, Any] = {"encoding": "utf-8", "errors": "replace"} if text else {}
        return subprocess.run(argv, shell=False, env=cmd_env, capture_output=True, text=text, timeout=timeout, **kwargs)


def build_env(modal_bin: Path, token_id: str, token_secret: str, home_dir: Path, proxy: dict[str, Any] | None, extra: dict[str, str] | None) -> dict[str, str]:
    tmp_dir = home_dir / "tmp"
    tmp_dir.mkdir(parents=True, exist_ok=True)
    path_sep = os.pathsep
    base_path = os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin")
    env = {
        "PATH": f"{modal_bin.parent}{path_sep}{base_path}",
        "HOME": str(home_dir),
        "USERPROFILE": str(home_dir),
        "TMPDIR": str(tmp_dir),
        "TEMP": str(tmp_dir),
        "TMP": str(tmp_dir),
        "XDG_CONFIG_HOME": str(home_dir / ".config"),
        "XDG_CACHE_HOME": str(home_dir / ".cache"),
        "PYTHONUNBUFFERED": "1",
        "PYTHONUTF8": "1",
        "PYTHONIOENCODING": "utf-8",
        "NO_COLOR": "1",
        "TERM": "dumb",
        "COLUMNS": "500",
        "MODAL_TOKEN_ID": token_id,
        "MODAL_TOKEN_SECRET": token_secret,
    }
    if os.name == "nt":
        for win_key in ("SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT"):
            if os.environ.get(win_key):
                env[win_key] = os.environ[win_key]
    if proxy:
        url = proxy["normalized_url"]
        env["HTTPS_PROXY"] = url
        env["HTTP_PROXY"] = url
        env["ALL_PROXY"] = url
        env["NO_PROXY"] = ""
    else:
        env["NO_PROXY"] = "*"
        env["no_proxy"] = "*"
    if isinstance(extra, dict):
        for k, v in extra.items():
            key = str(k or "").strip()
            if re.match(r"^[A-Z0-9_]{2,64}$", key) and key not in RESERVED_ENV:
                env[key] = str(v)
    return env


def run_cmd(cli: ModalCLI, args: list[str], timeout_sec: int, secrets: list[str], logs: list[str], env: dict[str, str] | None = None) -> tuple[int, str]:
    proc = cli.run(args, timeout_sec, env)
    combined = ((proc.stdout or "") + ("\n" + proc.stderr if proc.stderr else "")).strip()
    cleaned = scrub(combined, secrets)
    if cleaned:
        logs.append(cleaned)
    return proc.returncode, cleaned


def resolve_trusted_artifact(artifact_dir_raw: str, artifact_file_raw: str, expected_sha: str) -> Path:
    if not artifact_dir_raw or not artifact_file_raw:
        raise ValueError("artifact_dir and artifact_file are required")
    sha = str(expected_sha or "").strip().lower()
    if not SHA256_RE.match(sha):
        raise ValueError("expected_sha256 must be a 64-char hex digest")
    root = Path(artifact_dir_raw).resolve()
    candidate = (root / artifact_file_raw).resolve()
    if not candidate.is_relative_to(root) or not candidate.is_file():
        raise ValueError("artifact file is outside trusted artifact_dir or missing")
    actual = hashlib.sha256(candidate.read_bytes()).hexdigest()
    if actual != sha:
        raise ValueError(f"artifact sha256 mismatch (got {actual[:12]}..., want {sha[:12]}...)")
    return candidate


def verify_reference(cli: ModalCLI, name: str, kind: str) -> bool:
    if not name:
        return False
    if kind not in ("secret", "volume") or not SECRET_NAME_RE.fullmatch(name):
        raise ValueError("invalid private resource name")
    # Do not include the account's secret inventory in returned logs.
    inventory = cli.run([kind, "list", "--json"], 30, text=False)
    if inventory.returncode != 0:
        raise RuntimeError(f"{kind} lookup failed")
    rows = json.loads(inventory.stdout)
    if not isinstance(rows, list) or not any(
            isinstance(row, dict) and row.get("Name", row.get("name")) == name for row in rows):
        raise ValueError(f"private {kind} unavailable")
    return True


def resolve_resource_names(req: dict[str, Any], app_name: str) -> dict[str, str]:
    """Validates gateway-derived remote names; an empty namespace keeps the pre-M16 legacy names."""
    ns = str(req.get("namespace") or "").strip()
    names = {
        "secret_name": str(req.get("secret_name") or f"rm-auth-{app_name}"[:62]).strip(),
        "volume_name": str(req.get("volume_name") or "relaymux-shared-models").strip(),
        "flashvsr_app_name": str(req.get("flashvsr_app_name") or "rm-flashvsr-video").strip(),
        "proxy_token_name": str(req.get("proxy_token_name") or f"{app_name}-edge"[:60]).strip(),
    }
    for key, value in names.items():
        if not SECRET_NAME_RE.fullmatch(value):
            raise ValueError(f"invalid {key}")
    if ns:
        if not HOSTNAME_RE.fullmatch(ns) or app_name.startswith("rm-") or "relaymux" in app_name:
            raise ValueError("namespaced deployment carries a shared cross-account name")
        for key, value in names.items():
            if not value.startswith(ns + "-") or "relaymux" in value:
                raise ValueError(f"{key} is outside the account namespace")
    return names


def execute(req: dict[str, Any]) -> dict[str, Any]:
    action = str(req.get("action") or "").strip()
    if action not in ALLOWED_ACTIONS:
        raise ValueError(f"action '{action}' is not in runner allowlist")

    modal_bin = Path(str(req.get("modal_bin") or os.environ.get("RELAYMUX_COMPUTE_MODAL_BIN") or "modal"))
    token_id = str(req.get("modal_token_id") or "").strip()
    token_secret = str(req.get("modal_token_secret") or "").strip()
    hf_token = str(req.get("hf_token") or "").strip()
    raw_proxy = str(req.get("proxy_url") or "").strip()
    egress_mode = str(req.get("egress_mode") or "direct").strip().lower()
    if egress_mode not in ("direct", "proxy_required"):
        raise ValueError(f"invalid egress_mode: {egress_mode}")
    if not token_id or not token_secret:
        raise ValueError("modal_token_id and modal_token_secret are required")

    secrets = [s for s in (token_id, token_secret, hf_token, raw_proxy) if s]
    logs: list[str] = []

    proxy_info: dict[str, Any] | None = None
    if egress_mode == "proxy_required":
        if not raw_proxy:
            raise RuntimeError("proxy_required mode has no proxy_url; direct connection blocked")
        proxy_info = normalize_proxy(raw_proxy)
        secrets.extend(proxy_info["secrets"])
        probe_host = str(req.get("proxy_probe_host") or "api.modal.com").strip()
        probe_port = int(req.get("proxy_probe_port") or 443)
        verify_proxy_fail_closed(proxy_info, probe_host, probe_port, timeout_sec=5.0)
        logs.append(f"[runner {RUNNER_VERSION}] verified fail-closed proxy {proxy_info['masked_url']}")
    elif raw_proxy:
        proxy_info = normalize_proxy(raw_proxy)
        secrets.extend(proxy_info["secrets"])

    # Resolve modal binary only after fail-closed proxy checks succeed.
    modal_exec = str(modal_bin)
    if not modal_bin.is_file():
        found = shutil.which(modal_exec)
        if not found:
            raise RuntimeError(f"modal CLI binary not found: {modal_exec}")
        modal_bin = Path(found)
        modal_exec = found

    job_home = Path(tempfile.mkdtemp(prefix="py_"))
    try:
        (job_home / ".config").mkdir(parents=True, exist_ok=True)
        (job_home / ".cache").mkdir(parents=True, exist_ok=True)
        deploy_env = req.get("deploy_env") if isinstance(req.get("deploy_env"), dict) else None
        env = build_env(modal_bin, token_id, token_secret, job_home, proxy_info, deploy_env)
        cli = ModalCLI(modal_exec, env, resolve_synthetic_hostname(req.get("synthetic_hostname", "")))

        if action in ("verify_connection", "inspect"):
            rc, out = run_cmd(cli, ["app", "list", "--json"], 30, secrets, logs)
            if rc != 0:
                raise RuntimeError(f"modal app list failed (rc={rc}): {out[-300:]}")
            items = json.loads(out)
            if not isinstance(items, list) or not all(isinstance(row, dict) for row in items):
                raise ValueError("invalid Modal app list")
            if action == "verify_connection":
                verified = verify_reference(cli, req.get("registry_secret", ""), "secret")
                volume = verify_reference(cli, req.get("prepared_volume", ""), "volume")
                egress_ip, egress_err = "", ""
                try:
                    egress_ip = probe_egress_ip(proxy_info, str(req.get("egress_ip_probe_url") or DEFAULT_EGRESS_IP_PROBE_URL))
                except Exception as exc:
                    egress_err = scrub(f"{type(exc).__name__}: {exc}", secrets)[:200]
                return {"ok": True, "runner_version": RUNNER_VERSION, "app_count": len(items),
                        "volume_verified": volume, "registry_verified": verified, "egress_ip": egress_ip,
                        "egress_ip_error": egress_err, "host_isolation": cli.mode, "logs": "\n".join(logs)}

        app_name = str(req.get("app_name") or "").strip()
        if not APP_NAME_RE.fullmatch(app_name):
            raise ValueError("invalid modal app_name")

        if action == "inspect":
            matches = []
            for item in items:
                name = item.get("description") or item.get("Description") or item.get("name")
                if name is None:
                    raise ValueError("missing Modal app description")
                if str(name).strip() != app_name:
                    continue
                raw = str(item.get("state") or item.get("State") or "").strip().lower()
                remote_id = str(item.get("app_id") or item.get("App ID") or app_name)
                tasks = int(item.get("tasks", item.get("Tasks", 0)))
                state = "unknown"
                if raw in ("deployed", "running"):
                    state = "running"
                elif raw == "stopped" and tasks == 0:
                    state = "stopped"
                created = str(item.get("created_at") or item.get("Created at") or "")
                matches.append((state != "stopped", created, state, remote_id))
            # CPU prewarming leaves a stopped App with the same description.
            # Prefer a still-live or transitioning App over any stopped history.
            _, _, state, remote_id = max(matches, default=(False, "", "not_found", ""))
            return {"ok": True, "state": state, "remote_app_id": remote_id, "logs": "\n".join(logs)}

        if action == "stop":
            rc, out = run_cmd(cli, ["app", "stop", "--yes", app_name], 60, secrets, logs)
            if rc != 0:
                raise RuntimeError(f"modal app stop failed (rc={rc}): {out[-300:]}")
            return {"ok": True, "stopped": True, "remote_app_id": app_name, "logs": "\n".join(logs)}

        # action == "deploy"
        artifact_path = resolve_trusted_artifact(
            str(req.get("artifact_dir") or ""),
            str(req.get("artifact_file") or ""),
            str(req.get("expected_sha256") or ""),
        )
        names = resolve_resource_names(req, app_name)
        secret_name = names["secret_name"]

        # Issue or reuse Modal proxy-auth bearer token (wk.ws) for edge-enforced inference auth.
        inference_bearer = str(req.get("inference_bearer") or "").strip()
        if not inference_bearer:
            proc = cli.run(["workspace", "proxy-tokens", "create", "--name", names["proxy_token_name"], "--json"], 25)
            if proc.returncode:
                raise RuntimeError(f"Modal proxy token creation failed (rc={proc.returncode})")
            token = json.loads(proc.stdout)
            inference_bearer = f"{token.get('Modal-Key', '')}.{token.get('Modal-Secret', '')}"
        if not re.fullmatch(r"wk-[A-Za-z0-9_-]+\.ws-[A-Za-z0-9_-]+", inference_bearer):
            raise ValueError("invalid Modal proxy token")
        key, secret = inference_bearer.split(".")
        secrets.extend([key, secret, inference_bearer])
        if not req.get("inference_bearer"):
            rc, _ = run_cmd(cli, ["workspace", "proxy-tokens", "allow", key, "main"], 15, secrets, logs)
            if rc:
                raise RuntimeError(f"Modal proxy token binding failed (rc={rc})")

        # Modal imports the artifact again in the remote container. Its process environment
        # does not inherit the local CLI's app metadata, so the same names go into the Secret.
        runtime_names = {
            "RELAYMUX_APP_NAME": app_name,
            "RELAYMUX_AUTH_SECRET_NAME": secret_name,
            "RELAYMUX_SHARED_VOLUME": names["volume_name"],
            "RELAYMUX_FLASHVSR_APP_NAME": names["flashvsr_app_name"],
        }
        env.update(runtime_names)
        env["RELAYMUX_PROXY_AUTH"] = "true"
        sec_args = ["secret", "create", "--force", secret_name, "RELAYMUX_PROXY_AUTH=true", "RELAYMUX_MODAL_TOKEN=",
                    *(f"{k}={v}" for k, v in runtime_names.items())]
        secret_env = env.copy()
        if hf_token:
            # Modal's dotenv loader expands the reference in the child environment.
            # Neither the command line nor the temporary file contains the token.
            ref = job_home / "hf.env"
            ref.write_text("HF_TOKEN=${RELAYMUX_JOB_HF_TOKEN}\n", encoding="utf-8")
            secret_env["RELAYMUX_JOB_HF_TOKEN"] = hf_token
            sec_args.extend(["--from-dotenv", str(ref)])
        rc_sec, out_sec = run_cmd(cli, sec_args, 45, secrets, logs, env=secret_env)
        if rc_sec != 0:
            raise RuntimeError(f"modal secret create failed (rc={rc_sec}): {out_sec[-300:]}")

        if bool(req.get("prewarm_weights")):
            rc_dl, out_dl = run_cmd(cli, ["run", f"{artifact_path}::download_weights"], 4200, secrets, logs)
            if rc_dl != 0:
                raise RuntimeError(f"download_weights failed (rc={rc_dl}): {out_dl[-300:]}")

        rc_dep, out_dep = run_cmd(cli, ["deploy", str(artifact_path)], 1200, secrets, logs)
        if rc_dep != 0:
            raise RuntimeError(f"modal deploy failed (rc={rc_dep}): {out_dep[-400:]}")

        unwrapped = re.sub(r"\r?\n[│\s]+", "", out_dep)
        urls = MODAL_URL_RE.findall(unwrapped) or MODAL_URL_RE.findall(out_dep)
        if not urls:
            raise UnconfirmedMutation("modal deploy succeeded but no *.modal.run URL was found in output")
        base_url = urls[-1].rstrip("/")
        for cand in urls:
            if "web-app" in cand.lower() or "web" in cand.lower():
                base_url = cand.rstrip("/")
                break

        return {
            "ok": True,
            "runner_version": RUNNER_VERSION,
            "remote_app_id": app_name,
            "base_url": base_url,
            "inference_bearer": inference_bearer,
            "logs": "\n".join(logs),
        }
    finally:
        shutil.rmtree(job_home, ignore_errors=True)


def main() -> int:
    secrets: list[str] = []
    try:
        # The Go driver sends UTF-8 JSON, independent of the host console locale.
        raw = sys.stdin.buffer.read().decode("utf-8")
        req = json.loads(raw or "{}")
        if isinstance(req, dict):
            for k in ("modal_token_id", "modal_token_secret", "hf_token", "proxy_url", "inference_bearer"):
                v = str(req.get(k) or "").strip()
                if v:
                    secrets.append(v)
        result = execute(req)
        status = 0
    except Exception as exc:
        status = 1
        result = {
            "ok": False,
            "uncertain": isinstance(exc, (subprocess.TimeoutExpired, UnconfirmedMutation)),
            "runner_version": RUNNER_VERSION,
            "error": scrub(str(exc), secrets),
        }

    for field in ("logs", "error"):
        if field in result:
            result[field] = MODAL_ENDPOINT_LOG_RE.sub("[redacted endpoint]", result[field])

    # A failed response after a remote mutation must never become a definitive
    # deployment failure. No valid reply makes the driver require reconciliation.
    sys.stdout.buffer.write((json.dumps(result) + "\n").encode("utf-8"))
    return status


if __name__ == "__main__":
    raise SystemExit(main())
