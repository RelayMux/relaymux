# Subsystem Contracts & Ownership Map

Living index of RelayMux's 10 modules (including Mod 9 `compute`) + companion `paymux` repo, actual implementation status, and merge-governance tiers.

> **Status Truthfulness Rule**: Mark a subsystem `Active` only when real production logic and tests exist in the repository. Skeletons/stubs are marked `Stub`; unbuilt packages are marked `Planned`. During **M0–M2**, unattended automated merging to `main` is disabled across all tiers.

| Module & Subsystem | Path | Layer | Merge Tier | Primary Responsibility | Current Status |
| :--- | :--- | :---: | :---: | :--- | :---: |
| **Mod 0 · Domain Core** | `internal/domain/` | `L0` | Yellow | Framework-free domain entities, `int64` micro-unit money types, typed sentinel errors | `M1 Active` |
| **Mod 0 · Storage & Migrations** | `internal/store/`, `migrations/` | `L0` | **Red (CODEOWNERS)** | Dual SQLite (`modernc`) + PostgreSQL (`pgx`) drivers, mirrored commerce migrations, audit logs, settings, FX, subscriptions, redeem, payments, `0006_m5_console.sql` (`announcements` + read indexes), single-tx atomic settings (`SaveSettingsAtomic`), announcements CRUD, atomic user session purge, 5s read-only hot configuration cache with synchronous write invalidation | `M10 Active` |
| **Mod 0 · Isolated Egress** | `internal/egress/` | `L0` | **Red (CODEOWNERS)** | Per-Provider HTTP/HTTPS/SOCKS5h proxy pool, Fail-Closed, SSRF guard, credential redaction | `M1 Active` |
| **Mod 0 · Ops & Backup** | `internal/ops/` | `L0` | Yellow | Pure-Go SigV4 S3/R2 client with signed single-range GET, SQLite and PostgreSQL backup/restore with SHA-256 verification | `M10 Active` |
| **Mod 1 · Auth & Licensing** | `internal/auth/` | `L1` | **Red (CODEOWNERS)** | Local accounts, RFC 6238 admin & user TOTP 2FA, sessions+CSRF, virtual keys (`sk-rm-*` 4 extractors), `access_tiers ∩ key_scope` (`whitelist_only` anti-wildcard), keyless 401 guard, optional self-registration (off by default, `RoleUser` + `0` balance), self-service password change (revokes sibling sessions), AGPL-3.0 Section 7 attribution policy | `M5 Active` |
| **Mod 1 · Brand Resolver** | `internal/brand/` | `L1` | Yellow | Per-`Host` white-label brand resolution, tenant origin helper & zero-FOUC SSR HTML injection | `M3 Active` |
| **Mod 1 · Rate Limiting** | `internal/ratelimit/` | `L1` | Yellow | 3-layer RPM/concurrency/async caps + `bypass_rate_limits`, dedicated `RemoteAddr`-only per-IP auth limiter (`ip_limiter.go`) for registration/password/disable flows | `M5 Active` |
| **Mod 2 · Catalog & Router** | `internal/catalog/`, `internal/router/` | `L2` | **Red (CODEOWNERS)** | Unified all-modality `providers`/`models`/`model_routes` (`plugin_id`/`plugin_config_json`) registry, zero-cost probes, failover/weighted/zone/sticky scheduler, circuit breakers | `M3 Active` |
| **Mod 2 · Pricing Sync** | `internal/pricingsync/` | `L2` | Yellow | SSRF-guarded upstream pricing sync, New API parser, `5×` jump guard, dual-multiplier divergence check, audited preview/apply | `M2 Active` |
| **Mod 3 · Financial Ledger** | `internal/ledger/` | `L3` | **Red (CODEOWNERS)** | `int64` micro-unit CAS Hold/Settle/Release across wallet & subscription windows, API key budgets, CJK/media pre-hold estimator, `user_debts` auto-repay, Margin Inversion Guard | `M2 Active` |
| **Mod 3 · Pricing, Subs & Payment** | `internal/pricing/`, `internal/subscription/`, `internal/payment/` | `L3` | **Red (CODEOWNERS)** | Multi-currency cost convergence & spec matching, bank FX sync, 5h/7d anchored limits + opt-in wallet fallback, Crockford redemption codes, `paymux` HMAC adapter & idempotent webhook | `M2 Active` |
| **Mod 4 · LLM Protocol Core** | `internal/protocol/`, `tests/golden/` | `L4` | Yellow | 4-protocol Canonical IR (Chat/Responses/Messages/Gemini), deterministic SSE state machine, single-pass same-protocol relay and Golden SSE fixtures | `M10 Active` |
| **Mod 5 · Multimodal & Plugins** | `internal/multimodal/`, `internal/media/`, `internal/pluginrt/`, `plugins/`, `cmd/adapter-cli/` | `L4` / `L5` | Yellow / Green (`plugins/*` supervised pilot) | 6-state async engine, independent bounded submission and polling pools, provider concurrency and failover, SSRF-guarded signed webhooks, signed media with HTTP Range, Goja sandbox, build-time `adapter-cli` | `M10 Active` |
| **Mod 6 · Content Guardrails** | `internal/guardrails/` | `L4` | Yellow | Atomic keyword index, latest-user input by default, external moderation pool with weighted failover, per-endpoint circuit breakers and fail-closed proxy binding, shared verdict cache, tier/model exemptions, and asynchronous post-stream audit | `M10.2 Active` |
| **Mod 7 · HTTP Edge & Console** | `internal/api/`, `cmd/server/`, `web/` | `L5` | Yellow | Single-binary HTTP edge, 4-protocol LLM + multimodal/tasks/media data plane, live catalog `/llms.txt` `/openapi.json` read-only `/mcp`, expanded white-label firewall (forbids `storage_key`/`webhook_url`/`webhook_secret`, walks every public/portal endpoint), live 3-surface React SPA with bookmarkable sub-routing: 5-group Admin cockpit, self-service Portal (media gallery, billing, security, memory-only Playground), multi-protocol Docs, EN/ZH i18n, Admin procurement form and margin summaries, guardrail category and endpoint management, and versioned Portal announcement dismissal with unread counts | `M12 Complete locally` |
| **Mod 8 · Distribution** | `Dockerfile`, `docker-compose.yml`, `.github/workflows/`, `.agents/`, `docs/DEPLOYMENT.md` | `L5` / Ops | **Red (CI)** / Yellow | Linux `amd64`/`arm64` static binaries, multi-arch GHCR `docker.yml` & `release.yml` pipelines (zero LLM in Actions), `plugins-verify.yml` gate, production deployment runbook, `.agents/setup` + `.agents/resume` + `LESSONS.md` Evolution harness | `M4 Active` |
| **Mod 9 · Managed Compute** | `internal/compute/` (Admin/HTTP & composition wiring in `internal/api/`, `cmd/*`) | `L4` (Admin at `L5`) | Yellow | Control plane for deploying and selling self-hosted models across GPU platforms: tenant/operator platform connections, versioned deployment templates/artifacts, provider-neutral deployment driver/capabilities (Modal first), create/deploy & reconcile, explicit publish into the unified catalog, drain/stop, operator-only encrypted/audited deployment credentials, fail-closed egress, optional same-product versioned Runner | `M8 Active` |
| **Governance · Arch Ratchets** | `internal/archtest/`, `web/scripts/check-loc.mjs` | Test | **Red (CODEOWNERS)** | Mechanical `<= 600 LOC` ceiling and L0–L5 unidirectional DAG import enforcement | `M0.5 Active` |
| **External · `paymux`** | Private repo (`D:\AgyRepo\RelayMux\paymux`) | External | Private | Payment processor channels (`epay`/Stripe/Alipay RSA2/WeChat APIv3/Creem/NOWPayments Crypto/Sandbox), hosted checkout UI, transactional Outbox HMAC webhook emitter | `M2 V1 Active (1522202)` |

