#!/usr/bin/env bash
set -euo pipefail
umask 077

if [[ $EUID != 0 || $(uname -s) != Linux ]]; then
  echo "Run this installer as root on a Linux systemd host." >&2
  exit 1
fi
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "RelayMux releases support Linux amd64 and arm64." >&2; exit 1 ;;
esac
for tool in curl sha256sum systemctl useradd install; do
  command -v "$tool" >/dev/null || { echo "Missing required tool $tool" >&2; exit 1; }
done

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
trap 'rm -rf -- "$tmp"' EXIT
bin=/opt/relaymux/bin
data=/var/lib/relaymux
conf=/etc/relaymux/relaymux.env
asset=relaymux-linux-$arch
release=https://github.com/RelayMux/relaymux/releases/latest/download
if [[ -e "$bin/relaymux" || -L "$bin/relaymux" ]]; then
  echo "RelayMux is installed. Use Admin system upgrades for the existing installation." >&2
  exit 1
fi
for name in "$asset" checksums.txt; do
  curl --fail --show-error --silent --location --proto '=https' --proto-redir '=https' \
    --max-redirs 5 --connect-timeout 10 --max-time 300 --output "$tmp/$name" "$release/$name"
done
digest=$(awk -v asset="$asset" '$2 == asset || $2 == "*" asset {print $1}' "$tmp/checksums.txt")
[[ "$digest" =~ ^[a-fA-F0-9]{64}$ ]] || { echo "No unique checksum for $asset" >&2; exit 1; }
(cd "$tmp" && printf '%s  %s\n' "$digest" "$asset" | sha256sum -c -)

if ! id relaymux >/dev/null 2>&1; then
  useradd --system --user-group --home-dir "$data" --no-create-home --shell /usr/sbin/nologin relaymux
fi
group=$(id -gn relaymux)
install -d -m 0755 /opt/relaymux /etc/relaymux
install -d -o relaymux -g "$group" -m 0750 "$bin" "$data" "$data/backups"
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
  install -o root -g root -m 0600 "$tmp/relaymux.env" "$conf"
fi
chmod 0600 "$conf"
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

cat > /etc/systemd/system/relaymux.service <<'UNIT'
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

systemctl daemon-reload
systemctl enable --now relaymux.service
printf 'Open http://127.0.0.1:8080/setup\n'
printf 'When prompted, use the one-time initialization token. Read it privately with:\n'
printf '  sudo grep "^RELAYMUX_SETUP_TOKEN=" %s\n' "$conf"
printf 'systemctl status relaymux | systemctl restart relaymux | journalctl -u relaymux -f\n'
