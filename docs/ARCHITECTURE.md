# RelayMux Architecture Constitution

**Project:** `RelayMux` (`relaymux.com` · `github.com/RelayMux/relaymux` · CLI `relaymux serve`)  
**Companion Repo (Private):** `paymux` (isolated payment gateway service; never embedded in `relaymux`)  
**License:** GNU AGPL-3.0 with Section 7 Additional Terms + Commercial White-Label Dual Licensing

---

## 1. Product Positioning & Core Pillars

RelayMux is a Model-First, white-label-ready commercial AI gateway and a control plane for deploying and selling self-hosted models across GPU platforms, shipped as a single static Go gateway binary (`CGO_ENABLED=0`) with an embedded React 19 SPA:

1. **Model-First Routing (Zero User-Group Mental Overhead)**: `models` and `model_routes` are the single first-class routing registry across **all modalities** (LLM, image, video, audio). Customer access is governed cleanly by `access_tiers ∩ api_key_scope`, physically separated from commercial subscription billing.
2. **Exact Fixed-Point Financial Core & Margin Inversion Guard**: Every monetary amount, balance, hold, fee, and debt uses exact `int64` fixed-point micro-units. Multi-currency procurement (USD/CNY, direct amounts or supplier points, metered or monthly contracts, fixed or synced FX) converges into a single base currency, blocking negative-margin routes unless explicitly exempted via audited `allow_lossy_failover`.
3. **Isolated Egress & Deterministic Data Plane**: Every southbound provider binds to an optional isolated egress proxy (`HTTP`/`HTTPS`/`SOCKS5h` remote DNS, Fail-Closed, SSRF-guarded). Runtime execution is 100% deterministic; AI assistance belongs strictly to build-time adapter generation (`cmd/adapter-cli`).
4. **Native White-Label & AI-Era Developer Experience**: Per-`Host` zero-FOUC SSR brand injection, physically split three-surface frontend (`docs`, `portal`, `admin`), S3/R2 SigV4 white-label media custody, and catalog-derived `/docs`, `/llms.txt`, `/openapi.json`, and read-only `/mcp` (`whiteLabelStrict`).
5. **Managed Model Deployment & Compute Control Plane (Mod 9 `compute`, planned)**: Tenant/operator Admin manages platform connections, versioned deployment templates/artifacts (model/dependency versions, weights source, resources, endpoint protocol), provider-neutral deployment drivers/capabilities (Modal first; local GPU, RunPod, Kubernetes later without fixed dates or identical-action promises), lifecycle/reconciliation, and explicit publication into the same Model-First catalog. The long-term lifecycle includes create/deploy, observe/health/reconcile, publish/withdraw, drain/stop, and iterative upgrades; inference protocols are chosen independently and serve through existing `providers`/`models`/`model_routes`, auth, ledger, and margin guard — never a parallel catalog. GPU workloads run on target platforms (including local GPUs) outside the gateway request process. Compute is optional in the same product: with it disabled, the static gateway needs no Runner or deployment credentials, and it never depends on Wanflux at runtime; M8's first Modal deployment path uses a versioned allowlisted Modal CLI Runner, required only when that path is enabled. Deployment credentials are operator-only, encrypted, audited, isolated from inference call credentials, and never exposed to customers. Go-side HTTP uses `internal/egress` fail-closed; subprocess Runners enforce their own bound fail-closed proxy/network policy with no direct fallback; local GPU private networks require explicitly authorized targets without weakening global SSRF defaults.

---

## 2. Ten-Module Blueprint + External `paymux`

RelayMux is partitioned into **10 unidirectional modules** in the primary repository plus one strictly external private companion repository (`paymux`):

