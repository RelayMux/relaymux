"""Read-only Modal control plane queries. CLI output stays inside the task."""
import json
import re
import subprocess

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
