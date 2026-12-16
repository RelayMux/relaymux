# M1 Hard Specification · Model-First LLM Core Loop

**Status:** Approved & Implemented (M1 Complete)  
**Target Modules:** `Mod 0` (`egress`), `Mod 1` (`auth`, `ratelimit`), `Mod 2` (`catalog`, `router`), `Mod 3` (`ledger`), `Mod 4` (`protocol`, `tests/golden`), `Mod 7` (data-plane & minimal admin CRUD routes in `api`)  
**Fixed-Point Unit Convention:** All monetary amounts use `int64` **micro-credits** (`1 credit = 1_000_000 micro`). Zero `float64` in balance, hold, fee, or debt storage/mutation.

---

## 1. Dual-Engine SQL Migration Draft (`0002_m1_core.sql`)

Mirrored in `migrations/sqlite/0002_m1_core.sql` and `migrations/postgres/0002_m1_core.sql`.  
**Dialect mapping:** SQLite `INTEGER PRIMARY KEY AUTOINCREMENT` ↔ PG `BIGSERIAL PRIMARY KEY`; SQLite `INTEGER` booleans (`0/1`) ↔ PG `BOOLEAN` (`FALSE/TRUE`); SQLite `TEXT` timestamps (`CURRENT_TIMESTAMP`) ↔ PG `TIMESTAMPTZ` (`NOW()`). All IDs referenced by external APIs are `TEXT` (UUID/slug) or `BIGINT`.