| Module | Packages / Paths | Layer | Core Responsibilities |
| :--- | :--- | :---: | :--- |
| **Mod 0 · `foundation`** | `internal/domain`, `internal/store`, `internal/egress`, `internal/ops`, `migrations/`, `cmd/server` | `L0` (`cmd` at `L5`) | Pure-Go SQLite (`modernc`) & PostgreSQL (`pgx/v5`) dual engine; system-wide `int64` fixed-point micro-unit money types; **Per-Provider isolated egress proxy pool** (HTTP/HTTPS/SOCKS5h remote DNS + Fail-Closed + SSRF guard + credential redaction); structured observability, admin audit logs, and S3 backups. |
| **Mod 1 · `identity`** | `internal/auth`, `internal/brand`, `internal/ratelimit` | `L1` | Local accounts, TOTP 2FA, `HttpOnly` session cookies + CSRF; virtual API keys (`sk-rm-...`) via 4 extractors (`Bearer`, `x-api-key`, `x-goog-api-key`, `?key=`); **physically separate `access_tiers` ∩ key scope** (`whitelist_only` explicitly ignores bare `"*"`); 3-layer rate limits (RPM / concurrency / async cap) + `bypass_rate_limits` for vetted high-volume tenants; pre-routing keyless `401` probe guard; per-`Host` zero-FOUC white-label injection & AGPL-3.0 Section 7 attribution policy. |
| **Mod 2 · `catalog`** | `internal/catalog`, `internal/router`, `internal/pricingsync` | `L2` | **Single all-modality Model-First registry** (`providers`, `models`, `model_routes` with unified `cost_spec_json` + `allow_lossy_failover`; permanently forbids LLM/multimodal dual-table splits); route scheduler (`failover`, `weighted`, `X-RelayMux-Zone`, sticky cache affinity, circuit breakers, `Retry-After`, provider concurrency cap, zero-cost probes); upstream pricing sync (SSRF guard + `5×` jump block + dual-multiplier check). |
| **Mod 3 · `commerce`** | `internal/ledger`, `internal/pricing`, `internal/subscription`, `internal/payment` | `L3` | Single base-currency cost convergence (USD/CNY, direct amounts or supplier points, metered or monthly contracts, fixed or synced FX) + bank FX sync; tier-by-tier margin inversion guard; dynamic pre-hold estimator (CJK/media blocks) + atomic CAS `Hold/Settle/Release` + `user_debts` anti-overdraft; subscriptions with anchored 5-hour and 7-day limits (`subscription_plans` physically separate from `access_tiers`) with opt-in wallet fallback; redemption codes; thin `PaymentAdapter` + `paymux` HMAC-SHA256 idempotent webhook ingestion. |
| **Mod 4 · `llm`** | `internal/protocol`, `tests/golden/` | `L4` | Native Go 4-protocol Canonical IR conversion (OpenAI Chat / OpenAI Responses / Anthropic Messages / Google Gemini); deterministic SSE streaming state machine (`tool_calls` fragment assembly, thinking blocks, Prompt Cache accounting, TTFT, client-disconnect actual-usage settlement, model-name restoration); Golden SSE fixture regression suite. |
| **Mod 5 · `multimodal`** | `internal/multimodal`, `internal/media`, `internal/pluginrt`, `plugins/`, `cmd/adapter-cli` | `L4` (`cmd` at `L5`) | 6-state async task engine + Poller + signed customer Webhooks; S3/R2 SigV4 white-label short-lived signed streaming media custody; Goja JS sandbox (5 pure adapter hooks) + Go host secure primitives (`http` strictly via `egress`, `crypto.jwt/hmac`, `media.stage`); build-time `cmd/adapter-cli` AI plugin generator with contract unit tests. |
| **Mod 6 · `guardrails`** | `internal/guardrails` | `L4` | Optional data-plane Pre/Post content safety hooks (`off`/`shadow`/`enforce`, `fail_open`/`fail_closed`, keyword rules + external moderation engine + exemptions). Disabled by default; protects commercial operators from upstream bans. |
| **Mod 7 · `console`** | `internal/api`, `web/src/apps/{docs,portal,admin}`, `web/src/components` | `L5` | Single-source-of-truth generation from `catalog` for `/docs`, `/llms.txt`, `/openapi.json`, and read-only `/mcp` (`whiteLabelStrict`); React 19 + Arco Design Pro + three-layer tokens + component whitelist + physically split chunks (`docs`/`portal`/`admin`) + leak scanner + Playwright 3-viewport gate. |
| **Mod 8 · `distribution`** | `Dockerfile`, `docker-compose.yml`, `.github/workflows/`, `.agents/`, `docs/DEPLOYMENT.md` | `L5` / Ops | Linux (amd64/arm64) `CGO_ENABLED=0` static binaries & multi-arch Docker releases (GHCR); production deployment runbook; supervised `plugins/*` PR verification & `LESSONS.md` loop. |
| **Mod 9 · `compute`** | `internal/compute` (planned; Admin/HTTP & composition wiring in `internal/api`, `cmd/*` at `L5`) | `L4` (Admin at `L5`) | **Planned (M8 Draft).** Control plane for deploying and selling self-hosted models across GPU platforms: tenant/operator platform connections, versioned deployment templates/artifacts (model/dependency versions, weights source, resources, endpoint protocol), provider-neutral deployment driver/capabilities (Modal first; local GPU/RunPod/Kubernetes later without date or parity promises), lifecycle/reconciliation and explicit publication into the unified catalog, operator-only encrypted/audited deployment credentials, fail-closed egress, and optional same-product versioned Runner for allowlisted operations (no runtime Wanflux dependency; gateway needs no Runner or credentials when disabled). |
| **External · `paymux`** | Independent private repo (`D:\AgyRepo\RelayMux\paymux`) | External | Concrete payment processor SDKs (Alipay, WeChat Pay, Stripe, crypto, etc.), hosted checkout, and payment reconciliation. Talks to `relaymux` solely through signed HMAC-SHA256 webhooks into `internal/payment`. |

