# M4 Hard Specification · Linux & Docker Production Distribution

**Status:** Implemented (`a0a55fd`) | **Prerequisite:** M3 (`650bd0a`).

---

## 1. Architecture Review Findings Addressed in M4

- **`cmd/server/main.go` boot gaps**: default `version` is stale (`0.2.0-m1`); `RELAYMUX_SECRET_KEY` silently falls back to the development constant (`internal/store/crypto.go:28`); `SIGTERM` graceful drain is hardcoded to `5s`; and no `version` / `healthcheck` subcommands exist for `curl`-less containers.
- **Near-limit LOC awareness**: `internal/multimodal/poller.go` (`559 LOC`) and `internal/pluginrt/runtime.go` (`558 LOC`) are close to the `600 LOC` ceiling — do not touch unless splitting cleanly. M4 changes stay scoped to `cmd/server`, Docker/Compose, CI workflows, `.agents`, and `docs`.

## 2. Proposed Decisions (D1–D5, Magpie-Aligned)

### D1 · Production Boot Hardening (`cmd/server`)
- Add subcommands: `serve` (default), `version` (prints ldflags-injected version, commit, build time), and `healthcheck [--url http://127.0.0.1:8080/health]` (zero-`curl` HTTP probe exiting `0`/`1`).
- Add `RELAYMUX_ENV` (`development` default | `production`): in `production`, **fail fast** when `RELAYMUX_SECRET_KEY` is missing or `< 32` bytes; in `development`, emit a clear startup warning if unset.
- Make graceful `SIGTERM` drain timeout configurable via `RELAYMUX_SHUTDOWN_TIMEOUT_SEC` (default `15`, clamped max `120`) to protect active SSE streams; keep `http.Server.WriteTimeout = 0` so long-lived SSE responses are never killed.

### D2 · Magpie-Grade Multi-Stage Linux `Dockerfile` & Compose
- Multi-stage `Dockerfile`: Node 22 + pnpm builds `web/dist` → Go 1.27 builds `CGO_ENABLED=0 -trimpath -ldflags "-s -w -X main.version=${VERSION}"` → minimal Debian slim (or alpine) runtime with `ca-certificates` and `tzdata`, non-root user `nonroot` UID `65532` (Magpie convention for clean volume permissions), `COPY --link` for stable cacheable layers, writable `/data` volume (`RELAYMUX_DB_DSN=/data/relaymux.db`), and `HEALTHCHECK CMD ["/usr/local/bin/relaymux", "healthcheck"]`; no `curl`, `wget`, Node, or npm baked into the final image.
- Ship `.dockerignore`, `docker-compose.yml` (default SQLite single-node; `--profile postgres` adds PostgreSQL 16 with optional external `paymux` private network wiring and `RELAYMUX_EGRESS_ALLOW_CIDRS`), and `.env.example`.

### D3 · Magpie-Grade GitHub Release & Docker Workflows (Zero LLM in CI)
- **`.github/workflows/docker.yml`**: triggered on push to `main`, `v*` tags, PRs touching `Dockerfile` / `.dockerignore` / `docker.yml`, and `workflow_dispatch`. Uses native `ubuntu-24.04` (`linux/amd64`) and `ubuntu-24.04-arm` (`linux/arm64`) runners (no QEMU); sets `SOURCE_DATE_EPOCH=0` + `rewrite-timestamp=true` for reproducible layer digests; **boots the real built container for live smoke tests** (`/health`, SSR `window.__BRAND__`, keyless `401` on `/v1/chat/completions`, `docker exec ... relaymux healthcheck`); pushes per-arch digests to `ghcr.io/<owner>/relaymux`; merges the multi-arch manifest (`main` → `:edge`, `v*` → `:X.Y.Z` + `:X.Y` + `:latest`); and attaches `actions/attest-build-provenance`.
- **`.github/workflows/release.yml`**: triggered on `v*` tags; builds `web/dist`, compiles `linux/amd64` and `linux/arm64` static `CGO_ENABLED=0` binaries (`relaymux` + `adapter-cli`), generates `checksums.txt`, and publishes a GitHub Release with build provenance attestation.
- **`.github/workflows/plugins-verify.yml`**: triggered on PRs touching `plugins/**`; runs `go run ./cmd/adapter-cli verify ./plugins/` and `go test -count=1 ./internal/pluginrt/... ./cmd/adapter-cli/...`.
- **Zero LLM in CI**: GitHub Actions runs deterministic tests, real container smoke checks, reproducible Docker/binary releases, and `plugins/*` contract checks only. Coding/review/nightly-lessons Agents run on the maintainer's own local/VPS host where model/API keys are configured (or point at the owner's deployed RelayMux gateway).

