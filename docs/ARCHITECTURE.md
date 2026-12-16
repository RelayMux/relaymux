# RelayMux Architecture

**Project:** `RelayMux` (`relaymux.com` · `github.com/RelayMux/relaymux` · CLI `relaymux serve`)  
**License:** GNU AGPL-3.0 with Section 7 Additional Terms + Commercial White-Label Dual Licensing

---

## 1. Product Positioning & Core Pillars

RelayMux is a Model-First, white-label-ready commercial AI gateway delivered as a single Go binary with an embedded React 19 SPA:

1. **Model-First Routing (Zero User-Group Mental Overhead)**: `models` and `model_routes` are first-class routing entities. Each `(model, provider)` route independently governs priority, weight, zone affinity, sticky session policy, and procurement cost. Customer access is governed cleanly by `Plan Tier ∩ API Key Scope`.
2. **Multi-Currency True Gross Margin & Inversion Guard**: Procurement supports live USD FX, 1:1 CNY relays, custom FX rates, and zero-marginal-cost fixed-monthly pools (such as CPA). All costs converge into a single base currency per request, computing exact gross profit while blocking negative-margin misconfigurations at configuration time.
3. **Decoupled Procurement & Monetization**: Any mix of OAuth pools, official vendor APIs, compatible relays, or external private GPU HTTP endpoints can power any commercial packaging: pay-as-you-go wallet credits, rolling daily/weekly/monthly subscriptions with wallet fallback, validity packs, redemption codes, and referral rebates.
4. **Native White-Label & AI-Era Developer Experience**: Multi-domain host-based SSR brand injection (`--brand-accent`, title, meta, favicon, `window.__BRAND__`), white-label media proxying (S3/R2 SigV4 + short-lived signed URLs), and auto-generated `/llms.txt`, `/openapi.json`, and read-only `/mcp`.
5. **AI-Native Upstream Adapter Ecosystem**: Deterministic execution in the Go core; build-time AI tooling (`cmd/adapter-cli`) generates audited, test-backed Goja plugins for long-tail multimodal vendors without recompiling the gateway binary.

---

## 2. Five-Layer System Architecture

```mermaid
flowchart TB
  subgraph Edge["1. White-Label Edge & Developer Portal (Go HTTP + Embedded React SPA)"]
    Brand["Multi-Domain Host Brand Injection"]
    NorthAPI["Northbound APIs: Chat / Responses / Messages / Gemini / Images / Audio / Videos / Tasks"]
    DevDocs["White-Label Docs: /docs · /llms.txt · /openapi.json · /mcp"]
    PortalUI["React 19 SPA (Physically Split: docs / portal / admin)"]
  end

  subgraph Brain["2. Model-First Routing & Resilience Brain"]
    Registry["Model Registry & Capability Catalog"]
    Selector["Route Selector: Priority / Weight / Zone / Sticky Session"]
    Resilience["Health Probes · Circuit Breakers · Automatic Failover"]
  end

  subgraph Commerce["3. Commerce, Billing & Financial Core"]
    AuthLimit["Local Auth + 2FA · Virtual Keys · Rate & Concurrency Gates"]
    Pricing["Multi-Currency Cost Convergence · Retail Pricing · Margin Inversion Guard"]
    Ledger["CAS Atomic Ledger: Hold / Settle / Release"]
    SubEngine["Subscription Engine: Rolling Period Windows + Wallet Fallback"]
  end

  subgraph Runtime["4. Deterministic Protocol Core & Plugin Runtime"]
    LLMCore["Go Native 4-Protocol LLM Core + Canonical IR + Streaming SSE State Machine"]
    AsyncEngine["6-State Multimodal Async Engine + Poller + Webhook Dispatcher"]
    MediaProxy["White-Label Media Custody (S3 / R2 SigV4 + Signed Streaming)"]
    PluginVM["Goja Pure-Go JS Sandbox + SSRF-Guarded Host HTTP Proxy"]
  end

  subgraph South["5. Southbound Suppliers (Equal HTTP Providers)"]
    CPA["Lightweight OAuth Pools (CPA / CLIProxyAPI)"]
    Official["Official APIs (OpenAI / Anthropic / Gemini / Fal / Volc / Kling)"]
    Relay["Compatible Downstream Relays"]
    PrivateGPU["External GPU / Custom Compute HTTP Services"]
  end

  Edge --> AuthLimit
  AuthLimit --> Registry
  Registry --> Selector
  Selector --> Resilience
  AuthLimit <--> Ledger
  AuthLimit <--> SubEngine
  Pricing --> Ledger
  Resilience --> LLMCore
  Resilience --> AsyncEngine
  AsyncEngine <--> MediaProxy
  AsyncEngine --> PluginVM
  LLMCore --> South
  PluginVM --> South
```

### Architectural Boundaries

- **No heavy GPU/cloud orchestration inside the gateway**: Cloud compute provisioning and private weight hosting are strictly external standard HTTP providers, never embedded in this repository.
- **No `switch (vendor)` in the core**: Authentication, rate limiting, billing, idempotency, polling, media proxying, and retries live solely in the Go core. Adapters perform stateless translation only.
- **Compile-time AI, deterministic runtime**: Never invoke LLMs on live gateway traffic to translate payloads.

---

## 3. Core Data Model (Model-First ER)