> `internal/compute` is a planned package for M8 and is not yet present. Registering it at `L4` in `internal/archtest/ratchet_test.go` (with `L5` Admin/composition wiring) is an implementation step.

---

## 3. Unidirectional DAG Dependency Iron Law

Internal Go packages MUST obey a strict layered Directed Acyclic Graph (**mechanically enforced by `internal/archtest/ratchet_test.go`**). Lower layers may NEVER import upper layers, `L1` and `L2` remain decoupled peers, and import cycles are strictly forbidden:

```mermaid
flowchart BT
  L0["L0 · foundation<br/>domain · store · egress · ops"]
  L1["L1 · identity<br/>auth · brand · ratelimit"]
  L2["L2 · catalog<br/>catalog · router · pricingsync"]
  L3["L3 · commerce<br/>ledger · pricing · subscription · payment"]
  L4["L4 · runtime & safety<br/>protocol · multimodal · media · pluginrt · guardrails · compute (planned)"]
  L5["L5 · composition & edge<br/>api · cmd/* · web"]

  L1 --> L0
  L2 --> L0
  L3 --> L0
  L3 --> L1
  L3 --> L2
  L4 --> L0
  L4 --> L1
  L4 --> L2
  L4 --> L3
  L5 --> L0
  L5 --> L1
  L5 --> L2
  L5 --> L3
  L5 --> L4
```

### Layer Rules
- **`L0` (`domain`, `store`, `egress`, `ops`)**: `internal/domain` imports **zero** other `internal/*` packages. `store`, `egress`, and `ops` may import `internal/domain` (and `migrations` for `store`). No `L0` package may import `L1`–`L5`.
- **`L1` (`auth`, `brand`, `ratelimit`)**: May import `L0` and acyclic `L1` peers. Must NOT import `L2`–`L5`.
- **`L2` (`catalog`, `router`, `pricingsync`)**: May import `L0` and acyclic `L2` peers. Must NOT import `L1` or `L3`–`L5`.
- **`L3` (`ledger`, `pricing`, `subscription`, `payment`)**: May import `L0`–`L2` and acyclic `L3` peers. Must NOT import `L4`–`L5`.
- **`L4` (`protocol`, `multimodal`, `media`, `pluginrt`, `guardrails`, and planned M8 `compute`)**: May import `L0`–`L3` and acyclic `L4` peers. Must NOT import `L5`.
- **`L5` (`api`, `cmd/*`)**: Composition root wiring `L0`–`L4` together.
- **M8 planned `compute` registration**: `internal/compute` is reserved at `L4`; Admin/HTTP publication and composition live at `L5` (reusing or extracting shared pricing/access/margin policy without `compute` importing `api`). Register the package in `internal/archtest/ratchet_test.go` as the first M8 implementation step.

---

## 4. Permanent Non-Goals

These boundaries are permanent architectural rejections — never reintroduce them:

1. **No Payment Processor SDKs in `relaymux`**: Concrete payment provider SDKs, merchant credentials, and checkout flows live exclusively in the private `paymux` repository.
2. **No Sub2API Auth or User-Group Coupling**: RelayMux never couples its identity, virtual keys, or routing model to Sub2API authentication schemes or channel-first user groups.
3. **No Dual LLM / Multimodal Tables**: `models` and `model_routes` (with unified `cost_spec_json`) form the single permanent catalog and routing registry across all modalities.
4. **No LLM-Assisted Gateway Logic at Runtime**: Routing, protocol translation, billing, and policy decisions stay deterministic Go/Goja execution and never call an LLM to decide how to handle a request; normal customer requests may still forward to LLM models. AI-assisted generation exists only in build-time `cmd/adapter-cli`.
5. **No `switch (vendor)` in Core Packages**: Core routing, ledger, auth, and protocol state machines stay vendor-agnostic; vendor-specific HTTP quirks live in codecs or Goja plugins.
6. **No In-Process GPU Workloads or Runtime Wanflux Coupling**: Managed compute runs GPU workloads on target platforms (including local GPUs) outside the gateway request process, never depends on Wanflux at runtime, never copies shared-file plaintext credentials/state keys or account-impersonation patterns, and never leaks deployment credentials/logs to users. Deployment jobs remain separate from customer inference task queues/Poller and billing meters.