### D4 · Magpie-Aligned External Agent Evolution Harness (No `CLAUDE.md`)
- Keep `AGENTS.md` as the single universal entry index; add **no `CLAUDE.md`**.
- Add a `<!-- reviewed-through: <sha> (<date>) -->` review cursor header to `LESSONS.md` so external nightly/weekly review Agents audit only new commits cleanly and promote 3-day recurring mistakes into `docs/code-standards.md` + Guard Tests.
- Upgrade `.agents/setup` (renamed/aliased alongside `.agents/setup.sh` or cleanly standardized) and add `.agents/resume`, following Magpie's idempotent sandbox warmup + toolchain check pattern.

### D5 · Production & Day-2 Operations Runbook (`docs/DEPLOYMENT.md`)
- Covers: one-command Docker Compose deployment (SQLite vs PostgreSQL + external `paymux`); Nginx/Caddy HTTPS reverse proxy (`proxy_buffering off` for SSE + `X-Forwarded-Proto` / `X-Forwarded-Host`); S3/R2 media & automated backup/restore drill; zero-downtime upgrade/rollback; and the **Day-2 Agent Evolution workflow** (owner runs local OpenCode / VPS Agent against the repo, configures models in the Agent host or routes through their own deployed RelayMux gateway, and reviews PRs via `CODEOWNERS` + `CI Iron Gate`).

---

## 3. Planned Deliverables (File Map)

| Path | Purpose |
| :--- | :--- |
| `cmd/server/main.go`, `cmd/server/main_test.go` | `version` / `healthcheck` subcommands, `RELAYMUX_ENV=production` secret-key fail-fast + development warning, configurable `SIGTERM` drain, ldflags version/commit/build-time injection, unit tests. |
| `Dockerfile` | Multi-stage Node 22/pnpm → Go 1.27 → minimal runtime; `nonroot` UID `65532`, `COPY --link`, CA certs, `tzdata`, `/data` volume, built-in `HEALTHCHECK`. |
| `.dockerignore` | Excludes `.git`, `web/node_modules`, `web/dist`, local data, and private env files from build context. |
| `docker-compose.yml` | Default SQLite single-node service; `postgres` profile (PostgreSQL 16 + optional external `paymux` network wiring); healthcheck & volume wiring. |
| `.env.example` | Documented environment template (`RELAYMUX_ENV`, strong `RELAYMUX_SECRET_KEY`, port, data/database/S3/egress/shutdown settings) with zero real secrets. |
| `.github/workflows/docker.yml` | Multi-arch native-runner reproducible Docker build, live container smoke tests, per-arch GHCR digest push, manifest merge (`:edge` / `:X.Y.Z` / `:X.Y` / `:latest`), and build provenance attestation. |
| `.github/workflows/release.yml` | Tag-driven `v*` release: web build, `linux/amd64` + `linux/arm64` static `relaymux` + `adapter-cli` binaries, `checksums.txt`, GitHub Release, provenance attestation. |
| `.github/workflows/plugins-verify.yml` | PR gate on `plugins/**` changes running `adapter-cli verify` plus `internal/pluginrt/...` and `cmd/adapter-cli/...` tests. |
| `.agents/setup` (+ `.agents/setup.sh` alias), `.agents/resume` | Idempotent sandbox warmup and resume/toolchain-check scripts; no host credentials touched. |
| `LESSONS.md` | `reviewed-through` cursor header for external Agent commit review; existing 3-day promotion rule retained. |
| `docs/DEPLOYMENT.md` | Production runbook: Compose deploy, HTTPS reverse proxy with SSE buffering off, SQLite/PG + external `paymux`, S3/R2 media & backup/restore drill, upgrade/rollback, Day-2 Agent Evolution workflow. |
| `docs/ROADMAP.md`, `docs/subsystems/README.md`, `docs/ARCHITECTURE.md` | M4 closure updates (status, commit ledger, subsystem index, workflow names). |

## 4. Core Invariants & Explicit M4 Non-Goals

