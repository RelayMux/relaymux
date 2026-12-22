# RelayMux

**Model-First, White-Label Commercial AI Gateway & Managed Compute Control Plane** — a single static Go binary (`CGO_ENABLED=0`, embedded React 19 SPA) with SQLite/PostgreSQL dual-engine storage, zero-FOUC multi-domain white-label injection, and an embedded Modal Runner for deploying and selling self-hosted GPU models in the same Model-First catalog and billing path.

## Core Capabilities

- **Unified Multi-Protocol LLM & Retrieval Gateway**: Serve OpenAI (`/v1/chat/completions`, `/v1/responses`, `/v1/embeddings`), Anthropic (`/v1/messages`), Gemini (`/v1beta/models/*`), and `/v1/rerank` through a single Model-First catalog with deterministic weighted/failover routing and fail-closed SSRF egress protection.
- **28 Built-in Multimodal Adapters & White-Label Media Custody**: Sync image/audio and 6-state async video/audio/music pipelines (`/v1/images/{generations,edits}`, `/v1/videos`, `/v1/audio/{speech,transcriptions,translations,generations,music}`, `/v1/tasks/{id}`) execute in a bounded sandbox. Generated artifacts are staged to private S3/R2 buckets and served exclusively through short-lived HMAC-signed `/v1/media/{id}` URLs.
- **Commercial Billing, Access Tiers & Monetization**: Exact `int64` fixed-point micro-unit ledger with atomic `Hold/Settle/Release` accounting, item/token/duration pricing, access tiers, and built-in redemption codes (zero bundled payment SDKs), plus optional webhook integration with an external `paymux` checkout service.
- **Optional Managed Compute (Modal)**: Deploy and sell self-hosted image, video, and music models from **Admin → Compute** on the same catalog and billing path. The Modal Runner script is embedded directly inside the `relaymux` binary with no external runner sync required.
- **Production Operations & Safety**: First-run `/setup` wizard, Admin TOTP 2FA, optional pre/post Guardrails (vLLM Qwen3Guard, Prompt Guard 2, or custom classifiers), scheduled S3/R2 backups, and in-app upgrades with automatic health-check rollback.

## Quick Deploy (`v0.1.1`)

Full production instructions (PostgreSQL 16, Nginx/Caddy SSE proxy, S3/R2 media custody & backups, Modal Compute, upgrades, and Guardrails) live in [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md).

### Option A: Docker Compose (Recommended)