| Table | Primary Key & Unique Constraints | Key Columns (`*_micro` = `BIGINT` / `INTEGER` int64) | Key Indexes / Notes |
| :--- | :--- | :--- | :--- |
| `egress_proxies` | `id TEXT PK`, `UNIQUE(name)` | `name`, `protocol` (`http`/`https`/`socks5h`), `host`, `port`, `username`, `password_enc`, `enabled`, `created_at`, `updated_at` | `socks5` normalized to `socks5h` on write; credentials encrypted at rest (`AES-256-GCM`). |
| `users` | `id TEXT PK`, `UNIQUE(email)` | `email`, `password_hash` (Argon2id/bcrypt), `role` (`admin`/`user`), `status` (`active`/`disabled`), `balance_micro`, `held_micro`, `version BIGINT NOT NULL DEFAULT 0`, `totp_secret_enc`, `totp_enabled`, `created_at`, `updated_at` | `CHECK (balance_micro >= 0 AND held_micro >= 0)`; CAS updates predicate on `balance_micro >= ?`. |
| `sessions` | `id TEXT PK`, `UNIQUE(token_hash)` | `user_id FK→users(id) ON DELETE CASCADE`, `token_hash`, `csrf_token`, `expires_at`, `ip_addr`, `user_agent`, `created_at` | Index `(user_id)`, `(expires_at)`. `HttpOnly; SameSite=Lax; Secure` cookie. |
| `access_tiers` | `id TEXT PK`, `UNIQUE(slug)` | `slug`, `name`, `allowed_models_json` (default `'["*"]'`), `rpm_limit` (def `60`), `max_concurrency` (def `5`), `max_async_tasks` (def `5`), `is_default`, `sort_order`, `created_at`, `updated_at` | **Physically decoupled from M2 `subscription_plans`.** Seed `default` tier on migration. |
| `user_tier_overrides` | `user_id TEXT PK FK→users(id) ON DELETE CASCADE` | `tier_id FK→access_tiers(id)`, `rpm_limit_override NULL`, `max_concurrency_override NULL`, `max_async_tasks_override NULL`, `bypass_rate_limits` (def `0`/`FALSE`), `updated_by`, `updated_at` | Enables VIP/downstream `bypass_rate_limits` and per-user tier/limit overrides. |
| `api_keys` | `id TEXT PK`, `UNIQUE(key_hash)` | `user_id FK→users(id) ON DELETE CASCADE`, `name`, `key_prefix` (`sk-rm-xxxx...`), `key_hash` (SHA-256 hex), `allowed_models_json` (`'["*"]'`), `rpm_limit NULL`, `max_concurrency NULL`, `status` (`active`/`revoked`), `expires_at NULL`, `last_used_at NULL`, `created_at`, `updated_at` | Index `(user_id, status)`. Raw secret `sk-rm-<32B-base62>` returned once at creation. |
| `providers` | `id TEXT PK`, `UNIQUE(name)` | `name`, `protocol_type` (`openai_chat`/`openai_responses`/`anthropic`/`gemini`), `base_url`, `api_key_enc`, `extra_headers_json`, `egress_mode` (`direct`/`proxy_required`), `proxy_id NULL FK→egress_proxies(id) ON DELETE RESTRICT`, `timeout_ms` (def `120000`), `max_concurrency` (def `20`), `health_status` (`unknown`/`healthy`/`circuit_open`), `circuit_open_until NULL`, `last_error`, `enabled`, `created_at`, `updated_at` | `ON DELETE RESTRICT` prevents deleting an active proxy bound to a provider. |
| `models` | `id TEXT PK` | `display_name`, `modality` (`llm`/`image`/`video`/`audio`/`embedding`, def `'llm'`), `access_mode` (`public`/`whitelist_only`), `routing_strategy` (`failover`/`weighted`), `sticky_enabled`, `sticky_ttl_sec` (def `1800`), `billing_mode` (`per_token`/`per_call`), `input_micro_per_1m`, `output_micro_per_1m`, `cache_read_micro_per_1m`, `cache_write_micro_per_1m`, `fixed_micro`, `min_hold_micro`, `retail_spec_json` (extensible M2/M3 tiers), `visible_in_storefront`, `enabled`, `sort_order`, `created_at`, `updated_at` | **Permanent single all-modality catalog table.** Index `(enabled, modality, sort_order)`. |
| `model_routes` | `id TEXT PK`, `UNIQUE(model_id, provider_id, upstream_model)` | `model_id FK→models(id) ON DELETE CASCADE`, `provider_id FK→providers(id) ON DELETE CASCADE`, `upstream_model`, `priority` (lower=first, def `10`), `weight` (def `100`), `zone` (def `''`), `cost_spec_json` (`'{}'`), `allow_lossy_failover` (def `0`/`FALSE`), `enabled`, `created_at`, `updated_at` | Index `(model_id, enabled, priority, id)`, `(provider_id)`. Unified for all modalities. |
| `holds` | `request_id TEXT PK` | `user_id FK→users(id)`, `api_key_id FK→api_keys(id)`, `model_id`, `endpoint`, `hold_micro`, `settled_micro`, `status` (`held`/`settled`/`released`), `created_at`, `updated_at` | Index `(user_id, status, created_at)`. Atomic state transition guards double-settle/release. |
| `ledger_entries` | `id TEXT PK`, `UNIQUE(idempotency_key)` | `request_id`, `user_id FK→users(id)`, `api_key_id NULL`, `event_type` (`topup`/`hold`/`settle`/`release`/`debt_incurred`/`debt_repay`/`adjust`), `delta_micro`, `balance_after_micro`, `note`, `idempotency_key`, `created_at` | Append-only audit log. Index `(user_id, created_at DESC)`. |
| `user_debts` | `user_id TEXT PK FK→users(id) ON DELETE CASCADE` | `debt_micro` (`CHECK (debt_micro >= 0)`), `last_request_id`, `updated_at` | Positive `debt_micro > 0` blocks new metered calls (`402`) and auto-repays on next credit inflow. |
| `usage_records` | `request_id TEXT PK` | `user_id`, `api_key_id`, `model_id`, `provider_id`, `route_id`, `upstream_model`, `protocol`, `endpoint`, `is_stream`, `input_tokens`, `output_tokens`, `cached_input_tokens`, `cache_write_tokens`, `reasoning_tokens`, `charge_micro`, `ttft_ms`, `duration_ms`, `status_code`, `error_code`, `created_at` | Index `(user_id, created_at DESC)`, `(api_key_id, created_at DESC)`, `(model_id, created_at DESC)`. |