### Core Invariants
1. **Non-Root Minimal Runtime**: Container runs as `nonroot` UID `65532`; only `/data` is writable; no `curl`/`wget`/Node/npm in the final image; healthchecks use the built-in `relaymux healthcheck` subcommand.
2. **Zero Dev-Secret in Production**: `RELAYMUX_ENV=production` refuses to boot with a missing or `< 32`-byte `RELAYMUX_SECRET_KEY`; `development` stays the default for local commands/tests. No secret is ever baked into image layers or Compose defaults.
3. **Static, Reproducible, Attested Releases**: All Linux server artifacts build with `CGO_ENABLED=0`; `relaymux version` reports injected version/commit/build time; release checksums cover every binary; Docker builds pin timestamps and emit provenance attestations.
4. **`paymux` Strictly External**: Compose only wires an optional network/egress path to an externally deployed `paymux`; no payment SDKs or processor credentials enter the image.
5. **Build-Time Isolation Preserved**: `cmd/adapter-cli` stays strictly build-time/CI-only and is never imported by `cmd/server` or `internal/*` (enforced by `internal/archtest`).
6. **Deterministic CI Only**: No LLM calls inside GitHub Actions; AI Agents are external maintainer-hosted tools.
7. **DAG & Ratchet Continuity**: All edits preserve the 9-module L0–L5 DAG, `<= 600 LOC` ceiling, white-label/i18n lint, and existing Playwright gates.

### Explicit M4 Non-Goals
- **No `cmd/migrator`**: New API lossless migration CLI is explicitly dropped.
- **No Offline Cryptographic License System**: No Ed25519 key generation/verification or license-file enforcement; AGPL-3.0 Section 7 legal terms + commercial agreements + existing `brand_configs.commercial_license` toggle suffice.
- **No macOS / Windows Server Packaging**: No cross-platform server binaries, installers, or signed desktop/server artifacts.
- **No `CLAUDE.md`**: `AGENTS.md` remains the single universal entry index.
- **No LLM Calls Inside GitHub Actions**: Agents run on the maintainer's local/VPS host or route through the owner's deployed RelayMux gateway, never in CI workflows.
- **No `paymux` Edits**: The companion `paymux` repo is untouched.
- **Permanent Non-Goals Stay Out**: No concrete payment processor SDKs in `relaymux` and no LLM-assisted gateway decision logic at runtime (routing/translation stays deterministic; normal customer requests may still forward to LLM models). M4 does not implement GPU compute orchestration (managed model deployment is proposed separately as M8 `Mod 9 compute`, spec pending approval).

## 5. Acceptance Gates & Phased Sequence (`M4-0` → `M4-3`)

### Acceptance Gates
- **Boot Hardening**: `relaymux version` prints injected version/commit/build time; `relaymux healthcheck` probes `/health` with correct exit codes; `RELAYMUX_ENV=production` rejects missing/short `RELAYMUX_SECRET_KEY` and accepts a strong key; `development` warns when unset; `SIGTERM` drains active streams within `RELAYMUX_SHUTDOWN_TIMEOUT_SEC` (default `15`, max `120`); `WriteTimeout` remains `0`.
- **Build & Container Smoke**: `linux/amd64` & `linux/arm64` `CGO_ENABLED=0` builds succeed; image builds locally with reproducible layer flags, runs as `nonroot` UID `65532`, passes real container `/health`, SSR `window.__BRAND__`, keyless `401` on `/v1/chat/completions`, and `docker exec ... relaymux healthcheck` checks, and contains no secrets/tooling bloat.
- **CI & Regression**: `docker.yml`, `release.yml`, and `plugins-verify.yml` parse/work as designed (including local actionlint/workflow validation where available); plugin contract checks pass; `go test -count=1 ./internal/archtest/...` plus full Go/frontend/LOC/DAG/Playwright gates stay green.

### Phased Implementation Sequence
1. **M4-0 · Branch & Spec Approval**: Cut `work/m4-distribution`, mark this spec `Approved`, and commit the converged docs (cleaning uncommitted doc changes from `main`).
2. **M4-1 · `cmd/server` Production Hardening**: Implement `version`, `healthcheck`, `RELAYMUX_ENV=production` secret-key enforcement, and `RELAYMUX_SHUTDOWN_TIMEOUT_SEC` drain + unit tests.
3. **M4-2 · Docker, Compose, Agents & Runbook**: Author `Dockerfile`, `.dockerignore`, `docker-compose.yml`, `.env.example`, `.agents/setup`, `.agents/resume`, `LESSONS.md` review cursor, and `docs/DEPLOYMENT.md`; run real local Linux cross-build & Docker container smoke verification (documented clean fallback if Docker daemon is unavailable offline).
4. **M4-3 · CI Workflows & Milestone Closure**: Add `.github/workflows/docker.yml`, `.github/workflows/release.yml`, and `.github/workflows/plugins-verify.yml`; run full backend/frontend/LOC/DAG/Playwright regression verification; close `docs/ROADMAP.md` and subsystem index.
