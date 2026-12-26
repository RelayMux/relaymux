# RelayMux Deployment & Day-2 Operations Runbook

This runbook covers single-node production deployment with Docker Compose or native systemd. It includes first-run setup, HTTPS reverse proxy configuration for SSE, S3/R2 backups and restore drills, upgrades and rollback, production hardening, and the external Agent evolution workflow.

For architecture and merge governance see [ARCHITECTURE.md](ARCHITECTURE.md), [ROADMAP.md](ROADMAP.md), [contributors.md](contributors.md), and [AGENTS.md](../AGENTS.md).

---

## 1. Single-Node SQLite Deployment (Docker Compose)

Use Docker Engine with Compose v2. On a host without a checkout, download the deployment bundle and checksum manifest from the same [GitHub Release](https://github.com/RelayMux/relaymux/releases). Replace the example tag with the release you want.

```bash
tag=v0.1.1
release="https://github.com/RelayMux/relaymux/releases/download/$tag"
curl --fail --location --proto '=https' --proto-redir '=https' --remote-name "$release/checksums.txt"
curl --fail --location --proto '=https' --proto-redir '=https' --remote-name "$release/relaymux-deploy-linux.tar.gz"
grep -E '^[[:xdigit:]]{64} [ *]relaymux-deploy-linux\.tar\.gz$' checksums.txt |
  sha256sum --check --strict && tar -xzf relaymux-deploy-linux.tar.gz
export COMPOSE_FILE=docker-compose.prod.yml
```

Run Compose from the extracted directory so it reads the accompanying `.env`. Use the exported `COMPOSE_FILE` throughout this runbook, or pass `-f docker-compose.prod.yml` to each command. The standalone file pulls images from GHCR and includes the `postgres` and `updater` profiles. With a checkout, use the repository's `docker-compose.yml` for source builds and leave `COMPOSE_FILE` unset.

If GitHub CLI is available, verify the bundle's build provenance with `gh attestation verify relaymux-deploy-linux.tar.gz --repo RelayMux/relaymux`.

### 1.1 Prepare `.env`

```bash
cp .env.example .env
chmod 600 .env
```

For a reproducible deployment, set `RELAYMUX_IMAGE` in `.env` to the matching GHCR tag without the leading `v`, such as `ghcr.io/relaymux/relaymux:0.1.1`, or pin its manifest digest.

For a fresh production database, leave `RELAYMUX_SECRET_KEY` empty to generate a random 64-character hex key. RelayMux persists it atomically with mode `0600` and reuses it on restart.

- The default key path is next to the SQLite database (`/data/.relaymux.key` in Compose) or `/data/.relaymux.key` for PostgreSQL. Set `RELAYMUX_SECRET_KEY_FILE` to select another writable, persistent location.
- An explicit `RELAYMUX_SECRET_KEY` takes precedence. It must be at least 32 bytes and differ from the development fallback. You can generate one with `openssl rand -hex 32`. An existing database without a key fails to start until its original key is restored.
- Back up the key separately and securely alongside each database snapshot. Restore the original key when restoring encrypted settings and TOTP data.
- Keep the default loopback binding for first setup. If setup must be reachable remotely, set a random `RELAYMUX_SETUP_TOKEN` in `.env` before startup and use the wizard over HTTPS. Enter the token when prompted.
- For unattended provisioning, `RELAYMUX_ADMIN_EMAIL` and a strong `RELAYMUX_ADMIN_PASSWORD` can still create the first administrator on an empty database.

### 1.2 Start and Verify

```bash
docker compose up -d
docker compose ps
```

Open `http://127.0.0.1:8080/setup`. Create the first administrator to sign in automatically, then optionally set the site name, base currency, registration policy, and TOTP. Once initialized, the setup route sends visitors to Admin. Data-plane requests under `/v1/*` and `/v1beta/*`, and public registration, return `503 setup_required` until initial setup is complete.

Verify with the server's built-in subcommands and HTTP probes (no `curl` inside the image is required):

```bash
docker compose exec relaymux /usr/local/bin/relaymux version
docker compose exec relaymux /usr/local/bin/relaymux healthcheck
curl -fsS http://127.0.0.1:8080/health
```

Expected behavior:

- `relaymux version` prints `relaymux <version> (commit=<commit> build_time=<build_time>)`.
- `relaymux healthcheck` probes `http://127.0.0.1:8080/health` by default (derived from `RELAYMUX_ADDR=:8080`) and exits `0` only on HTTP `200` with JSON `status` equal to `"ok"`; `--url` and `--timeout` override the target and 5s timeout.
- `GET /health` returns `{"status":"ok","version":"...","database":"sqlite","timestamp":"..."}` with HTTP `200`. When the database ping fails it returns HTTP `503` with `"status":"degraded"`.

### 1.3 Data Volume, Permissions, and Read-Only Rootfs

- The container runs as non-root `nonroot` UID/GID `65532`, with a read-only root filesystem (`read_only: true`), `no-new-privileges`, and only a `/tmp` tmpfs plus the `/data` volume writable.
- The default SQLite database is `/data/relaymux.db` inside the named volume `relaymux_data`, using WAL mode (expect `relaymux.db`, `relaymux.db-wal`, and `relaymux.db-shm` while running).
- If you replace the named volume with a host bind mount, pre-create it with matching ownership so UID `65532` can write:

```bash
sudo mkdir -p ./data
sudo chown -R 65532:65532 ./data
sudo chmod 0750 ./data
```

Then mount `./data:/data` in your Compose override. Logs stream with `docker compose logs -f relaymux`. `docker compose down` stops the stack without deleting volumes; `docker compose down -v` deletes `relaymux_data` and `relaymux_pgdata` and requires a confirmed backup.

### 1.4 Optional Modal Compute

Use the release's production Compose file and the same versioned Compute image for the gateway and launcher. The launcher requires Docker Engine 27 or later and holds the daemon socket. Each job runs as UID 65532 with a private working directory. The gateway mounts only the launcher control socket.

Set the following values in the protected production Compose environment, replacing VERSION with the release number.

```dotenv
RELAYMUX_IMAGE=ghcr.io/relaymux/relaymux:VERSION-compute
RELAYMUX_COMPUTE_ENABLED=true
```

Apply the gateway and launcher together on install and upgrade:

```bash
docker compose --profile compute pull relaymux compute-launcher
docker compose --profile compute up -d --no-build relaymux compute-launcher
```

The dashboard updater currently replaces only the gateway container. Use the paired Compose rollout for this installation. In Admin → Compute, enter the Workspace ID shown in parentheses by `modal token info` and the exact environment name. A bound target is immutable. Use a separate connection for a different target.

For a source build, set `RELAYMUX_DOCKER_TARGET=runtime-compute` and a local `RELAYMUX_IMAGE` tag in the checkout's `.env`, then run `docker compose build relaymux` and `docker compose up -d --no-build --pull never relaymux`. Configure Modal deployment credentials in Admin → Compute.

---

## 2. PostgreSQL 16 and External `paymux` Integration

### 2.1 Switch to PostgreSQL (`--profile postgres`)

The `postgres` service is behind the `postgres` Compose profile and publishes no host ports. It deliberately has no default password: starting the profile with an empty `POSTGRES_PASSWORD` fails fast.

In `.env`:

```dotenv
POSTGRES_DB=relaymux
POSTGRES_USER=relaymux
POSTGRES_PASSWORD=<strong-random-password>
RELAYMUX_DB_DRIVER=postgres
RELAYMUX_DB_DSN=postgres://relaymux:<strong-random-password>@postgres:5432/relaymux?sslmode=disable
```

Start and verify:

```bash
docker compose --profile postgres up -d --wait postgres
docker compose --profile postgres up -d --wait relaymux
docker compose exec relaymux /usr/local/bin/relaymux healthcheck
```

The DSN must be a valid PostgreSQL URL (validated at startup). RelayMux applies its embedded migrations automatically on startup and `/health` reports `"database":"postgres"` once the connection succeeds. There is no `depends_on` edge to the profiled database service, so start PostgreSQL first (or rely on `restart: unless-stopped` to retry until it accepts connections).

### 2.2 Wire an Externally Deployed `paymux`

RelayMux never bundles payment SDKs or processor credentials; `paymux` runs as its own private stack.

1. **Attach both stacks to the same private network.** This Compose project creates `${RELAYMUX_NETWORK_NAME:-relaymux_net}`. From the external `paymux` project, declare it as an external network (or connect the container directly):

   ```yaml
   # in the paymux compose project
   networks:
     relaymux_net:
       external: true
       name: relaymux_net
   ```

   ```bash
   # alternative
   docker network connect relaymux_net <paymux-container>
   ```

2. **Discover the subnet and allowlist only that subnet for RelayMux egress.** RelayMux outbound calls go through its SSRF-guarded egress layer, which blocks loopback and private destinations by default:

   ```bash
   docker network inspect relaymux_net -f '{{(index .IPAM.Config 0).Subnet}}'
   # Example: 172.18.0.0/16
   ```

   Set `RELAYMUX_EGRESS_ALLOW_CIDRS=172.18.0.0/16` in `.env` using the actual discovered subnet (comma-separated CIDRs are supported), then recreate the `relaymux` service. Keep the allowlist as narrow as possible.

3. **Configure Admin settings.** Open the Admin Console (or call `PUT /api/v1/admin/settings` with the current settings `revision` plus the required `base_currency`, `margin_floor_bps`, and `sync_fx` fields): enable `paymux`, set `endpoint` to the paymux base URL on the private network (for example `http://paymux:8090`; RelayMux posts checkouts to `<endpoint>/v1/checkouts` with a 15s timeout), and set the shared HMAC `secret`. Secrets are encrypted at rest and masked on `GET`.

4. **Webhook from paymux to RelayMux.** Configure paymux to deliver signed payment events to:

   ```text
   POST https://<gateway-host>/api/v1/payments/paymux/webhook
   ```

   (or `http://relaymux:8080/api/v1/payments/paymux/webhook` over the private network). Required headers are `X-Paymux-Event-Id`, `X-Paymux-Timestamp`, and `X-Paymux-Signature: v1=<hex(HMAC-SHA256(secret, timestamp + "." + raw_body))>`. RelayMux rejects signatures with clock skew beyond 300 seconds and deduplicates replays by event ID.

---

## 3. HTTPS Reverse Proxy with SSE Streaming Protection

Terminate TLS at Nginx or Caddy on the same host and proxy to `127.0.0.1:8080`. RelayMux resolves white-label branding from `Host` with `X-Forwarded-Host` preferred, builds API base URLs from `X-Forwarded-Proto`, and marks session cookies `Secure` when TLS terminates upstream (`X-Forwarded-Proto: https`). Preserve these headers.

`RELAYMUX_TRUSTED_PROXY_CIDRS` defaults to empty. RelayMux then uses the socket peer address and ignores `X-Forwarded-For` and `X-Real-IP`. This address drives authentication rate limits, session records, audit entries, and API key `allowed_ips` checks.

When Nginx or Caddy and RelayMux run on the same host and connect directly over loopback, set `RELAYMUX_TRUSTED_PROXY_CIDRS=127.0.0.1/32,::1/128`. With Docker port publishing or a containerized proxy, use the exact proxy peer IPs that reach the RelayMux container. Keep the list narrow and restrict direct access to the backend port. The setting accepts comma-separated IPv4 or IPv6 addresses and CIDRs. An invalid entry prevents startup.

Once the socket peer matches the list, RelayMux walks `X-Forwarded-For` from right to left and selects the first address outside the trusted proxy ranges. It falls back to a valid `X-Real-IP` and then the socket peer. At the public edge, overwrite incoming forwarding headers with the observed client address. When using an upstream proxy chain, configure trust at each hop before passing the chain onward.

### 3.1 Nginx

Use [nginx.conf.example](../deploy/nginx.conf.example) from the bundle or checkout. Replace the example hostname and set the certificate and private key paths. The template redirects HTTP to HTTPS and sets a 64 MiB upload limit, a 600-second proxy read timeout, and immediate SSE forwarding. Run the commands from the extracted bundle or use `deploy/nginx.conf.example` from a checkout.

```bash
sudo install -m 0644 nginx.conf.example /etc/nginx/conf.d/relaymux.conf
sudo nginx -t
sudo systemctl reload nginx
```

### 3.2 Caddy

Add the site block from [Caddyfile.example](../deploy/Caddyfile.example) to your Caddyfile and replace the example hostname. Point its public DNS to the host and allow inbound TCP ports 80 and 443 for automatic HTTPS. The template passes `X-Real-IP` and flushes SSE without waiting for a buffer.

```bash
sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
sudo systemctl reload caddy
```

---

## 4. S3/R2 Media Custody and Automated Backups / Restore Drills

### 4.1 Configure Buckets in the Admin Console

S3 credentials and endpoints are **not** environment variables. Configure them through the Admin Console or `PUT /api/v1/admin/settings`; they are encrypted at rest using `RELAYMUX_SECRET_KEY`, and `GET /api/v1/admin/settings` returns `has_secret` without exposing the secret value. Omitting `secret_access_key` on update preserves the stored secret.

- `media_s3` (multimodal media custody): `enabled`, `endpoint` (for example `https://<account_id>.r2.cloudflarestorage.com` or AWS/MinIO endpoint), `region` (defaults to `auto`), `bucket`, `prefix`, `access_key_id`, `secret_access_key`, `force_path_style` (enable for R2/MinIO path-style addressing), `signed_url_ttl_sec`, `retention_days`, `max_stage_bytes`.
- `backup_s3` (database backups): same connection fields plus `schedule_hours`. The background scheduler ticks every 15 minutes and runs only when `enabled` is true and `schedule_hours > 0`, skipping while the latest run is newer than the configured interval. Set `schedule_hours=0` to allow manual-only backups.

Media objects are staged into the private bucket and customers receive short-lived HMAC-signed RelayMux `/v1/media/{id}` URLs, never upstream vendor URLs. Self-hosted S3/MinIO endpoints on private networks are subject to the same fail-closed egress SSRF policy as paymux; allowlist only the required subnet via `RELAYMUX_EGRESS_ALLOW_CIDRS`.

### 4.2 Manual Backup Triggers and History

Use the Admin Console or an authenticated admin session (cookie + CSRF token):

```bash
# Trigger a manual backup (201 Created with the run record)
curl -fsS -X POST -H "Content-Type: application/json" -d '{}' \
  -b cookies.txt -H "X-CSRF-Token: $CSRF" \
  https://gateway.example.com/api/v1/admin/ops/backups/run

# List recent runs ({"data":[...]}, optional ?limit=25 up to 200)
curl -fsS -b cookies.txt \
  "https://gateway.example.com/api/v1/admin/ops/backups?limit=25"
```

Each run record reports `id`, `trigger` (`manual` or `scheduled`), `storage_key`, `size_bytes`, `sha256`, `status` (`running`, `completed`, or `failed`), `error`, and timestamps.

- **SQLite:** snapshots are created atomically with `VACUUM INTO` and uploaded as `backups/sqlite-<UTC-timestamp>-<run-id>.db` (`application/x-sqlite3`) with SHA-256 verification.
- **PostgreSQL:** exports a repeatable-read, read-only logical snapshot of core gateway tables as `backups/pg-<UTC-timestamp>-<run-id>.json.gz` (`application/gzip`) with SHA-256 verification. For full-fidelity disaster recovery and before upgrades, also take `pg_dump` (below).

### 4.3 SQLite Restore Drill

1. Download the object identified by `storage_key` from the `backup_s3` bucket to an operator host.
2. Verify the SHA-256 against the run record:

   ```bash
   sha256sum backups/sqlite-<timestamp>-<run-id>.db
   # Must equal the run's "sha256" value from GET /api/v1/admin/ops/backups.
   ```

3. Verify SQLite file integrity before touching production:

   ```bash
   sqlite3 sqlite-<timestamp>-<run-id>.db 'PRAGMA integrity_check;'
   # Expected output: ok
   ```

4. Stop RelayMux and keep the current database as a rollback copy, then place the verified snapshot at `/data/relaymux.db`. Remove stale WAL sidecar files because the snapshot is a standalone database file, and ensure UID/GID `65532:65532` ownership. With the default Compose project name (checkout directory `relaymux`), the named volume is `relaymux_relaymux_data`; confirm yours with `docker volume ls`:

   ```bash
   docker compose stop relaymux
   docker run --rm -v relaymux_relaymux_data:/data -v "$PWD":/restore alpine:3.20 sh -c '
     cp /data/relaymux.db /data/relaymux.db.pre-restore &&
     rm -f /data/relaymux.db-wal /data/relaymux.db-shm &&
     cp /restore/sqlite-<timestamp>-<run-id>.db /data/relaymux.db &&
     chown 65532:65532 /data/relaymux.db && chmod 0600 /data/relaymux.db'
   docker compose start relaymux
   docker compose exec relaymux /usr/local/bin/relaymux healthcheck
   ```

5. Sign in and verify models, users, and recent audit/usage records. Restore is operator-driven; the HTTP API exposes backup trigger/list endpoints only.

### 4.4 PostgreSQL Restore Drill

- **On-host full backup with `pg_dump` (recommended for DR):**

  ```bash
  docker compose --profile postgres exec -T postgres \
    pg_dump -U relaymux -d relaymux --format=custom > relaymux-$(date -u +%Y%m%dT%H%M%SZ).dump
  sha256sum relaymux-*.dump > relaymux-$(date -u +%Y%m%dT%H%M%SZ).dump.sha256
  ```

  Restore into a fresh/clean database while RelayMux is stopped:

  ```bash
  docker compose stop relaymux
  docker compose --profile postgres exec -T postgres \
    psql -U relaymux -d postgres -c 'DROP DATABASE IF EXISTS relaymux;' -c 'CREATE DATABASE relaymux;'
  docker compose --profile postgres exec -T postgres \
    pg_restore -U relaymux -d relaymux --no-owner /backup/relaymux-<timestamp>.dump
  docker compose --profile postgres start relaymux
  docker compose --profile postgres exec relaymux /usr/local/bin/relaymux healthcheck
  ```

  (Copy or pipe the dump into the container for `pg_restore`, or restore into a staging PostgreSQL 16 service first and point a staging RelayMux at it before promoting.)

- **Built-in logical S3 snapshots:** download `backups/pg-<timestamp>-<run-id>.json.gz`, verify `sha256sum`, confirm gzip integrity with `gzip -t`, and validate it decompresses to a JSON snapshot (`version`, `driver: "postgres"`, `exported_at`, `tables`). There is no automatic PostgreSQL restore API; treat these snapshots as a secondary export and perform full restores with `pg_dump`/`pg_restore`. Run a restore drill on staging before every major upgrade.

---

## 5. Upgrade, Graceful Drain, and Rollback

### 5.1 Graceful Shutdown Behavior

- On `SIGTERM` (Docker `stop`/`up`/`down`), RelayMux stops accepting new connections and waits for in-flight requests, including active SSE streams, up to `RELAYMUX_SHUTDOWN_TIMEOUT_SEC` (default `15`, clamped at `120`).
- Compose sets `stop_grace_period: 30s` and the image declares `STOPSIGNAL SIGTERM`. If you raise `RELAYMUX_SHUTDOWN_TIMEOUT_SEC` above `30`, raise `stop_grace_period` above it so Docker does not send `SIGKILL` early.
- The HTTP server keeps `WriteTimeout = 0`; 600s reverse-proxy read timeouts and buffering-off settings protect long streams.

### 5.2 Native Linux Installation and Upgrade (systemd)

On a Linux amd64 or arm64 host with systemd, run `install.sh` from the verified deployment bundle (`relaymux-deploy-linux.tar.gz`) or directly from a pinned release tag in the repository. It downloads the matching release, verifies SHA-256 against `checksums.txt`, and starts the gateway as the dedicated `relaymux` user. The host needs Bash, curl, coreutils, util-linux, and the standard system account-management utilities.

```bash
# Quick install from a pinned release tag
curl -fsSL https://raw.githubusercontent.com/RelayMux/relaymux/v0.1.1/deploy/install.sh | sudo bash -s -- --version v0.1.1

# Or run install.sh from the verified relaymux-deploy-linux.tar.gz bundle (Section 1)
bash install.sh --help
sudo bash install.sh --version v0.1.1
sudo systemctl status relaymux
sudo journalctl -u relaymux -f
```

For a native gateway using Modal Compute, install Docker Engine 27 or later and run the installer from the desired release with `--with-modal-runner`. It installs the matching image and a separate `relaymux-compute.service` systemd unit. Run the same installer option after upgrading the gateway to update the launcher. Configure the workspace ID, environment and credentials in Admin → Compute.

The binary is `/opt/relaymux/bin/relaymux`. SQLite, its generated key, and upgrade backups live in `/var/lib/relaymux`. On a fresh install the service binds to `127.0.0.1:8080`. The installer generates a 32-byte random setup token and saves it as 64 hexadecimal characters in `/etc/relaymux/relaymux.env` with mode `0600`. Open `http://127.0.0.1:8080/setup`, read the `RELAYMUX_SETUP_TOKEN` value locally with `sudo grep '^RELAYMUX_SETUP_TOKEN=' /etc/relaymux/relaymux.env`, and enter it in the setup wizard. For setup from another machine, use `ssh -L 8080:127.0.0.1:8080 <user>@<host>` and the same local URL. After initialization, remove the setup token from the environment file and restart the service.

In **Ops & Audit → System Upgrade**, review the release notes, keep the backup option selected, and choose **Upgrade now**. When TOTP is enabled, enter a current six-digit code. The server creates a local SQLite snapshot under `/var/lib/relaymux/backups` and also runs the configured S3 backup when enabled. It verifies the download and runs a version preflight before replacing the executable. The service drains and restarts. If the new process fails its 30-second health check during a pending upgrade, the guard verifies and restores the retained binary. Use **Roll back to the previous version** when the console reports that a verified previous binary is available. For Compute installations, align the launcher image with the restored gateway release before running the next control-plane task.

Run `sudo bash install.sh --uninstall` to stop and disable the service and remove its unit and executables. The data and environment file are retained for reinstalls. Pass `--with-modal-runner` when reinstalling a gateway that uses Compute. After taking any required backup, use `sudo bash install.sh --uninstall --purge` to also delete `/var/lib/relaymux` and `/etc/relaymux/relaymux.env`.

### 5.3 Docker Compose Upgrade

**Docker manual** is the default mode. In **Ops & Audit → System Upgrade**, choose **Create pre-upgrade backup**, wait for it to complete, then copy the versioned Compose command. For SQLite, the local snapshot is created under `/data/backups`. Keep an independent `pg_dump` before upgrading PostgreSQL.

For a manual change to a specific release, pin the image in `.env`, then update the gateway service.

```dotenv
RELAYMUX_IMAGE=ghcr.io/relaymux/relaymux:0.1.1
# Or pin to ghcr.io/relaymux/relaymux@sha256:<manifest-digest>.
```

```bash
docker compose pull relaymux
docker compose up -d --no-build relaymux
docker compose logs --tail=100 relaymux
docker compose exec relaymux /usr/local/bin/relaymux version
docker compose exec relaymux /usr/local/bin/relaymux healthcheck
```

To enable **Docker Updater** for the base or Compute gateway, generate a separate random secret with `openssl rand -hex 32` and set `RELAYMUX_UPDATER_SECRET` in the protected `.env`. Keep the default internal endpoint `http://updater:8090`. The standalone Compose file pulls the helper from GHCR. Pin `RELAYMUX_UPDATER_IMAGE` to a tested helper. Compute requires a helper whose internal `/health` returns `"preserves_compute":true`. This helper accepts update requests from existing gateways, including v0.1.3. If you use a custom project name, keep `COMPOSE_PROJECT_NAME` consistent so the helper can identify its gateway.

```bash
docker compose --profile updater pull updater
docker compose --profile updater up -d --no-build --no-deps relaymux updater
```

For a persistent image selection, use the supplied updater service's `./updater-state:/state` mount and `RELAYMUX_UPDATER_PIN_DIR=/state`. Create `updater-state/gateway-image.yml` once, using the exact current gateway image. For example, an existing v0.1.3 Compute installation starts with:

```yaml
services:
  relaymux:
    image: ghcr.io/relaymux/relaymux:0.1.3-compute
```

On Linux, append `:updater-state/gateway-image.yml` to the project's `COMPOSE_FILE` in its protected `.env` (for example, `COMPOSE_FILE=docker-compose.prod.yml:updater-state/gateway-image.yml`). Use that same file list for future Compose commands. Include `updater` in the project's enabled profiles alongside existing profiles. The helper reads the running image's build defaults, pulls the matching versioned image, and replaces the override atomically after the replacement passes its health check. A failed health check preserves the previous pin and restores the previous container. Reboot and Compose recreation use the recorded version.

With the repository's source Compose file, run `docker compose --profile updater build updater` to build the helper locally before starting it.

The helper listens on the Compose network without a published host port. It authenticates gateway requests and limits image changes to the RelayMux image and its own project's gateway container. The gateway keeps the read-only root filesystem, UID/GID `65532`, and `no-new-privileges`. The helper alone mounts the Docker socket, which grants it Docker Engine control. If the replacement fails the helper's 30-second health check, the helper restores the previous container.

After either Docker upgrade path, verify that `/health` reports the target version with `status: "ok"` and confirm the image selected by `docker compose config --images`. For installations using manual updates without the managed override, persist the new image tag or digest in `.env`. Check the Portal and Admin, and confirm a keyless call to `/v1/chat/completions` returns `401` on the initialized gateway. Plan for a brief interruption on a single-node deployment and keep a single gateway writer per SQLite database.

### 5.4 Operator Rollback and Data Restore

1. For Docker, set `RELAYMUX_IMAGE` in `.env` to the previous immutable tag or digest. For systemd, use the Admin rollback action when available.
2. Binary and container rollback restore the application version. If a release applied incompatible schema changes, stop RelayMux and restore the pre-upgrade data and original key before returning to the previous version. Use the SQLite or PostgreSQL restore drill in Section 4.
3. For Docker, pull and start the previous image.

   ```bash
   docker compose pull relaymux
   docker compose up -d --no-build relaymux
   docker compose exec relaymux /usr/local/bin/relaymux version
   docker compose exec relaymux /usr/local/bin/relaymux healthcheck
   ```

4. Verify `/health` and data integrity after rollback. Record post-merge failures in [LESSONS.md](../LESSONS.md).

---

## 6. Production Security Checklist

- [ ] Set `RELAYMUX_ENV=production` and back up the auto-generated key file or original explicit key. Keep key files and environment files protected with mode `0600`.
- [ ] Container runs as UID/GID `65532` (`nonroot`) with `read_only: true`, `no-new-privileges`, no `curl`/`wget`/Node/npm in the runtime image, and only `/data` plus a `noexec,nosuid` `/tmp` tmpfs writable.
- [ ] If you used unattended bootstrap or an initial setup token, remove `RELAYMUX_ADMIN_EMAIL`, `RELAYMUX_ADMIN_PASSWORD`, and `RELAYMUX_SETUP_TOKEN` after completing setup. Recreate the container or restart the systemd service to apply the changes.
- [ ] Enable Admin TOTP 2FA in the Admin Console (Settings → Admin TOTP 2FA; backed by `POST /api/v1/admin/auth/totp/setup` and `/api/v1/admin/auth/totp/enable`). Subsequent admin logins require the 6-digit code.
- [ ] Bind RelayMux to `127.0.0.1` (`RELAYMUX_BIND`) and publish only the HTTPS reverse proxy; preserve `Host`, `X-Forwarded-Host`, and `X-Forwarded-Proto` so white-label SSR branding, API base URLs, and `Secure` cookies are correct. PostgreSQL publishes no host port.
- [ ] Leave `RELAYMUX_TRUSTED_PROXY_CIDRS` empty for direct traffic. For same-host Nginx or Caddy connecting directly over loopback, set `127.0.0.1/32,::1/128`. On a container bridge, trust only the observed proxy peers and verify that session records and key IP restrictions use the real client address.
- [ ] Enter `media_s3`, `backup_s3`, and `paymux` HMAC secrets through the Admin Console / `PUT /api/v1/admin/settings` so they are encrypted at rest; never bake payment processor credentials or S3 keys into images, Compose files, or `.env`. Keep `paymux` externally deployed.
- [ ] Keep `RELAYMUX_EGRESS_ALLOW_CIDRS` empty unless a private-network integration (paymux or self-hosted S3) requires a narrowly scoped subnet; the default egress policy is fail-closed SSRF protection.
- [ ] Enable scheduled S3 backups (`backup_s3.schedule_hours > 0`) with least-privilege bucket credentials, restrict bucket access, periodically verify SHA-256 records and run a restore drill; note that paymux webhook replay is idempotent and rejects clock skew over 300s.
- [ ] Pin production images by version tag or digest, review build provenance, patch the Docker host regularly, monitor `/health` (HTTP `503` + `degraded` alerts on database ping failure), and review container logs/audit logs.

---

## 7. Day-2 External Agent Evolution Workflow

RelayMux keeps AI-assisted evolution **outside** CI: GitHub Actions runs deterministic gates only (the `CI Iron Gate` in `.github/workflows/test.yml`, multi-arch container build and smoke verification in `.github/workflows/docker.yml`, tag-driven Linux static binary releases in `.github/workflows/release.yml`, and plugin contract verification in `.github/workflows/plugins-verify.yml`) with **zero LLM calls**.

1. **Maintainer-hosted Agent environment.** Run a coding/review Agent (for example local OpenCode or a dedicated VPS checkout) under the maintainer's control. Configure model providers/secrets in that Agent host's own configuration — never in the repository or CI. Optionally point the Agent's OpenAI-compatible base URL at the maintainer's own deployed RelayMux gateway (`https://<gateway-host>/v1`) with a scoped virtual key (`sk-rm-*`), so Agent model usage is budgeted, rate-limited, and audited by RelayMux itself. Treat that key as a host secret.
2. **Bootstrap and resume sessions.** External agents read `AGENTS.md` as the single universal entry index (there is intentionally no `CLAUDE.md`), warm the sandbox once with `.agents/setup` (skips Playwright downloads with `RELAYMUX_SKIP_PLAYWRIGHT_INSTALL=1`), and run `.agents/resume` each session. `resume` prints branch/HEAD/dirty status and the `LESSONS.md` cursor, checks toolchains, hydrates `web/node_modules` only if missing, and runs fast Go archtest/LOC/i18n checks (skip with `RELAYMUX_RESUME_QUICK=1`).
3. **Lessons review cursor and 3-day promotion loop.** `LESSONS.md` starts with `<!-- reviewed-through: d02f78f (2026-12-16) -->`. A nightly/weekly review Agent reads only commits after that cursor, and appends a dated entry (Symptom, Root Cause, Structural Fix, Occurrences) whenever a merged commit caused rework, a CI failure, or a production defect. When the same mistake class recurs on 3 distinct days, promote it out of `LESSONS.md` into `docs/code-standards.md` and encode it as an automated check (Go test, ESLint rule, script, or CI step). After review, advance the cursor SHA/date in the same PR.
4. **PR governance.** Agents open branches and pull requests; they never push to `main` directly. Human maintainers review any diff touching `.github/CODEOWNERS` redlines (`internal/ledger/`, `internal/auth/`, `internal/egress/`, `migrations/`, `internal/router/`, `internal/archtest/`, `.github/`, `LICENSE`, `AGENTS.md`, `docs/ROADMAP.md`, `docs/code-standards.md`) and apply the "look for harm first" checklist in [contributors.md](contributors.md) (CI/workflow tampering, hidden egress, credential/environment access, supply-chain risk, license contamination). No unattended auto-merge to `main`. All PRs must pass the `CI Iron Gate` and relevant M4 workflows before merge; plugin pilot PRs remain scoped to `plugins/<adapter>/{plugin.js,manifest.json,contract_test.json}`.
5. **No secrets in agent output.** Agents run against isolated sandboxes without host credentials, never commit `.env` files or real keys, and report evidence from real local commands rather than assumptions.

---

## 8. Same-DC Self-Hosted Guardrails Reference

Run the classifier on a private service reachable from RelayMux. Keep the service off public ingress and allow only the gateway to connect. Use HTTPS or an authenticated private service mesh, and restrict any `RELAYMUX_EGRESS_ALLOW_CIDRS` exception to the classifier's address. Store the moderator's bearer credential in Admin → Guardrails. The gateway sends the selected text and any image URLs or data URIs to this service, so configure the classifier's request logging and retention accordingly.

Changing the moderator's scheme, host, or port clears the stored bearer credential unless you supply a replacement.

### Qwen3Guard-Gen-0.6B with vLLM

Pin a vLLM release and the model revision. An example service command for a host with the model already available is below. Adjust the context limit to the largest request the service should classify.

```bash
vllm serve Qwen/Qwen3Guard-Gen-0.6B \
  --revision "$QWEN_GUARD_REVISION" \
  --host "$GUARD_PRIVATE_IP" --port 8000 --max-model-len 4096
```

Use `openai_chat_guard` with the full `https://guard.example.net/v1/chat/completions` URL and model `Qwen/Qwen3Guard-Gen-0.6B`. Keep the model's moderation chat template. Qwen returns a safety label and category, and **Block Controversial Verdicts** controls the intermediate label. Llama Guard 4 can use the same contract with its moderation chat template. For ShieldGemma, configure the serving endpoint's policy guideline as described in its model card and return a Yes/No decision or normalize it to an unsafe/safe label. Qwen3Guard-Gen and ShieldGemma text deployments should reject requests containing unsupported images so RelayMux can apply its configured failure policy. [vLLM Qwen3Guard recipe](https://docs.vllm.ai/projects/recipes/en/stable/Qwen/Qwen3Guard-Gen.html) · [Qwen model card](https://huggingface.co/Qwen/Qwen3Guard-Gen-0.6B) · [Llama Guard 4 model card](https://huggingface.co/meta-llama/Llama-Guard-4-12B) · [ShieldGemma model card](https://huggingface.co/google/shieldgemma-2b)

### Prompt Guard 2 in a classifier container

Use a pinned container with Transformers, PyTorch, and a volume containing an approved revision of `meta-llama/Llama-Prompt-Guard-2-86M` or `meta-llama/Llama-Prompt-Guard-2-22M`. Load the model once per worker and keep the HTTP service on a private port, for example `8080`. Expose `POST /classify` with the following adapter contract.

| Direction | JSON fields |
| --- | --- |
| Request | `stage` (`pre` or `post`), `text`, `images` (array of URL or data URI strings), `model` |
| Response | `flagged` (boolean), optional `score`, `threshold`, `category`, and `reason` |

Map the model's malicious label or a calibrated malicious-class score to `flagged`. Reject unsupported image input with a non-2xx response. Apply explicit input and context limits in the classifier. In RelayMux choose `custom_classifier`, point it at the full private `/classify` URL, and set the same model name. Prompt Guard 2 classifies prompt attacks. Use a content moderator when you also need general safety categories or image moderation. [Prompt Guard 2 model card](https://huggingface.co/meta-llama/Llama-Prompt-Guard-2-86M)

### Starting settings and verification

Start in shadow mode with `pre_only`, latest-user-only enabled, a 300-second cache TTL, and a 2,000 ms timeout. Use **Test Moderation** with a benign sample and a known policy fixture, then set enforcement and choose `fail_closed` if moderator outages must block eligible requests. Select `pre_and_post_async` for output auditing or `pre_and_post_sync` for synchronous review of non-stream output. Both post modes audit completed streams asynchronously. The audit queue has 256 slots, four workers, and a 256 KiB input limit per job. Over-limit and saturated submissions increment the dropped counter. Use the performance panel to verify audit outcomes and observe latency on your own deployment.

---

## 9. Production CNY → USD Ledger Cutover Runbook

Use this controlled procedure to migrate a locked `CNY` ledger (generation `1`) to a `USD` ledger (generation `2`) with zero schema migrations. All `ledger-*` subcommands refuse implicit default paths, in-memory databases, and nonexistent SQLite files; pass `--db-driver` and `--db-dsn` (or `RELAYMUX_DB_DSN`) explicitly. Ordinary Admin settings continue to block direct `base_currency` edits on locked ledgers.

### 9.1 Pre-Cutover Backup and `backup_id`

Take an atomic full backup while noting its SHA-256 checksum as `--backup-id`. Also back up `RELAYMUX_SECRET_KEY` / `.relaymux.key` separately.

- **SQLite** (local snapshot via `VACUUM INTO`):
  ```bash
  sqlite3 /data/relaymux.db "VACUUM INTO '/backups/relaymux-pre-cutover.db';"
  sha256sum /backups/relaymux-pre-cutover.db
  # Example backup_id: sha256:<64-hex>
  ```
- **PostgreSQL** (`pg_dump` custom format):
  ```bash
  pg_dump -U relaymux -d relaymux -Fc -f /backups/relaymux-pre-cutover.dump
  sha256sum /backups/relaymux-pre-cutover.dump
  ```

### 9.2 Read-Only Preflight and Approval Sheet

Run `ledger-preflight` against the backup copy or read-only replica with the proposed `CNY` per `USD` rate in millionths (`--rate-ppm`, e.g., `7200000` for `1 USD = 7.20 CNY`) and rate evidence (`--rate-source`):

```bash
export RELAYMUX_PREFLIGHT_DSN=/backups/relaymux-pre-cutover.db   # or postgres://...
relaymux ledger-preflight --db-driver sqlite \
  --rate-ppm 7200000 --rate-source "boc-spot-2026-12-26"
```

Confirm before opening the maintenance window:
- `base_currency` is `"CNY"`, `unknown_attempts` is `0`, and `mixed_currency` / `wallet_and_debt_review` issues are resolved.
- Check `checks.key_budget_positive_remainder_below_one_micro`: if nonzero, obtain explicit sign-off to pass `--allow-tiny-budgets` during cutover.
- Record the approval sheet: `batch_id`, `rate_ppm`, `rate_source`, `rate_at` (RFC3339 UTC, not in the future), `operator`, independent `reviewer` (`reviewer != operator`), and `backup_id`.

### 9.3 Maintenance Window: Drain and Freeze

If online payments are enabled, keep the standalone `relaymux payment-inbox` receiver running (`RELAYMUX_PAYMENT_INBOX_FILE`) so signed payment webhooks are safely staged durably while the gateway ledger is frozen and drained once normal mode resumes.

```bash
# Inspect current maintenance state and ledger generation
relaymux ledger-maintenance --db-driver sqlite --db-dsn /data/relaymux.db

# 1) Stop admitting new wallet holds / billable requests
relaymux ledger-maintenance --db-driver sqlite --db-dsn /data/relaymux.db \
  --to draining --batch-id cutover-2026-12-26 --operator op-alice

# 2) Wait for in-flight requests, holds, supplier attempts, and async tasks to finish, then freeze
relaymux ledger-maintenance --db-driver sqlite --db-dsn /data/relaymux.db \
  --to frozen --batch-id cutover-2026-12-26 --operator op-alice
```

`--to frozen` refuses to proceed if any wallet/key/window hold, pending usage, pending supplier attempt, or active async task remains. You can abort back to `normal` with `--to normal` while in `draining` or `frozen` (before cutover).

### 9.4 Export Frozen Manifest and `source_digest`

```bash
relaymux ledger-manifest --db-driver sqlite --db-dsn /data/relaymux.db \
  --rate-ppm 7200000 --rate-source "boc-spot-2026-12-26" > manifest.json
```

Verify `disposition` is `"inventory_only"`, review `checks` and `totals`, and copy the 64-hex `source_digest` from `manifest.json`. Take a final frozen backup right before executing cutover if traffic drained after Section 9.1.

### 9.5 Atomic Cutover Execution

```bash
relaymux ledger-cutover --db-driver sqlite --db-dsn /data/relaymux.db \
  --batch-id cutover-2026-12-26 \
  --source-digest "<64-hex-source-digest>" \
  --rate-ppm 7200000 \
  --rate-source "boc-spot-2026-12-26" \
  --rate-at "2026-12-26T08:00:00Z" \
  --operator op-alice \
  --reviewer rev-bob \
  --backup-id "sha256:<frozen-backup-sha256>"
  # Add --allow-tiny-budgets only when explicitly approved in Section 9.2.
```

`ledger-cutover` runs inside a single atomic transaction: any failure rolls back completely with zero partial commits. Re-running with identical approval parameters is idempotent and returns the stored receipt; changing any parameter returns a conflict error. After commit, the ledger enters `mode="verifying"` at `generation=2` (`USD`).

### 9.6 Read-Only Verification and Release

```bash
# Read-only conservation & receipt check (keeps mode="verifying")
relaymux ledger-verify --db-driver sqlite --db-dsn /data/relaymux.db \
  --batch-id cutover-2026-12-26

# After independent reviewer sign-off, release ledger back to normal mode
relaymux ledger-verify --db-driver sqlite --db-dsn /data/relaymux.db \
  --batch-id cutover-2026-12-26 --release --reviewer rev-bob
```

`ledger-maintenance --to normal` is rejected while in `verifying`; only `ledger-verify --release --reviewer <reviewer>` matching the approval record can reopen traffic.

### 9.7 Post-Cutover Checks and Rollback Boundaries

1. **Smoke checks**: Confirm `GET /api/v1/public/display-currency` returns `"currency":"USD"` and `"generation":"2"`, and `GET /api/v1/public/models` returns `"base_currency":"USD"`. Verify public catalog (`/models`), portal (`/portal/overview`, `/portal/billing`), and admin (`/admin/dashboard`, `/admin/models`) default to `$` and that the topbar `$ / ¥` toggle converts amounts to `≈ ¥...` using the live `USD/CNY` FX quote and persists the preference across reloads. Allow `payment-inbox` to drain queued receipts.
2. **Rollback before release (`verifying` / `frozen`, zero USD traffic)**: Stop the gateway, restore the verified frozen backup from Section 9.1/9.4, restart the gateway, and replay any staged `payment-inbox` receipts.
3. **After release (USD traffic active)**: **Never** restore an old `CNY` backup over live `USD` ledger transactions. Any post-release correction must be executed as forward compensating ledger adjustments.