---

## 2. Core Financial, Security & Routing Invariants

### 2.1 Financial & Atomic CAS Ledger (`internal/ledger`)
1. **Zero Overdraft Under Concurrency**: Pre-auth `Hold(ctx, req)` runs in a single DB transaction (`BEGIN IMMEDIATE` on SQLite / row-level lock on PG):
   - First verify `user_debts.debt_micro == 0` (else `402 outstanding_debt`).
   - Execute `UPDATE users SET balance_micro = balance_micro - ?, held_micro = held_micro + ?, version = version + 1 WHERE id = ? AND status = 'active' AND balance_micro >= ?`. If `RowsAffected == 0` → `402 insufficient_balance`.
   - Insert `holds(status='held')` and `ledger_entries(event_type='hold', idempotency_key='hold:'+request_id)`.
2. **Dynamic Pre-Hold Estimator**: Walks request payloads across all 4 protocols (`messages`/`input`/`contents`/`system`/`systemInstruction`/`instructions`/`prompt`/`tools` capped at 200 KB, total walk capped at 2 MB). Estimates input tokens as `ceil(cjk_runes * 1.2 + non_cjk_runes / 3.5) + media_blocks * 1000`, output tokens as `clamp(req_max_tokens, 32, output_buffer)` (default `512`), clamps result to `[max(model.min_hold_micro, global_min_micro), global_max_micro]` (`per_call` holds exact `fixed_micro`).
3. **Exact Settlement & `user_debts` Anti-Overdraft**: `Settle(ctx, requestID, actualMicro)` transitions `holds` with `WHERE request_id = ? AND status = 'held'` (`RowsAffected == 0` → idempotent no-op):
   - Always decrements `users.held_micro -= hold_micro`.
   - If `actual_micro <= hold_micro`: refunds `hold_micro - actual_micro` to `users.balance_micro`.
   - If `actual_micro > hold_micro`: charges `extra = actual_micro - hold_micro` from `users.balance_micro` up to available balance (`deducted = min(balance_micro, extra)`); any unpaid shortfall `owed = extra - deducted` atomically increments `user_debts.debt_micro += owed` and writes `debt_incurred`.
   - Any positive credit inflow (`topup` / `adjust > 0`) atomically repays `min(inflow, debt_micro)` first (`debt_repay`) before crediting `balance_micro`.
4. **Guaranteed Release on Non-Billable Failure**: Upstream rejection before any token/content is delivered calls `Release(ctx, requestID)` (`status: held → released`, full refund).

### 2.2 Security, Access Isolation & Egress (`internal/egress`, `internal/auth`, `internal/ratelimit`)
1. **Keyless Probe Guard (`401`)**: All data-plane endpoints extract virtual key via 4 locations in fixed precedence: `Authorization: Bearer`, `x-api-key`, `x-goog-api-key`, `?key=` (stripped before upstream forwarding & log redaction). Missing, revoked, expired, or unknown key immediately returns `401 invalid_api_key` BEFORE catalog lookup or routing.
2. **Access Intersection & `whitelist_only` Anti-Escalation**:
   - Effective permission = `matchScope(tier.allowed_models, modelID, ignoreBareWildcard) && matchScope(key.allowed_models, modelID, ignoreBareWildcard)`.
   - When `model.access_mode == 'whitelist_only'`, `ignoreBareWildcard = true`: bare `"*"` is **explicitly ignored** on BOTH tier and key policies (exact ID or specific non-`"*"` pattern required). Unauthorized returns `403 model_not_allowed`.
