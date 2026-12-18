# M3 Hard Specification · Multimodal 6-State Async, Goja Plugin Ecosystem & Guardrails Engine

**Status:** Implemented (`650bd0a`, merged to `main`).  
**Target Modules:** `Mod 0` (`ops` S3 backup/restore), `Mod 1` (`brand` extraction), `Mod 5` (`multimodal`, `media`, `pluginrt`, `plugins/*`, `cmd/adapter-cli`), `Mod 6` (`guardrails` rule & external engines), `Mod 7` (catalog-derived `/docs`, `/llms.txt`, `/openapi.json`, read-only `/mcp` + Admin UI).  
**Prerequisite:** M2 (`8ee5591`) + companion `paymux` V1 (`1522202`).  
**Clean-Room & License Note:** Goja (`github.com/dop251/goja`, MIT) is pure-Go (`CGO_ENABLED=0` safe). S3/R2 SigV4 signing, multimodal codecs, plugins, and guardrails engines are 100% original Go/JS code written from public vendor docs; zero GPL/AGPL code or heavy cloud SDKs.

---

## 1. Proposed Decisions (Confirm Before Coding)

| Decision | Proposed M3 behavior |
| :--- | :--- |
| **D1 · Unified Catalog** | Keep one `models` + `model_routes` registry for all modalities (`llm`, `image`, `video`, `audio`). Routes gain optional `plugin_id` + `plugin_config_json` referencing a Goja plugin. No separate multimodal tables and no `switch (vendor)` in core. |
| **D2 · 6-State Async & Billing** | Task lifecycle: `queued → submitting → in_progress → completed \| failed \| cancelled`. Pre-hold at admission (enforcing `access_tiers ∩ key_scope`, `max_async_tasks` concurrency cap, 5h/7d subscription windows + wallet opt-in + key budget); pin retail & procurement snapshots; settle exact metered usage on `completed`; atomically release hold on `failed`, `cancelled`, or timeout. |
| **D3 · Goja Sandbox** | Pure-Go Goja VM pool exposing strictly **5 hooks** (`manifest`, `submit`, `poll`, `cancel`, `normalizeUsage`) and **3 host primitives** (`host.http` strictly via `egress`, `host.crypto` HMAC/JWT/SHA256, `host.media.stage`). Zero ambient FS/network/env/timers; hard `5s` CPU interrupt per hook. |
| **D4 · Media Custody** | Pure-Go S3/R2 SigV4 client stages upstream media into a private bucket (`media_assets`). Customers receive short-lived signed white-label URLs (`GET /v1/media/{id}?exp=...&sig=...`, default 15m TTL) streaming bytes from RelayMux/custom domain — upstream vendor URLs never leave the server. |
| **D5 · Guardrails & First-Wave Plugins** | Ship RE2 keyword/regex rule engine + external OpenAI-compatible moderation engine (via `egress`) + tier/model exemptions + streaming Post rolling-window check. First-wave plugins: `openai-images`, `fal-video`, `kling-video`, `openai-audio`, plus build-time `cmd/adapter-cli`. |

---

## 2. Dual-Engine Migrations (`0005_m3_multimodal.sql`, SQLite + PostgreSQL mirrored)

| Table / Change | Key Columns (`*_micro` = int64) | Invariant |
| :--- | :--- | :--- |
| `ALTER model_routes` | `+ plugin_id TEXT`, `+ plugin_config_json TEXT DEFAULT '{}'` | Binds multimodal route to a registered plugin without splitting catalog tables. |
| `plugin_bundles` | `id`, `version`, `modality`, `manifest_json`, `source_js`, `sha256`, `enabled`, `updated_at` | Immutable SHA-256 per version; validated by contract test before activation. |
| `async_tasks` | `id PK`, `request_id UNIQUE FK→holds`, `user_id`, `api_key_id`, `model_id`, `provider_id`, `route_id`, `plugin_id`, `modality`, `status` (6-state CHECK), `upstream_task_id`, `result_json`, `error_code`, `webhook_url`, `webhook_secret_enc`, `poll_attempts`, `next_poll_at`, `lease_until`, `timeout_at` | CAS state transitions only; `lease_until` prevents duplicate polling across workers; terminal state settles or releases `holds` atomically. |
| `task_webhook_deliveries` | `event_id PK`, `task_id FK→async_tasks`, `url`, `payload_json`, `status`, `attempts`, `next_retry_at`, `last_http_status`, `last_error` | Transactional Outbox inserted in the same tx as terminal task state; delivered via `egress` (SSRF-guarded) with `X-RelayMux-Signature`. |
| `media_assets` | `id PK`, `task_id`, `user_id`, `storage_key`, `content_type`, `size_bytes`, `sha256`, `status` (`staging\|ready\|expired\|deleted`), `expires_at` | Upstream vendor URLs are never persisted in customer-facing `result_json` or returned over HTTP. |
| `guardrail_rules` | `id PK`, `name`, `kind` (`keyword\|regex`), `pattern`, `category`, `scope` (`pre\|post\|both`), `action` (`shadow\|enforce`), `enabled` | Compiled via Go `regexp` (RE2 linear-time, zero ReDoS); invalid patterns rejected on save. |
| `backup_runs` | `id PK`, `trigger` (`manual\|scheduled`), `storage_key`, `size_bytes`, `sha256`, `status`, `error`, `created_at` | Tracks automated S3/R2 snapshots and verification checksums. |

