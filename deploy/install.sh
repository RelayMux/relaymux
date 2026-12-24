#!/usr/bin/env bash
set -euo pipefail
umask 077

usage() {
  cat <<'HELP'
Usage: install.sh [--version vX.Y.Z] [--with-modal-runner]
       install.sh --uninstall [--purge]
       install.sh --help

Install RelayMux on Linux amd64 or arm64 with systemd (default: latest release).
--with-modal-runner  Install the version-matched Docker task launcher and enable Compute.
--uninstall          Remove the systemd service, binaries and optional runtime.
--purge              Also remove /var/lib/relaymux and the installer environment file.

Upgrade an installed gateway through Admin → Ops & Audit → System Upgrade.
After a gateway upgrade, rerun --with-modal-runner to update the matching launcher.
HELP
}

die() { printf '%s\n' "$*" >&2; exit 1; }
bad_option() { printf '%s\n' "$*" >&2; usage >&2; exit 2; }

stable_tag='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
version=latest
version_set=false
with_modal=false
uninstall=false
purge=false
while (( $# )); do
  case "$1" in
    --version)
      (( $# >= 2 )) && [[ "$2" == latest || "$2" =~ $stable_tag ]] ||
        bad_option "--version requires a release tag such as v0.1.0 or latest."
      version=$2
      version_set=true
      shift ;;
    --with-modal-runner) with_modal=true ;;
    --uninstall) uninstall=true ;;
    --purge) purge=true ;;
    -h|--help) usage; exit 0 ;;
    *) bad_option "Unknown option: $1" ;;
  esac
  shift
done
if $uninstall; then
  if $version_set || $with_modal; then
    bad_option "--uninstall only accepts --purge."
  fi
elif $purge; then
  bad_option "--purge requires --uninstall."
fi

if [[ $EUID != 0 || $(uname -s) != Linux ]]; then
  die "Run this installer as root on a Linux systemd host."
fi

prefix=/opt/relaymux
bin=$prefix/bin
data=/var/lib/relaymux
conf=/etc/relaymux/relaymux.env
service=/etc/systemd/system/relaymux.service
for tool in systemctl flock; do
  command -v "$tool" >/dev/null || die "Missing required tool $tool"
done
exec 9>/run/lock/relaymux-install.lock
flock -n 9 || die "Another RelayMux install or uninstall is running."

if $uninstall; then
  if [[ -e /etc/systemd/system/relaymux-compute.service ]]; then
    systemctl disable --now relaymux-compute.service
    rm -f -- /etc/systemd/system/relaymux-compute.service
    systemctl daemon-reload
  fi
  if [[ -e "$service" || -L "$service" ]]; then
    systemctl disable --now relaymux.service
    rm -f -- "$service"
    systemctl daemon-reload
  fi
  rm -rf --one-file-system -- "$prefix"
  if $purge; then
    rm -rf --one-file-system -- "$data"
    rm -f -- "$conf"
    printf 'RelayMux was uninstalled and local data and environment were purged.\n'
  else
    printf 'RelayMux was uninstalled. Local data and environment were retained in %s and %s.\n' "$data" "$conf"
  fi
  exit 0
fi

case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "RelayMux releases support Linux amd64 and arm64." >&2; exit 1 ;;
esac
for tool in curl sha256sum useradd install; do
  command -v "$tool" >/dev/null || die "Missing required tool $tool"
done
if $with_modal; then
  command -v docker >/dev/null || die "Docker Engine 27 or later is required for the isolated launcher."
fi

# Fail before installing the binary if a new config cannot get a secure token.
generate_setup_token() {
  local token
  if command -v openssl >/dev/null && token=$(openssl rand -hex 32) && [[ "$token" =~ ^[a-fA-F0-9]{64}$ ]]; then
    printf '%s\n' "$token"
  elif token=$(od -An -tx1 -N32 /dev/urandom | tr -d ' \n') && [[ "$token" =~ ^[a-fA-F0-9]{64}$ ]]; then
    printf '%s\n' "$token"
  else
    echo "Could not generate a secure initialization token." >&2
    return 1
  fi
}

tmp=$(mktemp -d)
staged_conf=
trap 'rm -rf -- "$tmp"; if [[ -n "$staged_conf" ]]; then rm -f -- "$staged_conf"; fi' EXIT
asset=relaymux-linux-$arch
releases=https://github.com/RelayMux/relaymux/releases
curl_release() {
  curl --fail --show-error --silent --location --proto '=https' --proto-redir '=https' \
    --max-redirs 5 --connect-timeout 10 --max-time 300 "$@"
}