---

## 5. Core Data Model (Model-First ER Overview)

```mermaid
erDiagram
  EGRESS_PROXIES ||--o{ PROVIDERS : "isolates egress"
  PROVIDERS ||--o{ MODEL_ROUTES : "supplies"
  MODELS ||--o{ MODEL_ROUTES : "routed by (all modalities)"
  ACCESS_TIERS ||--o{ USERS : "default tier"
  USERS ||--o{ API_KEYS : "owns sk-rm-*"
  USERS ||--o{ USER_SUBSCRIPTIONS : "subscribes"
  SUBSCRIPTION_PLANS ||--o{ USER_SUBSCRIPTIONS : "defines rolling quota"
  USERS ||--o{ HOLDS : "pre-auth CAS holds"
  USERS ||--o{ LEDGER_ENTRIES : "int64 micro-unit ledger"
  USERS ||--o{ USER_DEBTS : "tracks overdraft"
  API_KEYS ||--o{ USAGE_RECORDS : "records consumption"
  API_KEYS ||--o{ ASYNC_TASKS : "submits multimodal jobs"
  ASYNC_TASKS ||--o{ MEDIA_ASSETS : "custodies via S3/R2"
  BRAND_CONFIGS ||--o{ DOMAINS : "maps Host SSR"
```

- **Storage Engines**: Single codebase targeting pure-Go **SQLite** (`modernc.org/sqlite`, `CGO_ENABLED=0`, WAL) out of the box and **PostgreSQL** (`pgx/v5`) via configuration switch, with dialect-explicit mirrored SQL migrations in `migrations/sqlite/` and `migrations/postgres/`.
- **Physical Table Separation**: `access_tiers` (model access eligibility) and `subscription_plans` / `user_subscriptions` (commercial subscription quota monetization) are permanently separate tables so operational access control never entangles with billing plans.
- **Managed Compute Publication (M8 Planned)**: Deployment records/versions live in the planned `compute` control-plane store and publish explicitly into existing `providers`/`models`/`model_routes` after price/access/margin validation; there is no parallel model catalog, and successful remote deploys never auto-sell or overwrite human-maintained catalog settings.

---

## 6. Runtime White-Label SSR & Three-Surface Frontend

1. **Zero-FOUC Server-Side Brand Injection**: Every HTML request resolves `BrandConfig` by normalized `Host` header (falling back to `"default"`), injecting sanitized `<title>`, `<meta>`, `<link rel="icon">`, `<style id="brand-tokens">`, and XSS-escaped `<script>window.__BRAND__=...</script>` before the first byte. AGPL-3.0 Section 7 attribution remains locked unless a Commercial White-Label License enables `hideAttribution`.
2. **Physical Three-Surface Split (`web/`)**:
   - `docs` (`/`, `/docs/*`): Public white-label documentation, model catalog, request inspector, and AI discovery (`/llms.txt`, `/openapi.json`, `/mcp`).
   - `portal` (`/portal/*`): Customer workspace strictly free of admin/supplier/procurement/cost terminology.
   - `admin` (`/admin/*`): Operator routing cockpit, margin-inversion guard, multi-currency analytics, provider settlement, and brand management.
   - Enforced across three layers: ESLint cross-surface import bans, Vite `manualChunks` physical chunks (`chunk-docs`, `chunk-portal`, `chunk-admin`), and post-build leak scanning (`pnpm run check:whitelabel`).

---

## 7. Milestone Progression

Execution sequence, objective Pass/Fail gates, Non-Goals, and commit ledger are tracked exclusively in [docs/ROADMAP.md](ROADMAP.md). Just-in-time subsystem specs live under [docs/subsystems/](subsystems/README.md). The M8 managed-compute spec is in [docs/subsystems/m8-managed-compute.md](subsystems/m8-managed-compute.md) (Draft, not implemented).