---

## Just-In-Time Milestone Specs

- **M1 ([docs/subsystems/m1-core.md](m1-core.md))**: Approved & implemented.
- **M2 ([docs/subsystems/m2-commerce.md](m2-commerce.md))**: Approved & implemented (`249c1b0` + `paymux@1522202`).
- **M3 ([docs/subsystems/m3-multimodal.md](m3-multimodal.md))**: Approved & implemented (`650bd0a`).
- **M4 ([docs/subsystems/m4-distribution.md](m4-distribution.md))**: Approved & implemented (`a0a55fd`).
- **M5 ([docs/subsystems/m5-console.md](m5-console.md))**: Approved & implemented on `work/m5-console` (`163edd3`).
- **M6 ([docs/subsystems/m6-polish.md](m6-polish.md))**: Approved & implemented on `work/m6-polish` (`4e50f0c`); awaiting merge review.
- **M7 ([docs/subsystems/m7-arco.md](m7-arco.md))**: Superseded by M12 after M11-0 retired the legacy visual gates.
- **M8 ([docs/subsystems/m8-managed-compute.md](m8-managed-compute.md))**: Managed model deployment and GPU compute control plane. Modal and ACE-Step 1.5 verified, pending merge review.
- **M9** · [Multi-cloud workloads and GPU resources](m9-multi-cloud-compute.md) covers accepted M9.1 contracts, M9.2 workload import, cloud CPU preparation, streaming and GPU leases. [Acceptance A](m9-multi-cloud-compute.md#12-验收-a-第三轮实测) recorded live SDXL inference on all three targets and rollback between revisions on one Pod. Cross-cloud switching remains unverified. M9.3 awaits acceptance of A.
- **New API provider parity research**. [Clean-Room provider and protocol audit](newapi-provider-parity-research.md) covers the RelayMux and Wanflux gap analysis, implementation phases, and merge decisions.
- **M10 ([docs/subsystems/m10-pricing-guardrails-perf.md](m10-pricing-guardrails-perf.md))**: Approved & implemented on local `main` (A `2323bfd`, B `90f3b43`, C `acf662d`). Covers procurement forms and margin visibility, keyword and external moderation, and transport performance.
- **M10.1 ([docs/subsystems/m10-1-multimodal-pricing-ux.md](m10-1-multimodal-pricing-ux.md))**: Implemented on local `main`. Adds unit-native multimodal retail forms (per-second / per-image / per-1K-chars + resolution/size tiers), cross-meter `max_per_unit` margin guard without truncating settlement, `gemini-image` token usage reporting, and readable pricing across Admin, Portal, and Docs.
- **M10.2 ([docs/subsystems/m10-2-guardrails-pool-portal-ux.md](m10-2-guardrails-pool-portal-ux.md))**: Implemented on local `main`. Covers user-defined guardrail rule categories, moderation endpoint failover with circuit breakers and proxy binding, and versioned Portal announcement dismissal with synchronized unread counts.
- **M11 ([docs/subsystems/m11-setup-and-upgrade.md](m11-setup-and-upgrade.md))** — Complete locally, pending final approval. Covers legacy UI gate removal, first-run `/setup` with automatic key persistence, and Admin upgrade and rollback for systemd and Docker Compose. [Local verification](m11-setup-and-upgrade.md#5-本地验收记录)
- **M12 ([docs/subsystems/m12-openrouter-ui-rebuild.md](m12-openrouter-ui-rebuild.md))** — Complete locally, pending final approval. Dark defaults, named-host SSR branding, shared components, and the Docs, Portal, setup, and Admin redesign run on Tailwind v4, Radix UI, TanStack Table, React Day Picker v9, and VChart. [Local acceptance](m12-openrouter-ui-rebuild.md#6-本地验收记录)

## Invariant Checklist for Adding a New Subsystem

1. Register the package in its exact `L0`–`L5` layer in [docs/ARCHITECTURE.md](../ARCHITECTURE.md), [docs/code-standards.md](../code-standards.md), and `internal/archtest/ratchet_test.go`.
2. Define framework-free domain types in `internal/domain/` first (`int64` micro-units for any monetary field).
3. Declare its merge tier in this table (and `.github/CODEOWNERS` if Red).
4. Add deterministic tests using isolated `t.TempDir()` or `:memory:` SQLite, keeping every production file `<= 600 LOC`.