```mermaid
erDiagram
  MODELS ||--o{ MODEL_ROUTES : "has routes"
  PROVIDERS ||--o{ MODEL_ROUTES : "supplies"
  USERS ||--o{ API_KEYS : "owns"
  USERS ||--o{ USER_SUBSCRIPTIONS : "subscribes"
  PLANS ||--o{ USER_SUBSCRIPTIONS : "defines"
  USERS ||--o{ LEDGER_ENTRIES : "transacts"
  API_KEYS ||--o{ USAGE_RECORDS : "generates"
  API_KEYS ||--o{ ASYNC_TASKS : "submits"
  ASYNC_TASKS ||--o{ MEDIA_ASSETS : "produces"
  BRAND_CONFIGS ||--o{ DOMAINS : "maps host"
```

- **Storage Engines**: Single codebase targeting pure-Go **SQLite** (`modernc.org/sqlite`, `CGO_ENABLED=0`, WAL mode) out of the box and **PostgreSQL** (`pgx/v5`) via configuration switch, with dialect-explicit SQL migrations in `migrations/sqlite/` and `migrations/postgres/`.
- **M0 Table Bootstrap**: `schema_migrations` and `brand_configs` are initialized and exercised in M0 to validate dual-engine schema migration and per-host SSR white-label brand resolution.

---

## 4. Runtime White-Label Injection & Three-Surface Frontend

1. **Zero-FOUC Server-Side Brand Injection (`cmd/server` + `internal/api`)**:
   - Every HTML document request resolves the tenant `BrandConfig` by normalized HTTP `Host` header (falling back to the default brand record).
   - The server injects `<title>`, `<meta name="description">`, `<link rel="icon">`, `<style id="brand-tokens">` (setting `--brand-accent` and derived runtime overrides), and a safely JSON-escaped `<script>window.__BRAND__=...</script>` into the embedded `index.html` before sending the first byte.
   - Unless a valid Commercial White-Label License enables `hideAttribution`, AGPL-3.0 Section 7 attribution remains rendered and locked.
2. **Physical Three-Surface Split (`web/`)**:
   - `docs` (`/`, `/docs/*`): Public white-label documentation, model catalog, live request inspector, and AI agent discovery (`/llms.txt`, `/openapi.json`, `/mcp`).
   - `portal` (`/portal/*`): Customer workspace (subscription progress, wallet, consumption, quick connect, API keys). Strictly isolated from admin/provider/cost vocabulary.
   - `admin` (`/admin/*`): Operator console (Model-First routing cockpit, margin-inversion guard, multi-currency analytics, provider settlement, white-label settings).
   - Enforced at three layers: ESLint cross-surface import bans, Vite `manualChunks` physical chunk isolation (`chunk-docs`, `chunk-portal`, `chunk-admin`), and post-build bundle leak scanning.

---

## 5. Repository Layout

```text
relaymux/
├── .agents/                 # Sandbox warmup & developer environment notes
├── .github/
│   ├── CODEOWNERS           # Human-approval redlines (ledger/auth/migrations/CI/license)
│   └── workflows/test.yml   # Iron-gate CI (gofmt, cross-OS vet, race, lint, leaks, Playwright)
├── AGENTS.md                # Concise Agent entrypoint
├── LESSONS.md               # Nightly rework distillation (3-day promotion rule)
├── LICENSE                  # GNU AGPL-3.0 + Section 7 Additional Terms
├── cmd/server/              # Single-binary entrypoint (`relaymux serve`)
├── docs/
│   ├── ARCHITECTURE.md      # This blueprint
│   ├── DESIGN.md            # Visual constitution & 3-layer token contract
│   ├── code-standards.md    # Permanent engineering & verification rules
│   ├── contributors.md      # Intake, security checks & attribution policy
│   └── subsystems/README.md # Subsystem contracts & merge tiers
├── internal/
│   ├── api/                 # HTTP mux, /health, /api/v1/brand, /llms.txt, SPA + brand SSR
│   ├── auth/                # [REDLINE] Identity, virtual keys, permissions, license verification
│   ├── domain/              # Framework-free domain models & sentinel errors
│   ├── ledger/              # [REDLINE] CAS atomic ledger, cost convergence, margin guard
│   └── store/               # SQLite (modernc) & PostgreSQL (pgx) store + migration runner
├── migrations/              # [REDLINE] Embedded SQLite & PostgreSQL SQL migrations
└── web/                     # React 19 + TS + Vite + Tailwind + shadcn/ui + Playwright
```

---

## 6. Milestone Roadmap

- **M0 (Foundation & Visual Constitution)**: Repo governance, dual SQLite/PG store skeleton, single-binary `go:embed` + host-based brand injection, three-surface React shell with 3-layer tokens + ESLint visual guardrails, CI iron gates + Playwright light/dark/mobile smoke tests.
- **M1 (Model-First LLM Core)**: `providers`, `models`, `model_routes` CRUD, routing selector (priority/weight/zone/sticky/failover), 4-protocol LLM Canonical IR + golden SSE fixtures, CAS ledger Hold/Settle/Release, virtual keys.
- **M2 (Commerce & Full White-Label Console)**: Multi-currency cost convergence, margin analytics & guard enforcement, rolling subscription engine, redemption/payment hooks, complete interactive admin/portal/docs views.
- **M3 (Multimodal Async Engine & Plugin Ecosystem)**: 6-state async jobs, poller, webhooks, S3/R2 signed media proxy, Goja plugin VM, core adapters, `cmd/adapter-cli`, live OpenAPI & read-only MCP.
- **M4 (Distribution & Migration)**: Cross-platform signed release binaries & Docker images, New API lossless migration CLI, commercial white-label license verification.
