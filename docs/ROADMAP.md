# RelayMux Full-Lifecycle Roadmap

Single source of truth for milestone progression (`M0 → M0.5 → M1 → M2(+paymux) → M3 → M4 → M5`).

> **Just-In-Time Spec Rule**: Do NOT pre-author detailed M2–M4 SQL tables or endpoint payloads here. Before writing code for any milestone, draft a compact 1–2 page `docs/subsystems/<milestone>.md` specification and obtain explicit human approval. During M0–M2, unattended auto-merge to `main` is forbidden.

---

## Milestone Matrix

| Status | Milestone | Target Modules | Prerequisites | Subsystem Spec | Commit |
| :---: | :--- | :--- | :--- | :--- | :--- |
| `[x]` | **M0 · Foundation & Visual Constitution** | `Mod 0` skeleton + `Mod 1` Brand SSR + `Mod 7` 3-surface shell + CI iron gates | — | [subsystems/README.md](subsystems/README.md) | `11423b3` |
| `[x]` | **M0.5 · Architecture Lock & Structural Ratchets** | Architecture constitution + Roadmap + `AGENTS.md` + Clean-Room policy + `AdminApp.tsx` split + `<= 600 LOC` & DAG ratchets | M0 | [ARCHITECTURE.md](ARCHITECTURE.md) | `c3b7406` |
| `[x]` | **M1 · Model-First LLM Core Loop** | `Mod 0` egress + `Mod 1` auth/access_tiers/ratelimit/probe-guard + `Mod 2` unified catalog/router + `Mod 3` `int64` CAS ledger/pre-hold/`user_debts` + `Mod 4` 4-protocol LLM & SSE Golden tests | M0.5 | [subsystems/m1-core.md](subsystems/m1-core.md) | `8853b47` |
| `[x]` | **M2 · Commerce, Margin Guard, Live White-Label Console + `paymux` V1** | `Mod 2` pricingsync + `Mod 3` multi-currency convergence/margin guard/dual-window subscriptions/redemption/`PaymentAdapter` webhook + `Mod 6` guardrails hook + `Mod 7` live 3-surface console + private repo `paymux` V1 | M1 | [subsystems/m2-commerce.md](subsystems/m2-commerce.md) | `249c1b0` + `paymux@1522202` |
| `[x]` | **M3 · Multimodal 6-State Async, Goja Ecosystem & Guardrails Engine** | `Mod 5` 6-state async/Poller/customer webhooks/S3-R2 signed media/Goja sandbox + host primitives/core plugins/`cmd/adapter-cli` + `Mod 6` keyword & external moderation engine + `Mod 7` live `/docs`, `/llms.txt`, `/openapi.json`, read-only `/mcp` + `Mod 0` S3 backup ops | M2 | [subsystems/m3-multimodal.md](subsystems/m3-multimodal.md) | `650bd0a` |
| `[x]` | **M4 · Linux & Docker Production Distribution** | `Mod 8` Linux `amd64`/`arm64` static binaries, multi-stage Docker image & Compose profiles (`SQLite` / `PostgreSQL + paymux`), production boot hardening (`RELAYMUX_ENV`/`RELAYMUX_SECRET_KEY`, `version`/`healthcheck` subcommands, configurable `SIGTERM` drain), `docker.yml`/`release.yml`/`plugins-verify.yml` CI (zero LLM in Actions), `.agents` + `LESSONS.md` Agent harness, `docs/DEPLOYMENT.md` | M3 | [subsystems/m4-distribution.md](subsystems/m4-distribution.md) | `a0a55fd` |
| `[ ]` | **M5 · Commercial Console UX, Full-Lifecycle Admin Ops & Self-Service Portal** | `Mod 0` `0006_m5_console.sql` + atomic settings/audit/session store + IP limiter + egress-safe proxy probe, `Mod 1` self-registration/password/TOTP, `Mod 7` 3-surface sub-routing + 5-group Admin cockpit + self-service Portal + white-label DTO firewall + full EN/ZH i18n & E2E closure | M4 | [subsystems/m5-console.md](subsystems/m5-console.md) | in progress (`work/m5-console`) |

---

## Station Contracts (Pass/Fail Gates & Non-Goals)

