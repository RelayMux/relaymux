# Subsystem Contracts & Ownership Map

Living index of RelayMux's 9 modules + companion `paymux` repo, actual implementation status, and merge-governance tiers.

> **Status Truthfulness Rule**: Mark a subsystem `Active` only when real production logic and tests exist in the repository. Skeletons/stubs are marked `Stub`; unbuilt packages are marked `Planned`. During **M0–M2**, unattended automated merging to `main` is disabled across all tiers.

| Module & Subsystem | Path | Layer | Merge Tier | Primary Responsibility | Current Status |
| :--- | :--- | :---: | :---: | :--- | :---: |
| **Mod 0 · Domain Core** | `internal/domain/` | `L0` | Yellow | Framework-free domain entities, `int64` micro-unit money types, typed sentinel errors | `M1 Active` |
| **Mod 0 · Storage & Migrations** | `internal/store/`, `migrations/` | `L0` | **Red (CODEOWNERS)** | Dual SQLite (`modernc`) + PostgreSQL (`pgx`) drivers, mirrored commerce migrations, audit logs, settings and FX | `M2-1 Active` |
| **Mod 0 · Isolated Egress** | `internal/egress/` | `L0` | **Red (CODEOWNERS)** | Per-Provider HTTP/HTTPS/SOCKS5h proxy pool, Fail-Closed, SSRF guard, credential redaction | `M1 Active` |
| **Mod 0 · Ops & Backup** | `internal/ops/` | `L0` | Yellow | Structured observability, admin audit logs, S3 backup/restore | `Planned (M3)` |
| **Mod 1 · Auth & Licensing** | `internal/auth/` | `L1` | **Red (CODEOWNERS)** | Local accounts, sessions+CSRF, virtual keys (`sk-rm-*` 4 extractors), `access_tiers ∩ key_scope` (`whitelist_only` anti-wildcard), keyless 401 guard, AGPL/commercial license | `M1 Active` |
| **Mod 1 · Brand Resolver** | `internal/brand/` | `L1` | Yellow | Per-`Host` white-label brand resolution & policy (SSR currently in `internal/api/brand_ssr.go`) | `Planned (M2)` |
| **Mod 1 · Rate Limiting** | `internal/ratelimit/` | `L1` | Yellow | 3-layer RPM/concurrency/async caps + `bypass_rate_limits` | `M1 Active` |
| **Mod 2 · Catalog & Router** | `internal/catalog/`, `internal/router/` | `L2` | **Red (CODEOWNERS)** | Unified all-modality `providers`/`models`/`model_routes` registry, zero-cost probes, failover/weighted/zone/sticky scheduler, circuit breakers | `M1 Active` |
| **Mod 2 · Pricing Sync** | `internal/pricingsync/` | `L2` | Yellow | SSRF-guarded upstream pricing sync, `5×` jump guard, dual-multiplier checks | `Planned (M2)` |
| **Mod 3 · Financial Ledger** | `internal/ledger/` | `L3` | **Red (CODEOWNERS)** | `int64` micro-unit CAS Hold/Settle/Release, CJK/media pre-hold estimator, `user_debts` auto-repay, Margin Inversion Guard | `M1 Active` |
| **Mod 3 · Pricing, Subs & Payment** | `internal/pricing/`, `internal/subscription/`, `internal/payment/` | `L3` | **Red (CODEOWNERS)** | Multi-currency cost convergence, bank FX sync, 5-hour and 7-day limits + opt-in wallet fallback, redemption codes, `paymux` HMAC webhook | `M2 pricing in progress, subscriptions and payments planned` |
| **Mod 4 · LLM Protocol Core** | `internal/protocol/`, `tests/golden/` | `L4` | Yellow | 4-protocol Canonical IR (Chat/Responses/Messages/Gemini), deterministic SSE state machine, Golden SSE fixtures | `M1 Active` |
| **Mod 5 · Multimodal & Plugins** | `internal/multimodal/`, `internal/media/`, `internal/pluginrt/`, `plugins/`, `cmd/adapter-cli/` | `L4` / `L5` | Yellow / Green (`plugins/*` from M3) | 6-state async engine, Poller, signed webhooks, S3/R2 signed media custody, Goja sandbox + host primitives, build-time adapter generator | `Planned (M3)` |
| **Mod 6 · Content Guardrails** | `internal/guardrails/` | `L4` | Yellow | Optional Pre/Post content safety hooks (`off`/`shadow`/`enforce`, `fail_open`/`fail_closed`) | `Planned (M2 Hook / M3 Engine)` |
| **Mod 7 · HTTP Edge & Console** | `internal/api/`, `cmd/server/`, `web/` | `L5` | Yellow | Single-binary HTTP edge, 4-protocol data plane, M1 admin CRUD, `/health`, `/api/v1/brand`, `/llms.txt`, `/openapi.json`, embedded 3-surface React SPA | `M2 API in progress / M0 Shell (UI)` |
| **Mod 8 · Distribution & Migrator** | `cmd/migrator/`, `.github/workflows/` | `L5` / Ops | **Red (CI)** / Yellow | New API lossless migration CLI, signed cross-platform releases, nightly `LESSONS.md` loop | `M0 CI Active / M4 Migrator Planned` |
| **Governance · Arch Ratchets** | `internal/archtest/`, `web/scripts/check-loc.mjs` | Test | **Red (CODEOWNERS)** | Mechanical `<= 600 LOC` ceiling and L0–L5 unidirectional DAG import enforcement | `M0.5 Active` |
| **External · `paymux`** | Private repo (`D:\AgyRepo\RelayMux\paymux`) | External | Private | Payment processor SDKs (Alipay/WeChat/Stripe/crypto), checkout UI, HMAC webhook emitter | `Planned (M2 V1)` |

---

## Just-In-Time Milestone Specs

- **M1 ([docs/subsystems/m1-core.md](m1-core.md))**: Approved & implemented.
- **M2 ([docs/subsystems/m2-commerce.md](m2-commerce.md))**: Approved on 2026-12-16. Implementation in progress.
- **M3–M4**: Drafted just-in-time immediately before each milestone starts (see [docs/ROADMAP.md](../ROADMAP.md)).

## Invariant Checklist for Adding a New Subsystem

1. Register the package in its exact `L0`–`L5` layer in [docs/ARCHITECTURE.md](../ARCHITECTURE.md), [docs/code-standards.md](../code-standards.md), and `internal/archtest/ratchet_test.go`.
2. Define framework-free domain types in `internal/domain/` first (`int64` micro-units for any monetary field).
3. Declare its merge tier in this table (and `.github/CODEOWNERS` if Red).
4. Add deterministic tests using isolated `t.TempDir()` or `:memory:` SQLite, keeping every production file `<= 600 LOC`.
