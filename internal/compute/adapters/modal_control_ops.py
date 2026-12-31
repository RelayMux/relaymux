"""Scoped Modal control operations. Provider diagnostics stay inside the task."""
from datetime import date
from decimal import Decimal, DecimalException, ROUND_CEILING, localcontext
import json
import re
import subprocess
import sys
import time

DISCOVERY_ACTIONS = frozenset({"discover_target", "list_secrets"})
WORKSPACE_ID_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9_-]{0,63}")
# The pinned CLI still resolves legacy environments containing periods.
ENVIRONMENT_NAME_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}")
PRIVATE_OBJECT_NAME_RE = re.compile(r"[A-Za-z0-9._-]{1,64}")
WORKSPACE_RE = re.compile(r"^Workspace: ([^\r\n]+) \(([A-Za-z0-9_-]+)\)[ \t]*$", re.MULTILINE)


class ControlError(RuntimeError):
    def __init__(self, category, message):
        super().__init__(message)
        self.category = category


def query(cli, args, category, message, check_proxy):
    try:
        response = cli.run(args, 30)
    except subprocess.TimeoutExpired:
        if check_proxy is not None:
            check_proxy()
        raise ControlError("unknown", "Modal control plane query timed out") from None
    if response.returncode:
        if check_proxy is not None:
            check_proxy()
        # Use diagnostic text only for classification. It can contain credentials.
        detail = (response.stderr + response.stdout).lower()
        if any(term in detail for term in ("unauthenticated", "authentication", "invalid token", "token secret")):
            category, message = "auth", "Modal rejected the token credentials"
        elif any(term in detail for term in ("status.unavailable", "connection refused", "failed to connect", "deadline exceeded")):
            category, message = "unknown", "Modal control plane is unavailable"
        raise ControlError(category, message)
    return response.stdout


def workspace_identity(cli, check_proxy):
    output = query(cli, ["token", "info"], "auth", "Modal token identity verification failed", check_proxy)
    match = WORKSPACE_RE.search(output)
    if not match or not WORKSPACE_ID_RE.fullmatch(match[2]) or not match[1].strip():
        raise ControlError("unknown", "Modal did not return a valid workspace identity")
    return match[1].strip(), match[2]


def bind_target(cli, workspace, environment, check_proxy):
    if not WORKSPACE_ID_RE.fullmatch(workspace) or not ENVIRONMENT_NAME_RE.fullmatch(environment):
        raise ControlError("environment", "bind the connection to a workspace ID and environment")
    _, actual_workspace = workspace_identity(cli, check_proxy)
    if workspace != actual_workspace:
        raise ControlError("environment", "Modal token workspace does not match the connection")
    cli.env["MODAL_ENVIRONMENT"] = environment


def list_inventory(cli, kind, check_proxy):
    message = f"Modal {kind} list failed"
    category = "environment" if kind != "secret" else "unknown"
    output = query(cli, [kind, "list", "--json"], category, message, check_proxy)
    try:
        rows = json.loads(output)
    except (ValueError, RecursionError):
        raise ControlError(category, message) from None
    if not isinstance(rows, list) or not all(isinstance(row, dict) for row in rows):
        raise ControlError(category, message)
    return rows


def inventory_names(rows, pattern):
    names = [row.get("name", row.get("Name")) for row in rows]
    if not all(isinstance(name, str) and pattern.fullmatch(name) for name in names):
        raise ControlError("unknown", "Modal returned an invalid resource list")
    return sorted(set(names))


def discover_target(cli, check_proxy):
    name, workspace = workspace_identity(cli, check_proxy)
    environments = inventory_names(list_inventory(cli, "environment", check_proxy), ENVIRONMENT_NAME_RE)
    return {"ok": True, "workspace_name": name, "workspace_id": workspace, "environments": environments}


def list_secrets(cli, check_proxy):
    names = inventory_names(list_inventory(cli, "secret", check_proxy), PRIVATE_OBJECT_NAME_RE)
    return {"ok": True, "secret_names": names}


def verify_reference(cli, name, kind, check_proxy):
    if not name:
        return False
    if not PRIVATE_OBJECT_NAME_RE.fullmatch(name):
        raise ControlError("environment", "invalid private resource name")
    if not any(row.get("name", row.get("Name")) == name for row in list_inventory(cli, kind, check_proxy)):
        raise ControlError("environment", f"private {kind} unavailable")
    return True


def deployed_app_id(cli, name, check_proxy):
    # The deploy output can contain a name-based URL. Only the scoped inventory
    # supplies the immutable App ID needed for billing attribution.
    rows = list_inventory(cli, "app", check_proxy)
    ids = set()
    for row in rows:
        description = row.get("description") or row.get("Description") or row.get("name")
        state = str(row.get("state") or row.get("State") or "").lower()
        identifier = str(row.get("app_id") or row.get("App ID") or "")
        if description == name and state in ("deployed", "running") and re.fullmatch(r"ap-[A-Za-z0-9]{1,80}", identifier):
            ids.add(identifier)
    return ids.pop() if len(ids) == 1 else ""


