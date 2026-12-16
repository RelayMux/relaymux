# Subsystem Contracts & Ownership Map

Living index of RelayMux subsystems, architectural responsibilities, and merge-governance tiers. As each subsystem grows beyond M0, add `<subsystem>.md` in this directory capturing its state machine, invariants, and failure modes.

| Subsystem | Path | Merge Tier | Primary Responsibility | Status |
| :--- | :--- | :---: | :--- | :---: |
| Domain Core | `internal/domain/` | Yellow | Framework-free domain entities (`BrandConfig`, `HealthStatus`, `LicenseTier`), typed errors, invariants | M0 Active |
| Storage & Migrations | `internal/store/`, `migrations/` | **Red (CODEOWNERS)** | Dual-engine SQLite (`modernc`) + PostgreSQL (`pgx`) driver abstraction, embedded SQL migrations, `BrandStore` | M0 Active |
| Financial Ledger | `internal/ledger/` | **Red (CODEOWNERS)** | Exact minor-unit CAS Hold/Settle/Release accounting, multi-currency cost convergence, Margin Inversion Guard | M0 Contract / M1 Full |
| Auth & Licensing | `internal/auth/` | **Red (CODEOWNERS)** | Local identity, 2FA, virtual API keys, scope enforcement, Commercial White-Label License verification | M0 Contract / M1 Full |
| HTTP Edge & White-Label | `internal/api/`, `cmd/server/` | Yellow | Single-binary HTTP server, `/health`, `/api/v1/brand`, `/llms.txt`, `/openapi.json`, embedded SPA with zero-FOUC host brand SSR | M0 Active |
| Three-Surface Frontend | `web/` | Yellow | React 19 + TS + Vite + Tailwind + shadcn/ui split into `docs` / `portal` / `admin`, 3-layer tokens, ESLint visual guardrails, Playwright tests | M0 Active |
| Model-First Router | `internal/router/` | **Red (CODEOWNERS)** | Priority/weight/zone/sticky route selection, health probes, circuit breakers, failover | Planned M1 |
| LLM Protocol Core | `internal/protocol/` | Yellow | Canonical IR + OpenAI Chat / Responses / Anthropic / Gemini codecs + streaming SSE state machine | Planned M1 |
| Multimodal Async Engine | `internal/multimodal/` | Yellow | 6-state async jobs, poller, webhooks, S3/R2 SigV4 white-label media proxy | Planned M3 |
| Goja Plugin Runtime | `internal/pluginrt/`, `plugins/` | Green (Plugins) / Yellow (VM) | Pure-Go Goja sandbox + SSRF-guarded HTTP proxy + stateless upstream adapter packages | Planned M3 |

## Invariant Checklist for Adding a New Subsystem

1. Define framework-free types in `internal/domain/` first.
2. Declare its merge tier in this table (and `.github/CODEOWNERS` if Red).
3. Add deterministic unit tests with isolated temp/in-memory storage.
4. Keep external vendor quirks isolated from core billing, routing, and auth packages.