### `[x]` M0 · Foundation & Visual Constitution
- **Scope**: `Mod 0` dual-engine SQLite/PG skeleton & migration runner, `Mod 1` per-`Host` zero-FOUC SSR brand injection, `Mod 7` React 19 three-surface shell (`docs`/`portal`/`admin`), Linear 3-layer tokens + ESLint visual constitution, GitHub Actions CI iron gates.
- **Pass Gate**: Single static binary with `go:embed`; dual-engine migration parity; zero-FOUC SSR brand injection; `gofmt`, cross-OS `go vet`, `go test -race`, ESLint visual rules + self-test, white-label leak scan, i18n parity, and Playwright 3-viewport (Desktop Light/Dark + Mobile 390px) smoke tests all green.
- **Non-Goals**: No live auth, routing, ledger execution, or real backend CRUD beyond health and brand resolution.

### `[x]` M0.5 · Architecture Lock & Structural Ratchets
- **Scope**: Lock 9-module unidirectional DAG constitution in [ARCHITECTURE.md](ARCHITECTURE.md), create `docs/ROADMAP.md`, condense hard redlines into `<= 80`-line [AGENTS.md](../AGENTS.md), codify Clean-Room copyright policy in [code-standards.md](code-standards.md), update [CODEOWNERS](../.github/CODEOWNERS), split `AdminApp.tsx` under `400 LOC`, and wire Go/frontend `<= 600 LOC` + L0–L5 DAG mechanical ratchets into CI.
- **Pass Gate**: Zero non-generated production files `> 600 LOC`; zero upward/cyclic Go package imports (verified by `internal/archtest/ratchet_test.go` and `pnpm run check:loc`); all existing M0 backend, frontend, and Playwright 3-viewport tests green with zero visual or behavioral regressions.
- **Non-Goals**: Zero M1 business code, zero new SQL migrations, zero modifications to sibling repos (`Wanflux`, `paymux`).

### `[x]` M1 · Model-First LLM Core Loop
- **Scope**:
  - `Mod 0`: Per-Provider isolated egress proxy pool (`HTTP`/`HTTPS`/`SOCKS5h` remote DNS, Fail-Closed, SSRF guard, credential redaction).
  - `Mod 1`: Local admin/user auth, `sk-rm-...` virtual keys (4 extractors), `access_tiers ∩ key_scope` (`whitelist_only` ignores bare `"*"`), 3-layer rate limits + `bypass_rate_limits`, keyless data-plane `401` probe guard.
  - `Mod 2`: Single unified `providers` / `models` / `model_routes` (`cost_spec_json` + `allow_lossy_failover`) + scheduler (`failover`, `weighted`, `X-RelayMux-Zone`, sticky cache affinity, circuit breaker, `Retry-After`, provider concurrency cap, zero-cost probes).
  - `Mod 3`: `int64` fixed-point micro-unit CAS ledger (`Hold/Settle/Release`), dynamic pre-hold estimator, `user_debts` anti-overdraft.
  - `Mod 4`: Native Go 4-protocol LLM Canonical IR (Chat / Responses / Messages / Gemini) + deterministic SSE state machine + Golden SSE regression suite.
- **Pass Gate**: A single `sk-rm-...` key routes through Model-First policies (`failover`/`weighted`/`sticky`/`circuit-breaker` + Per-Provider egress proxy) across all 4 protocols (streaming & non-streaming); concurrent CAS stress tests prove zero overdraft; client-disconnect streams settle exact consumed usage; `whitelist_only` blocks bare `"*"` escalation; keyless data-plane probes consistently return `401`.
- **Non-Goals**: No rolling subscriptions, no `paymux` integration, no multimodal async engine or Goja runtime, no full frontend live-data wiring.

### `[x]` M2 · Commerce, Margin Guard, Live White-Label Console + `paymux` V1
- **Scope**:
  - `Mod 2`: Upstream pricing sync (SSRF guard, `5×` jump circuit breaker, dual-multiplier check).
  - `Mod 3`: Multi-currency cost convergence (USD/CNY, direct amounts or supplier points, metered or monthly contracts, fixed or synced FX) + bank FX sync, tier-by-tier margin inversion guard, subscriptions with anchored 5-hour and 7-day limits and opt-in wallet fallback, redemption codes, thin `PaymentAdapter` + HMAC-SHA256 webhook ingestion.
  - `Mod 6`: Data-plane Pre/Post guardrails hook interface (default `off`).
  - `Mod 7`: Connect all 4 flagship Stitch views (`docs`, `portal`, `admin` models/routes, `admin` margin analytics) and supporting CRUD surfaces to real backend APIs.
  - **Companion Repo**: Launch private `paymux` V1 independently.