Download and verify the deployment bundle from [GitHub Releases](https://github.com/RelayMux/relaymux/releases/tag/v0.1.1):

```bash
tag=v0.1.1
release="https://github.com/RelayMux/relaymux/releases/download/$tag"
curl --fail --location --proto '=https' --proto-redir '=https' --remote-name "$release/checksums.txt"
curl --fail --location --proto '=https' --proto-redir '=https' --remote-name "$release/relaymux-deploy-linux.tar.gz"
grep -E '^[[:xdigit:]]{64} [ *]relaymux-deploy-linux\.tar\.gz$' checksums.txt |
  sha256sum --check --strict && tar -xzf relaymux-deploy-linux.tar.gz

cp .env.example .env
chmod 600 .env
# Set RELAYMUX_IMAGE=ghcr.io/relaymux/relaymux:0.1.1 in .env (or :0.1.1-compute for Modal Compute)
docker compose -f docker-compose.prod.yml up -d
```

- Switch to PostgreSQL 16 anytime with `--profile postgres` (see [docs/DEPLOYMENT.md §2](docs/DEPLOYMENT.md#2-postgresql-16-and-external-paymux-integration)).
- Enable Modal Compute with `ghcr.io/relaymux/relaymux:0.1.1-compute` (see [docs/DEPLOYMENT.md §1.4](docs/DEPLOYMENT.md#14-optional-modal-compute)).

### Option B: Native Linux (`systemd`, amd64 / arm64)

Run the pinned installer directly (downloads the matching release binary, verifies SHA-256 against `checksums.txt`, configures `/etc/relaymux/relaymux.env`, and starts `relaymux.service` on `127.0.0.1:8080`):

```bash
curl -fsSL https://raw.githubusercontent.com/RelayMux/relaymux/v0.1.1/deploy/install.sh | sudo bash -s -- --version v0.1.1
```

Add `--with-modal-runner` to provision the Python/Modal runtime for native Compute, or run `install.sh` from the verified `relaymux-deploy-linux.tar.gz` bundle (see [docs/DEPLOYMENT.md §5.2](docs/DEPLOYMENT.md#52-native-linux-installation-and-upgrade-systemd)). Subsequent upgrades run directly from **Admin → Ops & Audit → System Upgrade**.

### First-Run Setup

1. Open `http://127.0.0.1:8080/setup` (for a remote host, tunnel locally with `ssh -L 8080:127.0.0.1:8080 <user>@<host>`).
2. If prompted for the setup token (native `systemd` install), read it on the host with `sudo grep '^RELAYMUX_SETUP_TOKEN=' /etc/relaymux/relaymux.env`.
3. Create the initial administrator account, configure site settings, and remove `RELAYMUX_SETUP_TOKEN` before exposing behind Nginx or Caddy over HTTPS.

### Release Artifacts

Each [GitHub Release](https://github.com/RelayMux/relaymux/releases) ships 4 artifacts alongside multi-arch GHCR images:

| Artifact | Purpose |
| :--- | :--- |
| `relaymux-linux-amd64` / `relaymux-linux-arm64` | Static single Linux binary with embedded SPA & Modal Runner |
| `relaymux-deploy-linux.tar.gz` | `install.sh`, `docker-compose.prod.yml`, `.env.example`, Nginx/Caddy templates |
| `checksums.txt` | SHA-256 manifest used by `install.sh` and Admin one-click upgrades |
| `ghcr.io/relaymux/relaymux:<ver>` | Multi-arch (`amd64`/`arm64`) images: `<ver>`, `<ver>-compute`, `<ver>-updater` |

## Local Development

Requires Go (see [go.mod](go.mod)), Node.js, and `pnpm`.

```bash
# 1. Build the physically split frontend surfaces (docs / portal / setup / admin)
cd web
pnpm install
pnpm run build
cd ..

# 2. Run the single Go gateway binary with SQLite out of the box
go run ./cmd/server serve --addr 127.0.0.1:8080 --db-driver sqlite --db-dsn ./relaymux.db
```

Key endpoints:

- `GET /health` — Readiness & database ping probe
- `GET /api/v1/brand` — Active host white-label configuration
- `GET /llms.txt` & `GET /openapi.json` — Host-branded machine-readable discovery
- `/setup` · `/docs` · `/portal` · `/admin` — Physically split SPA surfaces with zero-FOUC server-side brand & theme injection

Core verification commands:

```bash
go test -count=1 ./...
go run ./cmd/adapter-cli verify ./plugins/
```

See [AGENTS.md](AGENTS.md) for the full frontend lint, white-label leak scan, i18n parity, and Playwright E2E gate commands.

## Documentation & Governance

- [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) — Production deployment, PostgreSQL 16, Nginx/Caddy SSE proxy, S3/R2 backups, Modal Compute, upgrades & Guardrails
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — Ten-module, six-layer DAG architecture and Model-First schema
- [docs/ROADMAP.md](docs/ROADMAP.md) — Milestone roadmap and acceptance gates
- [docs/DESIGN.md](docs/DESIGN.md) — Visual design system, Ink & Volt / Cloud & Grape themes, and semantic tokens
- [plugins/README.md](plugins/README.md) — Built-in multimodal adapters, provider route guides, and `adapter-cli` authoring rules
- [docs/subsystems/README.md](docs/subsystems/README.md) — Subsystem specifications and merge tiers
- [docs/subsystems/m8-managed-compute.md](docs/subsystems/m8-managed-compute.md) — Managed Compute architecture and Modal Runner contract
- [docs/code-standards.md](docs/code-standards.md) — Permanent Go, React, and testing standards
- [docs/contributors.md](docs/contributors.md) — Issue-first intake and security checklist
- [AGENTS.md](AGENTS.md) — Agent operating guide and verification commands
- [LESSONS.md](LESSONS.md) — Distilled rework log (3-day promotion loop)

## License

Dual-licensed under **GNU AGPL-3.0 with Section 7 Additional Terms** (Community Edition) and the **RelayMux Commercial White-Label License**. See [LICENSE](LICENSE).