BILLING_ACTION = "billing_sync"
BILLING_RETRY_WINDOW = 135
BILLING_PERIOD_RE = re.compile(r"[2-9][0-9]{3}-(0[1-9]|1[0-2])")
BILLING_ID_RE = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,127}")


def billing_query(cli, args, check_proxy, *, window=BILLING_RETRY_WINDOW, clock=time.monotonic, sleep=time.sleep):
    deadline = clock() + window
    delay = 1
    while clock() < deadline:
        try:
            response = cli.run(args, min(125, deadline - clock()))
        except subprocess.TimeoutExpired:
            pass
        else:
            if not response.returncode:
                try:
                    return json.loads(response.stdout, parse_float=Decimal)
                except (ValueError, RecursionError):
                    raise ControlError("billing_payload", "invalid billing response") from None
            # Diagnostics can contain private account details. Only return fixed errors.
            detail = (response.stderr + response.stdout).lower()
            if any(mark in detail for mark in (
                "permission denied", "permission_denied", "not authorized", "not have permission",
                "team plan", "enterprise plan", "team or enterprise", "requires a team", "billing viewer",
            )):
                raise ControlError("billing_permission", "billing access is unavailable for this credential or plan")
            if not any(mark in detail for mark in (
                "status.unavailable", "status.internal", "status.deadline_exceeded", "status.resource_exhausted",
                "timed out", "timeout", "temporarily unavailable", "connection reset", "failed to connect",
                "connection refused", "bad gateway", "service unavailable", "gateway timeout",
            )) and not re.search(r"\b(?:429|50[0-9])\b", detail):
                raise ControlError("billing_request", "billing request was rejected")
        if check_proxy is not None:
            check_proxy()
        remaining = deadline - clock()
        if remaining > 0:
            sleep(min(delay, remaining))
            delay = min(delay * 2, 10)
    raise ControlError("billing_timeout", "billing service did not recover within its retry window")


def billing_decimal(raw):
    if not isinstance(raw, (str, int, Decimal)) or isinstance(raw, bool):
        raise ValueError("invalid billing amount")
    value = Decimal(raw)
    if not value.is_finite() or abs(value) >= Decimal(10) ** 13 or (value and value.adjusted() < -60):
        raise ValueError("invalid billing amount")
    return value


def billing_micro(value):
    converted = int(value.scaleb(6).to_integral_value(rounding=ROUND_CEILING))
    if not -(1 << 63) <= converted < (1 << 63):
        raise ValueError("billing amount out of range")
    return str(converted)


def billing_summary(raw):
    metered = billing_decimal(raw["metered_cost"])
    billed = billing_decimal(raw["billed_cost"])
    if metered < 0:
        raise ValueError("negative metered cost")
    breakdown = raw.get("metered_cost_breakdown", {})
    return {
        "currency": "USD", "amount_basis": "adjusted",
        "metered_micro": billing_micro(metered), "adjusted_micro": billing_micro(billed),
        "adjustments_micro": str(int(billing_micro(billed)) - int(billing_micro(metered))),
        "breakdown_micro": [{"kind": key, "micro": billing_micro(billing_decimal(amount))}
                            for key, amount in sorted(breakdown.items()) if BILLING_ID_RE.fullmatch(key)],
    }


def billing_resources(rows):
    if not isinstance(rows, list):
        raise ValueError("invalid billing report")
    totals = {}
    for row in rows:
        resource = row.get("object_id", "")
        environment = row.get("environment", "")
        if not isinstance(resource, str) or not isinstance(environment, str):
            raise ValueError("invalid billing identity")
        if resource and not BILLING_ID_RE.fullmatch(resource):
            raise ValueError("invalid billing resource ID")
        if environment and not ENVIRONMENT_NAME_RE.fullmatch(environment):
            raise ValueError("invalid billing environment")
        kind = "app" if resource.startswith("ap-") else "unattributed"
        key = kind, resource, environment
        amount = billing_decimal(row["cost"])
        if amount < 0:
            raise ValueError("negative usage amount")
        totals[key] = totals.get(key, Decimal(0)) + amount
    return [{"resource_kind": kind, "resource_id": resource, "environment": env, "metered_micro": billing_micro(amount)}
            for (kind, resource, env), amount in sorted(totals.items())]