- **Pass Gate**: Negative-margin routes are blocked at config and runtime unless `allow_lossy_failover` is explicitly audited; upstream pricing `5×` jumps trip guard; subscription limits are enforced atomically and wallet fallback requires consent; `paymux` signed webhook replays are strictly idempotent; all 4 flagship views run on live APIs with Playwright 3-viewport and zero white-label leaks green.
- **Non-Goals**: No multimodal async jobs/poller, no Goja plugin runtime, no New API migration CLI.

### `[x]` M3 · Multimodal 6-State Async, Goja Ecosystem & Guardrails Engine
- **Scope**:
  - `Mod 5`: 6-state async engine, Poller, signed customer Webhooks, S3/R2 SigV4 white-label short-lived signed streaming media custody, Goja sandbox (5 pure hooks) + Go host primitives (`http` via `egress`, `crypto.jwt/hmac`, `media.stage`), first wave of core multimodal plugins, and build-time `cmd/adapter-cli`.
  - `Mod 6`: Keyword + external moderation engines with `off`/`shadow`/`enforce` and `fail_open`/`fail_closed` policies.
  - `Mod 7`: Live catalog-derived `/docs`, `/llms.txt`, `/openapi.json`, and read-only `/mcp` (`whiteLabelStrict`).
  - `Mod 0`: Automated S3 backup/restore operations.
- **Pass Gate**: The single `models`/`model_routes` registry seamlessly serves LLM and async image/video/audio tasks; `cmd/adapter-cli` generates a plugin that passes Golden contract tests and hot-loads safely; white-label media URLs never expose upstream vendor domains; Guardrails `shadow`/`enforce` tests pass; begin supervised Magpie semi-automated PR trials scoped strictly to `plugins/*`.
- **Non-Goals**: No New API migrator, no cross-platform release signing pipeline yet.

### `[x]` M4 · Linux & Docker Production Distribution
- **Scope**: Magpie-aligned multi-stage Linux `Dockerfile` (Node 22/pnpm → Go 1.27, `CGO_ENABLED=0`, `nonroot` UID 65532, CA certs, `/data` volume, built-in `relaymux healthcheck` without `curl`), `docker-compose.yml` (SQLite single-node & `--profile postgres` + external `paymux` wiring), `.github/workflows/docker.yml` (native `amd64`/`arm64` runners, reproducible builds, live container smoke tests, multi-arch GHCR manifest & provenance), `.github/workflows/release.yml` (tag-driven `linux/amd64` + `linux/arm64` static binaries with SHA-256 checksums + provenance), `.github/workflows/plugins-verify.yml` (PR gate via `adapter-cli verify` + plugin runtime tests), `cmd/server` production startup hardening (`RELAYMUX_ENV=production` requiring strong `RELAYMUX_SECRET_KEY`, `version` & `healthcheck` subcommands, configurable `SIGTERM` drain), `.agents/setup` + `.agents/resume` + `LESSONS.md` review cursor (external Agents, no `CLAUDE.md`, zero LLM calls in GitHub Actions), and `docs/DEPLOYMENT.md` (Compose, HTTPS reverse proxy with SSE buffering off, S3 backup/restore drill, upgrade/rollback, Day-2 Agent Evolution workflow).
- **Pass Gate**: `linux/amd64` & `linux/arm64` `CGO_ENABLED=0` binaries build cleanly with ldflags version injection and checksums; multi-stage Docker image builds reproducibly on native runners and passes real container `/health` + SSR `window.__BRAND__` + keyless `401` + `healthcheck` smoke tests as non-root; production mode rejects weak/missing `RELAYMUX_SECRET_KEY`; `docker.yml`, `release.yml`, and `plugins-verify.yml` pass validation; all existing Go/frontend/LOC/DAG/Playwright gates stay green.
- **Non-Goals**: No `cmd/migrator` New API migration CLI; no offline cryptographic (Ed25519) commercial license key system (rely on AGPL-3.0 Section 7 legal terms + commercial agreements & existing `brand_configs.commercial_license` toggle); no macOS/Windows server release packaging; no `CLAUDE.md`; no LLM calls inside GitHub Actions; no `paymux` edits; no embedded GPU orchestration or bundled payment processor SDKs (permanent Non-Goals).