3. **3-Layer Rate Limits**: Skipped cleanly when `user_tier_overrides.bypass_rate_limits == true`. Otherwise acquires in strict rollback-safe order: `user_concurrency` → `key_concurrency` → `user_rpm` (60s sliding window) → `key_rpm` (`429` with `Retry-After`).
4. **Isolated Fail-Closed Egress**:
   - Never reads OS `HTTP_PROXY`/`HTTPS_PROXY` env vars.
   - `socks5://` auto-upgrades to `socks5h://` (remote DNS).
   - `egress_mode == 'proxy_required'` or non-empty `proxy_id`: missing/disabled/unreachable proxy returns `503 egress_proxy_blocked` (**0 bytes direct**).
   - Direct dialer enforces post-DNS `net.Dialer.Control` SSRF check blocking loopback, RFC1918, link-local/metadata (`169.254.0.0/16`), CGNAT, and ULA (configurable CIDR allowlist for tests/private deployments).
   - Cross-origin `30x` redirects blocked; proxy/API credentials scrubbed from all errors and `providers.last_error`.

### 2.3 Model-First Routing & 4-Protocol SSE State Machine (`internal/router`, `internal/protocol`)
1. **Routing Order**: Enabled & protocol-capable routes → margin guard partition (`healthySafe` > `healthyLossy` [if `allow_lossy_failover`] > `cooling`) → `X-RelayMux-Zone` exact-match preference within safety tier → `failover` (`priority ASC`, weighted shuffle inside ties) or `weighted` (weighted shuffle).
2. **Sticky Session Cache Locality**: Session key = `sha256(api_key_id + ":" + hint)` (`session-id`, `x-session-id`, `x-session-affinity`, `x-conversation-id`, `body.prompt_cache_key`, `body.metadata.user_id`). Pins route only while healthy AND (in `failover` mode) at the highest healthy priority tier — never traps traffic on a recovered backup.
3. **Circuit Breaker & Concurrency**: Provider `inFlight >= max_concurrency` skips to next route; `408/429/5xx` trips `30s` cooldown (`429` honors `Retry-After` clamped `[5s, 120s]`); `401/402/403` trips `60s` cooldown and NEVER leaks upstream auth failure to client (returns `503 upstream_unavailable` if all exhausted).
4. **4-Protocol SSE Settlement & Client-Disconnect**:
   - Same-protocol pass-through rewrites `model` outbound and restores canonical `model` inbound; cross-protocol uses Canonical IR (`CanonicalRequest` ↔ `CanonicalEvent` / `CanonicalResponse`).
   - OpenAI-compatible streams auto-inject `stream_options: {"include_usage": true}` when unset.
   - Cache accounting respects protocol semantics: OpenAI `prompt_tokens` **includes** `cached_tokens` (uncached = `prompt - cached`); Anthropic `input_tokens` **excludes** `cache_read_input_tokens` & `cache_creation_input_tokens` (merged from `message_start` + `message_delta`); Gemini bills `thoughtsTokenCount` at output rate.
   - **Client disconnect mid-stream** cancels upstream immediately and settles `Hold` against actual delivered tokens (observed usage frame if received, else deterministic token count of emitted text/reasoning/tool-call bytes + estimated input tokens).

---

## 3. HTTP / JSON Contracts & Error Taxonomy

### Data-Plane Endpoints (Require `sk-rm-...`, Keyless → `401`)
| Method & Path | Protocol / Behavior |
| :--- | :--- |
| `POST /v1/chat/completions` | OpenAI Chat Completions (JSON + SSE, `stream: true/false`) |
| `POST /v1/responses` | OpenAI Responses API (JSON + SSE) |
| `POST /v1/messages` | Anthropic Messages API (`anthropic-version` honored, JSON + SSE) |
| `POST /v1beta/models/{model}:generateContent` | Google Gemini non-streaming (`?key=` or `x-goog-api-key` or `Bearer`) |
| `POST /v1beta/models/{model}:streamGenerateContent` | Google Gemini SSE (`alt=sse`) |
| `GET /v1/models` | Lists enabled models permitted by `tier ∩ key` (zero upstream/cost fields) |
| `GET /v1/usage` | Authenticated key/user balance (`balance_micro`, `held_micro`, `debt_micro`) & recent `usage_records` |