def sync_billing(cli, workspace, period, check_proxy):
    if not BILLING_PERIOD_RE.fullmatch(period):
        raise ControlError("billing_request", "invalid billing month")
    try:
        start = date.fromisoformat(period + "-01")
        end = date(start.year + (start.month == 12), start.month % 12 + 1, 1)
        with localcontext() as arithmetic:
            arithmetic.prec = 100
            summary = billing_summary(billing_query(cli, ["billing", "summary", "--for", period, "--json"], check_proxy))
            try:
                rows = billing_query(cli, ["billing", "report", "--start", str(start), "--end", str(end),
                                           "--resolution", "d", "--show-resources", "--json"], check_proxy)
                resources = billing_resources(rows)
                detail = "available"
            except ControlError as exc:
                if exc.category != "billing_permission":
                    raise
                resources, detail = [], "no_permission"
    except (ValueError, KeyError, AttributeError, TypeError, DecimalException):
        raise ControlError("billing_payload", "invalid billing amounts or resource report") from None
    if len(resources) > 8000:
        raise ControlError("billing_payload", "billing report exceeds the resource limit")
    return {"ok": True, "billing": {"billing_account_id": workspace, "period": period,
                                    "summary": summary, "detail_status": detail, "resources": resources}}


AUTOSCALER_ACTIONS = frozenset({"autoscaler_update", "autoscaler_read"})
AUTOSCALER_WORKERS = {
    "MiniMaxH3Worker": "generate",
    "AceStep15Worker": "generate_music_job",
    "YuE2MusicWorker": "generate_music_job",
    "SheetSage2Worker": "transcribe_job",
    "VoxCPM2Worker": "synthesize_speech_job",
    "IndexTTS25Worker": "synthesize_speech_job",
    "DubPrepWorker": "prep_video_job",
    "TBDubLipSyncWorker": "lipsync_video_job",
    "MiniMaxMusic3Worker": "generate_music_job",
    "FlashVSRVideoWorker": "upscale_video",
    "LokartsCvOnnxWorker": "run_ben2",
    "MingDesignLayerWorker": "split_layers",
    "QwenImageLayeredWorker": "split_layers",
    "SeedVR2Worker": "upscale",
    "ComfyUiWorker": "run_workflow",
    "VllmWorker": "chat",
    "Worker": "run_job",
}


def valid_scaledown(value):
    return type(value) is int and 2 <= value <= 3600


def autoscaler_control(cli, req, app, environment, check_proxy):
    for field in ("connection_id", "deployment_id"):
        if not re.fullmatch(r"[A-Za-z0-9_-]{1,96}", str(req.get(field, ""))):
            raise ControlError("environment", "missing deployment target identity")
    namespace = str(req.get("namespace") or "")
    if not re.fullmatch(r"[a-z0-9][a-z0-9-]{2,19}", namespace) or not app.startswith(namespace + "-"):
        raise ControlError("environment", "application outside bound namespace")
    worker, method = req.get("worker_class"), req.get("worker_method")
    if not isinstance(worker, str) or not isinstance(method, str) or AUTOSCALER_WORKERS.get(worker) != method:
        raise ControlError("environment", "invalid GPU worker target")
    desired = req.get("scaledown_window")
    if req["action"] == "autoscaler_update":
        if not valid_scaledown(desired):
            raise ControlError("autoscaler_update", "invalid GPU scaledown window")
    else:
        desired = None

    recorded_app = str(req.get("remote_app_id") or "")
    if recorded_app.startswith("ap-") and deployed_app_id(cli, app, check_proxy) != recorded_app:
        raise ControlError("environment", "deployed App ID does not match the bound target")

    # Load the SDK in a fresh interpreter under the exact CLI token, HOME and proxy.
    # Never fall back to a profile, and never forward SDK stdout/stderr.
    try:
        proc = subprocess.run(
            [sys.executable, "-B", __file__, "autoscaler"], env=cli.env,
            input=json.dumps([app, environment, worker, method, desired]),
            capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=55,
        )
        reply = json.loads(proc.stdout) if proc.returncode == 0 else {}
    except (ValueError, OSError, subprocess.TimeoutExpired):
        reply = {}
    if isinstance(reply, dict) and reply.get("ok") and valid_scaledown(reply.get("scaledown_window")):
        return reply
    if check_proxy is not None:
        check_proxy()
    category = "autoscaler_update" if isinstance(reply, dict) and reply.get("stage") == "update" else "autoscaler_read"
    raise ControlError(category, "Modal GPU autoscaler operation failed")


def sdk_autoscaler():
    stage = "read"
    try:
        import modal

        app, environment, worker, method, desired = json.load(sys.stdin)
        instance = modal.Cls.from_name(app, worker, environment_name=environment)()
        autoscaler = getattr(instance, method).autoscaler
        if desired is not None:
            stage = "update"
            autoscaler.update(scaledown_window=desired)
        stage = "read"
        settings = autoscaler.settings()
        result = {key: getattr(settings, key) for key in (
            "scaledown_window", "min_containers", "max_containers", "buffer_containers",
        )}
        print(json.dumps({"ok": True, **result}))
    except Exception:
        print(json.dumps({"ok": False, "stage": stage}))


if __name__ == "__main__" and sys.argv[1:] == ["autoscaler"]:
    sdk_autoscaler()