### `[ ]` M5 · Commercial Console UX, Full-Lifecycle Admin Ops & Self-Service Portal
- **Scope**:
  - `Mod 0`: Dual-engine `0006_m5_console.sql` (`announcements` table + `idx_usage_created_model`/`idx_usage_provider_created`/`idx_orders_status_created`/`idx_subs_status_expires` read indexes), single-transaction atomic `PUT /api/v1/admin/settings` (`SaveSettingsAtomic`, pointer-semantics partial blocks, pre-write validation incl. commerce `revision` CAS, audited upserts to `admin_audit_logs`), dedicated `m5_*` store/API files, `RemoteAddr`-only per-IP limiter (`internal/ratelimit/ip_limiter.go`), atomic `DeleteUserSessions`/`DeleteUserSessionsExcept` (`internal/store/m5_auth.go`), server-controlled egress `HEAD` proxy probe with credential redaction.
  - `Mod 1`: Optional self-registration (off by default, `RoleUser` + `0` balance), self-service password change (revokes sibling sessions via `DeleteUserSessionsExcept`), user TOTP 2FA reusing `internal/auth` RFC 6238 primitives, password length `>= 8` enforcement without breaking existing `HashPassword` tests.
  - `Mod 7`: History-API bookmarkable sub-routing across all 3 surfaces, shared wrapped `Modal`/`Drawer`/`Toast`/`Pagination`/`CommandPalette` primitives, live `/health` indicator alongside `sidebarFooter`, 5-group Admin cockpit (`Dashboard` landing, `Margin Analytics`, `Request Logs`, `Models & Routes`, `Providers & Egress`, `Users & Tiers`, `Billing Ops`, `Plugins & Tasks`, `Guardrails`, `Ops & Audit`, 4-tab `Settings`), self-service Portal (module visibility, keys edit, usage, tasks & fresh-signed-URL `PortalMediaItem` gallery, billing, account security, memory-only-key Playground), enhanced public Docs (multi-protocol quickstart, `embedding`/`retail_spec_json`, `/mcp`), all 6 confirmed overwrite/reset bugs fixed, split Admin i18n `{en,zh-CN,index}.ts` with 100% EN/ZH parity, `PortalApp.tsx`/`DocsApp.tsx` `<= 300 LOC`, white-label firewall expansion forbidding `storage_key|webhook_url|webhook_secret`, and `smoke.spec.ts` green in every phase commit.
- **Pass Gate**: All 6 confirmed overwrite/reset bugs fixed with regression tests (provider `extra_headers`, guardrails `external_*`/`exempt_*`, S3 `prefix`/`force_path_style`/`signed_url_ttl_sec`/`retention_days`/`max_stage_bytes`/`schedule_hours`, tier `max_async_tasks`/`is_default`/`sort_order` + user overrides, plan `sort_order`, model `min_hold_micro`/`sort_order`/`retail_spec_json`); atomic settings save has zero partial writes and zero premature `revision++` on validation failure; `reset-quota` resets only `used_micro = 0` on active anchored windows and never touches `held_micro`; proxy test rejects user URLs and probes the fixed safe endpoint via `egress` with redaction; registration off by default (`403 registration_disabled`) and disabled-user sessions purged in the same tx; `whitelabel_firewall_test.go` walks `POST /api/v1/portal/keys` and every new `/api/v1/public/*`/`/api/v1/portal/*` endpoint with zero forbidden keys/values; all Go/frontend LOC/DAG/i18n/white-label/Playwright gates green across Desktop Light/Dark `1440x900` + Mobile `390x844`.
- **Non-Goals**: No affiliate/referral/rebate commission system; no third-party OAuth/Passkey/WebAuthn/SMTP email verification; no Sub2API account pools or channel-first user groups; no bundled payment processor SDKs or `paymux` edits; no server-side session-proxied Playground inference; no heavy chart/UI-kit libraries; no new top-level `internal/*` packages.