installed=false
if [[ -e "$bin/relaymux" || -L "$bin/relaymux" ]]; then
  $with_modal || die "RelayMux is installed. Use Admin system upgrades for the existing installation."
  installed=true
  [[ -f "$conf" && ! -L "$conf" ]] || die "The installer environment file is missing or is a symlink."
  if $with_modal; then
    [[ $(id -u relaymux) != 0 ]] || die "RelayMux needs a non-root service account."
    command -v runuser >/dev/null || die "Missing required tool runuser"
    current=$(runuser -u relaymux -- "$bin/relaymux" version | awk 'NR == 1 {print $2}')
    [[ "$version" == latest || "${current#v}" == "${version#v}" ]] ||
      die "The installed gateway is $current, not $version. Upgrade through Admin first."
    version=v${current#v}
    [[ "$version" =~ $stable_tag ]] || die "Expected a stable installed gateway version."
  fi
fi

if ! $installed; then
  if [[ "$version" == latest ]]; then
    latest_url=$(curl_release --output /dev/null --write-out '%{url_effective}' "$releases/latest")
    version=${latest_url#"$releases/tag/"}
    [[ "$version" =~ $stable_tag ]] || die "Could not resolve the latest stable RelayMux release."
  fi
  release=$releases/download/$version
  curl_release --output "$tmp/checksums.txt" "$release/checksums.txt"
  download_verified() {
    local name=$1 digest
    digest=$(awk -v asset="$name" '$2 == asset || $2 == "*" asset {print $1}' "$tmp/checksums.txt")
    [[ "$digest" =~ ^[a-fA-F0-9]{64}$ ]] || die "No unique checksum for $name"
    curl_release --output "$tmp/$name" "$release/$name" || return 1
    (cd "$tmp" && printf '%s  %s\n' "$digest" "$name" | sha256sum --check --status) ||
      die "SHA-256 check failed for $name"
    printf '%s\n' "$digest"
  }
  download_verified "$asset" >/dev/null
fi

[[ ! -L "$conf" ]] || die "Refusing to replace a symlinked environment file."
if [[ ! -e "$conf" ]]; then
  setup_token=$(generate_setup_token)
  cat > "$tmp/relaymux.env" <<ENV
RELAYMUX_ENV=production
RELAYMUX_ADDR=127.0.0.1:8080
RELAYMUX_DB_DRIVER=sqlite
RELAYMUX_DB_DSN=/var/lib/relaymux/relaymux.db
RELAYMUX_SHUTDOWN_TIMEOUT_SEC=30
RELAYMUX_SETUP_TOKEN=$setup_token
ENV
else
  cp -- "$conf" "$tmp/relaymux.env"
fi

install -d -o root -g root -m 0755 "$prefix" /etc/relaymux
if ! id relaymux >/dev/null 2>&1; then
  useradd --system --user-group --home-dir "$data" --no-create-home --shell /usr/sbin/nologin relaymux
fi
[[ $(id -u relaymux) != 0 ]] || die "RelayMux needs a non-root service account."
group=$(id -gn relaymux)
if $with_modal; then
  image="ghcr.io/relaymux/relaymux:${version#v}-compute"
  docker pull "$image"
  docker run --rm --network none --entrypoint /usr/bin/test "$image" -f /opt/relaymux/tasks/task_launcher.py ||
    die "This Compute release does not contain the isolated launcher."
  docker_bin=$(command -v docker)
  cat > "$tmp/relaymux-compute.service" <<UNIT
[Unit]
Description=RelayMux isolated Compute launcher
Requires=docker.service
After=docker.service
Before=relaymux.service

[Service]
RuntimeDirectory=relaymux-runner
ExecStart=$docker_bin run --rm --name relaymux-compute-systemd --user 0:$(id -g relaymux) --read-only --cap-drop ALL --security-opt no-new-privileges --tmpfs /data --no-healthcheck --mount type=bind,src=/run/relaymux-runner,dst=/run/relaymux-runner --mount type=bind,src=/var/run/docker.sock,dst=/var/run/docker.sock,readonly --mount type=volume,src=relaymux-systemd-jobs,dst=/run/relaymux-jobs --entrypoint /opt/relaymux/venv/bin/python3 $image -B /opt/relaymux/tasks/task_launcher.py
ExecStop=$docker_bin stop relaymux-compute-systemd
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
UNIT
  install -o root -g root -m 0644 "$tmp/relaymux-compute.service" /etc/systemd/system/relaymux-compute.service
  systemctl daemon-reload
  systemctl enable relaymux-compute.service
  systemctl restart relaymux-compute.service
  sed -E '/^[[:space:]]*RELAYMUX_COMPUTE_(ENABLED|MODAL_RUNNER|MODAL_RUNNER_SHA256|PYTHON_BIN|MODAL_BIN)=/d' \
    "$tmp/relaymux.env" > "$tmp/modal.env"
  cat >> "$tmp/modal.env" <<ENV
RELAYMUX_COMPUTE_ENABLED=true
ENV
  mv -- "$tmp/modal.env" "$tmp/relaymux.env"
fi
staged_conf=$(mktemp /etc/relaymux/.relaymux-env.XXXXXX)
install -o root -g root -m 0600 "$tmp/relaymux.env" "$staged_conf"
mv -Tf -- "$staged_conf" "$conf"
if $installed; then
  systemctl restart relaymux.service
  printf 'Enabled the version-matched isolated task launcher and restarted the service.\n'
  exit 0
fi

# The gateway must be able to replace its binary and persist rollback markers.
# Keep the directory root-owned until the installer has written its contents.
install -d -o root -g "$group" -m 0750 "$bin"
install -d -o relaymux -g "$group" -m 0750 "$data" "$data/backups"
install -o relaymux -g "$group" -m 0755 "$tmp/$asset" "$bin/relaymux"

cat > "$tmp/health-guard.sh" <<'GUARD'
#!/usr/bin/env bash
set -euo pipefail
umask 077
cd /opt/relaymux/bin
pending=.upgrade-pending
watch=.upgrade-watch
if [[ ! -f "$pending" ]]; then
  rm -f -- "$watch"
  exit 0
fi
if [[ "$1" == prepare ]]; then
  if [[ ! -f "$watch" ]]; then date +%s > "$watch"; fi
  exit 0
fi
[[ -f "$watch" ]] || exit 0
read -r started < "$watch"
deadline=$(( started + 30 ))
target=$(sed -n 's/.*"target_version":"\([^"]*\)".*/\1/p' "$pending" 2>/dev/null || true)

record_result() {
  local record
  record=$(mktemp .upgrade-result-XXXXXX)
  if sed "$1" "$pending" > "$record" 2>/dev/null; then
    mv -Tf -- "$record" .upgrade-result.json
  else
    rm -f -- "$record"
    [[ ! -e "$pending" ]] || return 1
  fi
  rm -f -- "$pending" "$watch"
}

if [[ "$1" == health ]]; then
  while (( $(date +%s) < deadline )); do
    [[ -f "$pending" ]] || exit 0
    version=$(./relaymux version 2>/dev/null | awk 'NR == 1 {print $2}' || true)
    if [[ -n "$target" && "${version#v}" == "${target#v}" ]] && ./relaymux healthcheck --timeout 1s >/dev/null 2>&1; then
      record_result 's/"stage":"restarting"/"stage":"completed"/'
      exit 0
    fi
    sleep 1
  done
elif (( $(date +%s) < deadline )); then
  exit 0
fi

[[ -f "$pending" ]] || exit 0
checksum=$(sed -n 's/.*"sha256":"\([a-f0-9]\{64\}\)".*/\1/p' .prev-meta.json 2>/dev/null || true)
if [[ -f relaymux.prev && "$checksum" =~ ^[a-f0-9]{64}$ ]] &&
   printf '%s  relaymux.prev\n' "$checksum" | sha256sum --check --status; then
  mv -Tf -- relaymux.prev relaymux
  rm -f -- .prev-meta.json
  record_result 's/"stage":"restarting"/"stage":"failed","error":"health check failed and previous binary was restored"/'
  echo "Restored the previous RelayMux release after a failed health check." >&2
  exit 1
fi
echo "Upgrade health check failed and the retained binary could not be verified." >&2
record_result 's/"stage":"restarting"/"stage":"failed","error":"previous binary did not pass verification"/'
exit 1
GUARD
install -m 0755 "$tmp/health-guard.sh" "$bin/health-guard.sh"
chown relaymux:"$group" "$bin"

cat > "$tmp/relaymux.service" <<'UNIT'
[Unit]
Description=RelayMux gateway
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=simple
User=relaymux
WorkingDirectory=/var/lib/relaymux
EnvironmentFile=/etc/relaymux/relaymux.env
ExecStartPre=/opt/relaymux/bin/health-guard.sh prepare
ExecStart=/opt/relaymux/bin/relaymux serve
ExecStartPost=/opt/relaymux/bin/health-guard.sh health
ExecStopPost=/opt/relaymux/bin/health-guard.sh stopped
Restart=always
RestartSec=2
TimeoutStartSec=45
TimeoutStopSec=35
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/opt/relaymux/bin /var/lib/relaymux

[Install]
WantedBy=multi-user.target
UNIT

install -o root -g root -m 0644 "$tmp/relaymux.service" "$service"
systemctl daemon-reload
systemctl enable --now relaymux.service
printf 'Installed RelayMux %s.\n' "$version"
printf 'Open http://127.0.0.1:8080/setup\n'
printf 'If setup prompts for the token, read it privately with:\n'
printf '  sudo grep "^RELAYMUX_SETUP_TOKEN=" %s\n' "$conf"
printf 'Status: sudo systemctl status relaymux\nLogs:   sudo journalctl -u relaymux -f\n'
printf 'Upgrade from Admin → Ops & Audit → System Upgrade. Uninstall with sudo bash install.sh --uninstall.\n'