---

## 3. Core Invariants

1. **Unidirectional DAG & Build-Time Isolation**: `internal/multimodal`, `internal/media`, `internal/pluginrt`, and `internal/guardrails` live at `L4`; `internal/ops` at `L0`; `internal/brand` at `L1`. `cmd/adapter-cli` lives at `L5` and is **never** imported by `cmd/server` or `internal/*` (enforced by `internal/archtest`).
2. **6-State Machine & Crash Recovery**:
   - Allowed transitions: `queued → submitting`, `submitting → in_progress | completed | failed`, `in_progress → completed | failed | cancelled`, `queued → cancelled`.
   - Active `queued`/`submitting`/`in_progress` tasks count against the user's `max_async_tasks` limit (honoring `bypass_rate_limits`).
   - Poller acquires leased batches (`lease_until`), invokes `plugin.poll`, enforces task `timeout_at`, and commits terminal state + `FinalizePurchase` (or `Release`) + customer webhook Outbox atomically.
3. **Goja Sandbox Security**: Every plugin call runs inside a bounded Goja VM with no global `require`, `fs`, `process`, or raw sockets. `host.http` strips hop-by-hop headers, enforces response body caps (`<= 20 MiB`), scrubs provider credentials, and traverses `internal/egress` with the route provider's `EgressMode`/`ProxyID`. `host.media.stage` caps download size (`<= 256 MiB`, configurable) and enforces `egress` SSRF protection before streaming to S3/R2.
4. **White-Label Media & Discovery Firewall**:
   - Customer task payloads return only `GET /v1/media/{asset_id}?exp=...&sig=...` (HMAC-SHA256 signed with master secret, constant-time verified, `Cache-Control: private, max-age=...`).
   - `/llms.txt`, `/openapi.json`, and read-only `/mcp` generate dynamically from enabled `visible_in_storefront` models and plans, passing the Go White-Label JSON/Text Firewall test (zero `provider|upstream|cost|route|proxy|margin` or vendor host leakage).
5. **Customer Webhook Safety**: Optional `webhook_url` on async submissions is validated (`https://` in prod) and delivered strictly through `internal/egress` (blocking loopback/private/metadata SSRF!) with `X-RelayMux-Event-Id`, `X-RelayMux-Timestamp`, `X-RelayMux-Signature: v1=<hex(HMAC-SHA256(secret, ts + "." + raw_body))>` and exponential backoff retries.
6. **Guardrails Engine Safety**: `off` by default; `shadow` logs/records violations without blocking; `enforce` returns `400 content_blocked`. Streaming Post moderation inspects a rolling text window (flushing clean chunks with minimal TTFT impact) and aborts the SSE stream cleanly on enforced violation. External moderation calls use `internal/egress` with a strict 2s timeout obeying `fail_open` / `fail_closed`.
7. **S3 Backup Consistency**: SQLite backups use `VACUUM INTO` temp snapshot before streaming to S3/R2 with SHA-256 verification; PostgreSQL backups export consistent logical snapshots. Restore verifies SHA-256 before applying.

---

## 4. HTTP & MCP Contracts (New in M3)

- **Data Plane (API key auth, keyless `401` guard)**:
  - `POST /v1/images/generations` (sync or async via unified `models`/`model_routes`)
  - `POST /v1/videos` (submits async task → `202 Accepted` `{id, status: "queued", model, created_at}`)
  - `POST /v1/audio/transcriptions`, `POST /v1/audio/speech`
  - `GET /v1/tasks`, `GET /v1/tasks/{id}`, `POST /v1/tasks/{id}/cancel`
  - `GET /v1/media/{id}?exp=&sig=` (short-lived signed white-label media streaming; no API key required while signature valid)
- **Live AI Discovery (public, `whiteLabelStrict`)**:
  - `GET /llms.txt` — live Markdown specification generated from `catalog` + `BrandConfig`
  - `GET /openapi.json` — live OpenAPI 3.1 covering LLM + multimodal + task endpoints
  - `POST /mcp` — read-only MCP JSON-RPC 2.0 (`initialize`, `tools/list`, `tools/call`: `list_models`, `get_model_spec`, `list_plans`)