### Minimal Control-Plane CRUD (Session Cookie + CSRF for `/api/v1/admin/*`; Admin Auth Required)
- **Auth**: `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`, `GET /api/v1/auth/me` (bootstrap initial admin via env `RELAYMUX_ADMIN_EMAIL` / `RELAYMUX_ADMIN_PASSWORD` on empty `users` table).
- **Admin CRUD**:
  - `GET/POST /api/v1/admin/proxies`, `PUT/DELETE /api/v1/admin/proxies/{id}`
  - `GET/POST /api/v1/admin/providers`, `PUT/DELETE /api/v1/admin/providers/{id}`, `POST /api/v1/admin/providers/{id}/probe` (zero-cost health probe), `POST /api/v1/admin/providers/{id}/reset-circuit`
  - `GET/POST /api/v1/admin/models`, `PUT/DELETE /api/v1/admin/models/{id}`
  - `GET/POST /api/v1/admin/models/{id}/routes`, `PUT/DELETE /api/v1/admin/routes/{id}`
  - `GET/POST /api/v1/admin/tiers`, `PUT /api/v1/admin/tiers/{id}`
  - `GET/POST /api/v1/admin/users`, `PUT /api/v1/admin/users/{id}/tier`, `POST /api/v1/admin/users/{id}/adjust` (topup/adjust + debt auto-repay)
  - `GET/POST /api/v1/admin/keys`, `DELETE /api/v1/admin/keys/{id}`

### Standardized Error Response Envelope
Protocol-native error wrapper (`{"error": {"type", "code", "message", "request_id"}}`; Anthropic endpoints emit `{"type": "error", "error": {"type", "message"}}`):
- `400` `invalid_request` / `unsupported_protocol`
- `401` `invalid_api_key` (uniform keyless/revoked/expired response)
- `402` `insufficient_balance` / `outstanding_debt`
- `403` `model_not_allowed` / `account_disabled`
- `404` `model_not_found` (only after valid auth)
- `429` `rate_limit_exceeded` / `concurrency_limit_exceeded` (with `Retry-After`)
- `499` `client_aborted` (logged internally on client disconnect)
- `502` `upstream_error` / `503` `no_routes_configured` / `upstream_unavailable` / `egress_proxy_blocked`

---

## 4. Explicit M1 Non-Goals

- **No commercial subscriptions (`subscription_plans` / rolling windows)** — deferred to M2.
- **No `paymux` / payment webhooks / redemption codes / multi-currency bank FX sync / upstream pricing sync** — deferred to M2.
- **No multimodal async jobs, poller, S3/R2 media proxy, Goja plugin VM, or `cmd/adapter-cli`** — deferred to M3.
- **No content guardrails engine** — hook lands M2, engine M3.
- **No full React frontend live-data wiring** (M0 static UI shell & Playwright smoke gates remain green; full wiring lands M2).
- **No TOTP 2FA enrollment UI** (column reserved in `users`; interactive flow lands M2).

---

## 5. Golden Test Suite & Atomic Implementation Tasks

