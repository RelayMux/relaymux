# RelayMux Full-Lifecycle Roadmap

Single source of truth for milestone progression (`M0 → M0.5 → M1 → M2(+paymux) → M3 → M4`).

> **Just-In-Time Spec Rule**: Do NOT pre-author detailed M2–M4 SQL tables or endpoint payloads here. Before writing code for any milestone, draft a compact 1–2 page `docs/subsystems/<milestone>.md` specification and obtain explicit human approval. During M0–M2, unattended auto-merge to `main` is forbidden.

---

## Milestone Matrix

| Status | Milestone | Target Modules | Prerequisites | Subsystem Spec | Commit |
| :---: | :--- | :--- | :--- | :--- | :--- |
| `[x]` | **M0 · Foundation & Visual Constitution** | `Mod 0` skeleton + `Mod 1` Brand SSR + `Mod 7` 3-surface shell + CI iron gates | — | [subsystems/README.md](subsystems/README.md) | `11423b3` |
| `[x]` | **M0.5 · Architecture Lock & Structural Ratchets** | Architecture constitution + Roadmap + `AGENTS.md` + Clean-Room policy + `AdminApp.tsx` split + `<= 600 LOC` & DAG ratchets | M0 | [ARCHITECTURE.md](ARCHITECTURE.md) | `c3b7406` |
| `[x]` | **M1 · Model-First LLM Core Loop** | `Mod 0` egress + `Mod 1` auth/access_tiers/ratelimit/probe-guard + `Mod 2` unified catalog/router + `Mod 3` `int64` CAS ledger/pre-hold/`user_debts` + `Mod 4` 4-protocol LLM & SSE Golden tests | M0.5 | [subsystems/m1-core.md](subsystems/m1-core.md) | `8853b47` |
| `[ ]` | **M2 · Commerce, Margin Guard, Live White-Label Console + `paymux` V1** | `Mod 2` pricingsync + `Mod 3` multi-currency convergence/margin guard/dual-window subscriptions/redemption/`PaymentAdapter` webhook + `Mod 6` guardrails hook + `Mod 7` live 3-surface console + private repo `paymux` V1 | M1 | [subsystems/m2-commerce.md](subsystems/m2-commerce.md) *(M2-1..M2-6 + Admin A1..A7 + `paymux` V1 implemented & two-binary verified; awaiting human review/CI merge)* | — |
| `[ ]` | **M3 · Multimodal 6-State Async, Goja Ecosystem & Guardrails Engine** | `Mod 5` 6-state async/Poller/customer webhooks/S3-R2 signed media/Goja sandbox + host primitives/core plugins/`cmd/adapter-cli` + `Mod 6` keyword & external moderation engine + `Mod 7` live `/docs`, `/llms.txt`, `/openapi.json`, read-only `/mcp` + `Mod 0` S3 backup ops | M2 | `docs/subsystems/m3-multimodal.md` *(JIT)* | — |
| `[ ]` | **M4 · Open-Source Distribution & Lossless Migration** | `Mod 8` New API migration CLI + cross-platform `CGO_ENABLED=0` static binaries/signed Docker releases + commercial white-label license + nightly `LESSONS.md` distillation CI | M3 | `docs/subsystems/m4-distribution.md` *(JIT)* | — |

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

### `[ ]` M2 · Commerce, Margin Guard, Live White-Label Console + `paymux` V1
- **Scope**:
  - `Mod 2`: Upstream pricing sync (SSRF guard, `5×` jump circuit breaker, dual-multiplier check).
  - `Mod 3`: Multi-currency cost convergence (USD/CNY, direct amounts or supplier points, metered or monthly contracts, fixed or synced FX) + bank FX sync, tier-by-tier margin inversion guard, subscriptions with anchored 5-hour and 7-day limits and opt-in wallet fallback, redemption codes, thin `PaymentAdapter` + HMAC-SHA256 webhook ingestion.
  - `Mod 6`: Data-plane Pre/Post guardrails hook interface (default `off`).
  - `Mod 7`: Connect all 4 flagship Stitch views (`docs`, `portal`, `admin` models/routes, `admin` margin analytics) and supporting CRUD surfaces to real backend APIs.
  - **Companion Repo**: Launch private `paymux` V1 independently.
- **Pass Gate**: Negative-margin routes are blocked at config and runtime unless `allow_lossy_failover` is explicitly audited; upstream pricing `5×` jumps trip guard; subscription limits are enforced atomically and wallet fallback requires consent; `paymux` signed webhook replays are strictly idempotent; all 4 flagship views run on live APIs with Playwright 3-viewport and zero white-label leaks green.
- **Non-Goals**: No multimodal async jobs/poller, no Goja plugin runtime, no New API migration CLI.

### `[ ]` M3 · Multimodal 6-State Async, Goja Ecosystem & Guardrails Engine
- **Scope**:
  - `Mod 5`: 6-state async engine, Poller, signed customer Webhooks, S3/R2 SigV4 white-label short-lived signed streaming media custody, Goja sandbox (5 pure hooks) + Go host primitives (`http` via `egress`, `crypto.jwt/hmac`, `media.stage`), first wave of core multimodal plugins, and build-time `cmd/adapter-cli`.
  - `Mod 6`: Keyword + external moderation engines with `off`/`shadow`/`enforce` and `fail_open`/`fail_closed` policies.
  - `Mod 7`: Live catalog-derived `/docs`, `/llms.txt`, `/openapi.json`, and read-only `/mcp` (`whiteLabelStrict`).
  - `Mod 0`: Automated S3 backup/restore operations.
- **Pass Gate**: The single `models`/`model_routes` registry seamlessly serves LLM and async image/video/audio tasks; `cmd/adapter-cli` generates a plugin that passes Golden contract tests and hot-loads safely; white-label media URLs never expose upstream vendor domains; Guardrails `shadow`/`enforce` tests pass; begin supervised Magpie semi-automated PR trials scoped strictly to `plugins/*`.
- **Non-Goals**: No New API migrator, no cross-platform release signing pipeline yet.

### `[ ]` M4 · Open-Source Distribution & Lossless Migration
- **Scope**: `Mod 8` one-click lossless New API migration CLI (`cmd/migrator`), signed cross-platform `CGO_ENABLED=0` static binaries (Linux/macOS/Windows) and Docker images, commercial white-label license verification mechanism, and nightly `LESSONS.md` distillation CI.
- **Pass Gate**: Sample New API databases migrate losslessly into `providers + models + model_routes`; Linux/macOS/Windows static binaries and signed Docker images pass verification smoke tests; AGPL-3.0 Section 7 vs Commercial White-Label license switching tests pass completely.
- **Non-Goals**: No embedded GPU orchestration or bundled payment processor SDKs (permanent Non-Goals).
