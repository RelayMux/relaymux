# Subsystem Contracts & Ownership Map

Living index of RelayMux's 9 modules + companion `paymux` repo, actual implementation status, and merge-governance tiers.

> **Status Truthfulness Rule**: Mark a subsystem `Active` only when real production logic and tests exist in the repository. Skeletons/stubs are marked `Stub`; unbuilt packages are marked `Planned`. During **M0–M2**, unattended automated merging to `main` is disabled across all tiers.

| Module & Subsystem | Path | Layer | Merge Tier | Primary Responsibility | Current Status |
| :--- | :--- | :---: | :---: | :--- | :---: |
| **Mod 0 · Domain Core** | `internal/domain/` | `L0` | Yellow | Framework-free domain entities, `int64` micro-unit money types, typed sentinel errors | `M0 Active` |
| **Mod 0 · Storage & Migrations** | `internal/store/`, `migrations/` | `L0` | **Red (CODEOWNERS)** | Dual SQLite (`modernc`) + PostgreSQL (`pgx`) driver abstraction, embedded mirrored SQL migrations, brand persistence | `M0 Active` |
| **Mod 0 · Isolated Egress** | `internal/egress/` | `L0` | **Red (CODEOWNERS)** | Per-Provider HTTP/HTTPS/SOCKS5h proxy pool, Fail-Closed, SSRF guard, credential redaction | `Planned (M1)` |
| **Mod 0 · Ops & Backup** | `internal/ops/` | `L0` | Yellow | Structured observability, admin audit logs, S3 backup/restore | `Planned (M1/M3)` |
| **Mod 1 · Auth & Licensing** | `internal/auth/` | `L1` | **Red (CODEOWNERS)** | Local accounts, 2FA, virtual keys (`sk-rm-*`), `access_tiers ∩ key_scope`, keyless 401 guard, AGPL/commercial license | `M0 Stub` *(license check only)* |
| **Mod 1 · Brand Resolver** | `internal/brand/` | `L1` | Yellow | Per-`Host` white-label brand resolution & policy (M0 SSR currently in `internal/api/brand_ssr.go`) | `Planned (M1/M2)` |
| **Mod 1 · Rate Limiting** | `internal/ratelimit/` | `L1` | Yellow | 3-layer RPM/concurrency/async caps + `bypass_rate_limits` | `Planned (M1)` |
| **Mod 2 · Catalog & Router** | `internal/catalog/`, `internal/router/` | `L2` | **Red (CODEOWNERS)** | Unified all-modality `providers`/`models`/`model_routes` registry, failover/weighted/zone/sticky scheduler, circuit breakers | `Planned (M1)` |
| **Mod 2 · Pricing Sync** | `internal/pricingsync/` | `L2` | Yellow | SSRF-guarded upstream pricing sync, `5×` jump guard, dual-multiplier checks | `Planned (M2)` |
| **Mod 3 · Financial Ledger** | `internal/ledger/` | `L3` | **Red (CODEOWNERS)** | `int64` micro-unit CAS Hold/Settle/Release, `user_debts`, Margin Inversion Guard | `M0 Stub` *(margin guard helper only)* |
| **Mod 3 · Pricing, Subs & Payment** | `internal/pricing/`, `internal/subscription/`, `internal/payment/` | `L3` | **Red (CODEOWNERS)** | Multi-currency cost convergence, bank FX sync, rolling subscriptions + wallet fallback, redemption codes, `paymux` HMAC webhook | `Planned (M2)` |
| **Mod 4 · LLM Protocol Core** | `internal/protocol/`, `tests/golden/` | `L4` | Yellow | 4-protocol Canonical IR (Chat/Responses/Messages/Gemini), deterministic SSE state machine, Golden SSE fixtures | `Planned (M1)` |
| **Mod 5 · Multimodal & Plugins** | `internal/multimodal/`, `internal/media/`, `internal/pluginrt/`, `plugins/`, `cmd/adapter-cli/` | `L4` / `L5` | Yellow / Green (`plugins/*` from M3) | 6-state async engine, Poller, signed webhooks, S3/R2 signed media custody, Goja sandbox + host primitives, build-time adapter generator | `Planned (M3)` |
| **Mod 6 · Content Guardrails** | `internal/guardrails/` | `L4` | Yellow | Optional Pre/Post content safety hooks (`off`/`shadow`/`enforce`, `fail_open`/`fail_closed`) | `Planned (M2 Hook / M3 Engine)` |
| **Mod 7 · HTTP Edge & Console** | `internal/api/`, `cmd/server/`, `web/` | `L5` | Yellow | Single-binary HTTP edge, `/health`, `/api/v1/brand`, `/llms.txt`, `/openapi.json`, `/mcp`, embedded 3-surface React SPA | `M0 Active` |
| **Mod 8 · Distribution & Migrator** | `cmd/migrator/`, `.github/workflows/` | `L5` / Ops | **Red (CI)** / Yellow | New API lossless migration CLI, signed cross-platform releases, nightly `LESSONS.md` loop | `M0 CI Active / M4 Migrator Planned` |
| **Governance · Arch Ratchets** | `internal/archtest/`, `web/scripts/check-loc.mjs` | Test | **Red (CODEOWNERS)** | Mechanical `<= 600 LOC` ceiling and L0–L5 unidirectional DAG import enforcement | `M0.5 Active` |
| **External · `paymux`** | Private repo (`D:\AgyRepo\RelayMux\paymux`) | External | Private | Payment processor SDKs (Alipay/WeChat/Stripe/crypto), checkout UI, HMAC webhook emitter | `Planned (M2 V1)` |

---

## Just-In-Time Milestone Specs

- **M1 (`docs/subsystems/m1-core.md`)**: Drafted at the end of M0.5 for human sign-off before M1 implementation begins.
- **M2–M4**: Drafted just-in-time immediately before each milestone starts (see [docs/ROADMAP.md](../ROADMAP.md)).

## Invariant Checklist for Adding a New Subsystem

1. Register the package in its exact `L0`–`L5` layer in [docs/ARCHITECTURE.md](../ARCHITECTURE.md), [docs/code-standards.md](../code-standards.md), and `internal/archtest/ratchet_test.go`.
2. Define framework-free domain types in `internal/domain/` first (`int64` micro-units for any monetary field).
3. Declare its merge tier in this table (and `.github/CODEOWNERS` if Red).
4. Add deterministic tests using isolated `t.TempDir()` or `:memory:` SQLite, keeping every production file `<= 600 LOC`.