### 5.1 Required Golden & Stress Tests (`tests/golden/` + Package Tests)
1. **SSE Quirk Golden Fixtures (`tests/golden/sse/*.sse`)**:
   - `openai_chat_missing_usage.sse`: stream terminates with `[DONE]` without `usage` frame → fallback token count settles accurately.
   - `openai_chat_tool_calls_interleaved.sse`: multi-tool incremental `arguments` deltas across indices `0, 1` + canonical model-name restoration.
   - `openai_chat_reasoning_and_cache.sse`: `reasoning_content` + `cached_tokens` (no double-charging uncached prompt tokens).
   - `openai_responses_stream.sse`: `response.output_text.delta` + `response.function_call_arguments.delta` + `response.completed` usage.
   - `anthropic_messages_thinking_cache.sse`: `message_start` (input + cache read/write) merged with `message_delta` (output), `thinking_delta` + `signature_delta`, `tool_use` `input_json_delta`.
   - `gemini_stream_thoughts_tools.sse`: `thought: true` parts, `functionCall`, `cachedContentTokenCount`, `thoughtsTokenCount` billed at output rate.
   - `cross_protocol_roundtrip`: Anthropic client → OpenAI upstream & OpenAI Chat client → Anthropic/Gemini upstream streaming parity.
   - `client_disconnect_midstream`: cancel client context after N chunks → upstream canceled, Hold settled for exact delivered tokens (neither 0 nor full hold).
   - `wire_edge_cases.sse`: CRLF line endings, split multi-byte UTF-8 CJK across TCP chunks, `: keep-alive` comments, missing final newline.
2. **Financial & Security Stress Tests**:
   - **CAS Concurrency Race**: 50 goroutines firing concurrent `Hold` against balance for 10 calls (`go test -race`) → exactly 10 succeed, 40 get `402`, final `balance + held == initial`, never negative.
   - **Overdraft & Debt Auto-Repay**: `actual > hold` exceeds remaining balance → `user_debts` records exact micro shortfall → next call gets `402 outstanding_debt` → topup atomically repays debt first.
   - **Access & Probe Isolation**: `whitelist_only` model rejects key `["*"]` and tier `["*"]`; keyless requests to all 4 protocol paths + `/v1/models` return `401`.
   - **Fail-Closed Egress & SSRF**: broken/missing `proxy_required` sends 0 bytes direct; `socks5://` upgrades to `socks5h://`; direct loopback/metadata URL blocked; credentials scrubbed from all errors.
   - **Router Resilience**: `failover` priority recovery drops stale backup sticky lock; `weighted` distribution matches weights; `X-RelayMux-Zone` prefers matching zone; `429 Retry-After` and `401` circuit-break & failover cleanly.

### 5.2 Atomic M1 Implementation Breakdown (5 Tasks)
1. **Task M1-1 · Schema, Domain Money & Isolated Egress (`L0`)**: `0002_m1_core.sql` (SQLite + PG parity), `internal/domain` `MicroCredits` (`int64`) & M1 entities, `internal/store` repositories, `internal/egress` (HTTP/HTTPS/SOCKS5h pool, Fail-Closed, SSRF, credential scrubber) + unit tests.
2. **Task M1-2 · Identity, `access_tiers`, Virtual Keys & Rate Limiter (`L1`)**: `internal/auth` (local login/sessions/CSRF, `sk-rm-*` 4 extractors, `access_tiers ∩ key_scope` with `whitelist_only` anti-wildcard, keyless `401` guard) + `internal/ratelimit` (3-layer limiter + `bypass_rate_limits`) + unit tests.
3. **Task M1-3 · Unified Catalog & Model-First Router (`L2`)**: `internal/catalog` (`providers`/`models`/`model_routes` CRUD & zero-cost probe) + `internal/router` (`failover`/`weighted`/`X-RelayMux-Zone`/sticky/circuit-breaker/`Retry-After`/provider concurrency) + unit tests.
4. **Task M1-4 · `int64` CAS Ledger, Dynamic Pre-Hold & `user_debts` (`L3`)**: `internal/ledger` (`Hold`/`Settle`/`Release`, CJK/media pre-hold estimator, `user_debts` + auto-repay) + 50-goroutine `-race` stress tests.
5. **Task M1-5 · 4-Protocol LLM Core, Golden SSE Suite & Data/Admin API Wiring (`L4` + `L5`)**: `internal/protocol` (Canonical IR + 4 codecs + deterministic SSE state machine + disconnect settlement), `tests/golden/sse/*`, wire `/v1/*`, `/v1beta/*`, and minimal `/api/v1/admin/*` CRUD in `internal/api` + full end-to-end integration tests.