- **Admin APIs (session + admin role + CSRF)**:
  - `GET|POST|PUT|DELETE /api/v1/admin/plugins`, `POST /api/v1/admin/plugins/{id}/test`
  - `GET /api/v1/admin/tasks`, `POST /api/v1/admin/tasks/{id}/cancel`
  - `GET|POST|PUT|DELETE /api/v1/admin/guardrails/rules`
  - `PUT /api/v1/admin/settings` (extends encrypted settings with `media_s3`, `backup_s3`, `guardrails.external_url/api_key/exempt_tiers`)
  - `GET /api/v1/admin/ops/backups`, `POST /api/v1/admin/ops/backups/run`
- **Build-Time CLI (`cmd/adapter-cli`)**:
  - `adapter-cli generate --spec <vendor-doc.md> --out plugins/<name>/` → emits `plugin.js`, `manifest.json`, and `contract_test.json` (Golden fixture)
  - `adapter-cli verify plugins/<name>/` → executes the plugin inside the real `internal/pluginrt` Goja sandbox against mock HTTP fixtures and asserts all 5 hooks + zero upstream URL leakage.

---

## 5. Explicit M3 Non-Goals

No New API migrator CLI (`cmd/migrator`, M4/optional); no cross-platform release signing pipeline (M4); no commercial license key verification cryptosystem (M4); no embedded GPU compute orchestration in M3 (managed model deployment is proposed separately as M8 `Mod 9 compute`, spec pending approval); no concrete payment SDKs in `relaymux` (permanent); no LLM-assisted gateway decision logic at runtime (permanent; routing/translation stays deterministic, normal customer requests may still forward to LLM models, and `cmd/adapter-cli` stays build-time only).

---

## 6. Acceptance Tests & Implementation Order

- **Acceptance Gates**:
  - **Unified Registry**: Single `models`/`model_routes` table serves LLM chat + async video + image + audio; `cost_spec_json` Margin Guard blocks lossy multimodal routes identically to LLM routes.
  - **6-State & Billing**: Concurrent async submissions respect `max_async_tasks`, subscription windows, and key budgets; `completed` settles exact duration/image counts; `failed`/`cancelled`/timeout releases 100% of hold; customer webhook replays/retries use fixed `event_id` and block private-IP SSRF.
  - **Sandbox & Media**: Infinite-loop JS plugin is terminated cleanly by 5s interrupt; plugin SSRF attempt via `host.http` is blocked by `egress`; staged media serves bytes via `/v1/media/{id}` with valid HMAC, rejects expired/tampered signatures (`403`), and never leaks upstream vendor URLs.
  - **Adapter CLI & Guardrails**: `cmd/adapter-cli verify` passes all first-wave plugins and a newly generated plugin hot-loads safely; Guardrails RE2 + external engine pass `off`/`shadow`/`enforce` & `fail_open`/`fail_closed` including streaming Post moderation.
  - **Discovery & Backup**: `/llms.txt`, `/openapi.json`, and `/mcp` reflect newly published models live and pass the White-Label Firewall scan; S3 backup creates checksum-verified snapshot and restores cleanly to an empty DB; all Go/frontend/LOC/DAG/Playwright 3-viewport gates stay green.

### Implementation Sequence

1. **M3-1 · Migration `0005`, `internal/brand` L1 extract & `internal/media` S3/R2 SigV4 Custody**: Dual-engine schema, pure-Go SigV4 S3/R2 uploader/streamer, HMAC-signed `/v1/media/{id}` endpoint, SSRF-guarded staging.
2. **M3-2 · `internal/pluginrt` Goja Sandbox & First-Wave Plugins**: 5-hook VM runtime with `5s` interrupt guard, `host.http`/`host.crypto`/`host.media.stage` primitives, 4 core plugins (`openai-images`, `fal-video`, `kling-video`, `openai-audio`), plugin CRUD & hot-reload test API.
3. **M3-3 · `internal/multimodal` 6-State Async Engine, Poller & Customer Webhooks**: Atomic state machine, leased Poller + timeout recovery, `max_async_tasks` enforcement, financial Hold/Settle/Release integration, SSRF-guarded signed webhook Outbox, `/v1/images|videos|audio|tasks` endpoints.
4. **M3-4 · `internal/guardrails` Full Moderation Engine**: RE2 keyword/regex ruleset CRUD, external moderation engine via `egress`, tier/model exemptions, and SSE streaming Post moderation.
5. **M3-5 · Live Discovery (`/llms.txt`, `/openapi.json`, `/mcp`), `cmd/adapter-cli` & `internal/ops` S3 Backup**: Catalog-derived discovery + read-only MCP JSON-RPC + firewall tests; build-time `adapter-cli` generator & verifier; automated S3 backup/restore ops.
6. **M3-6 · Live Admin Console Extensions & Full Verification**: Wire Plugins, Async Tasks, Guardrails Rules, and Media/Backup Ops into `web/src/apps/admin/`, update Playwright 3-viewport E2E, run full CI iron gates, and document supervised `plugins/*` PR pilot rules.
