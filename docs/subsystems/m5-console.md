# M5 Hard Specification · Commercial Console UX, Full-Lifecycle Admin Ops & Self-Service Portal

**Status:** Completed on `work/m5-console` (`163edd3`) — awaiting human merge sign-off to `main`. | **Prerequisite:** M4 (`a0a55fd` / `99ea531`).
**Target Modules:** `Mod 0` (`store`, `migrations`), `Mod 1` (`auth`, `ratelimit`, `egress`), `Mod 7` (`api`, `web/src/apps/{docs,portal,admin}`, `web/src/components/{ui,shell}`, `web/src/i18n`).  
**Clean-Room Note:** Informed by functional IA comparison across live commercial gateways (`ai.cangyuansuanli.cn`), New API, and Sub2API; 100% original Go/React/TypeScript implementation preserving RelayMux's Model-First model, physical 3-surface split, and white-label firewall.

---

## 1. Principal Architecture Review Findings (Pre-M5 Audit)

1. **6 Confirmed Data-Overwrite / Reset Bugs (Fix First in M5-1)**:
   - (1) `ProvidersView.tsx` omits `extra_headers` on edit → `store.UpdateProvider` (`internal/store/catalog.go:101`) writes `marshalStringMap(nil)` = `{}` over stored provider headers.
   - (2) `SettingsBrandView.tsx` saves partial `guardrails` (`{mode, failure_policy}`) → `handleCommerceSettings` (`internal/api/admin_commerce.go:179`) re-saves the guardrails block with empty `external_*` / `exempt_*`, wiping external moderation config owned by `GuardrailsOpsView.tsx`.
   - (3) `TiersKeysPanel.tsx` omits `is_default` / `sort_order` and never exposes `max_async_tasks` on tier update, hardcodes `max_async_tasks: 5` on every save, and its user-tier assignment form omits `rpm_limit_override` / `max_concurrency_override` / `max_async_tasks_override` even though `PUT /api/v1/admin/users/{id}/tier` accepts all three; `internal/store/auth.go:171,243` overwrite omitted fields.
   - (4) `GuardrailsOpsView.tsx:163-183` + `internal/api/admin_commerce.go:105-140` + `internal/store/m3_settings.go:67-78` hardcode `prefix` / `force_path_style` and omit `signed_url_ttl_sec` / `retention_days` / `max_stage_bytes` / `schedule_hours`, resetting S3 parameters and zeroing `schedule_hours` on every save.
   - (5) `PlansUsersView.tsx:121-130` omits `sort_order` when editing a subscription plan, resetting it to `0`.
   - (6) `ModelFormPanel.tsx:43-61` omits `min_hold_micro` / `sort_order` and overwrites `retail_spec_json: "{}"` when switching billing modes.
2. **Existing Backend Capabilities Unwired in UI**: `PUT /api/v1/portal/keys/{id}` exists (portal keys UI only creates/revokes); `PUT /api/v1/admin/guardrails/rules/{id}` exists (UI only create/delete); `GET /health` is unused (`AppShell` footer hardcodes "System Operational"); `POST /mcp` is missing from Docs discovery; `catalog.ProbeResult` (`ok`, `status_code`, `latency_ms`, `error`) is discarded by `ProvidersView`; `public/models` `retail_spec_json` is ignored and `normalizeModality` in `docs/catalog.ts` misclassifies `embedding` as LLM; Portal Usage ignores `ttft_ms`, `duration_ms`, `cached_input_tokens`, `error_code`, `protocol`, `created_at`; redeem expiry (`code_expires_at`) and S3 `signed_url_ttl_sec`/`retention_days`/`max_stage_bytes`/`schedule_hours` fields are unexposed; Margin Analytics (`admin_analytics.go`) returns PAYG-vs-subscription and metered-vs-monthly splits that the UI never renders.
3. **Frontend Shell & LOC Headroom Gaps**: `App.tsx` performs prefix-only surface routing (`resolveSurface`) with in-memory section state, so no sub-route is bookmarkable; the `Cmd+K` affordance in `AppShell` is a non-interactive `<div>`; `web/src/components/shell/app-shell.tsx:82` uses `sidebarFooter ?? (...)` and therefore replaces the live `/health` status indicator whenever a surface passes a footer; `DataTable` has no pagination, sorting, or filtering; shared `Modal`/`Drawer`/`Toast`/`Pagination` primitives are missing from `components/ui`; Portal and Admin copy is largely hardcoded English; `PortalApp.tsx` (`540/600 LOC`) and `DocsApp.tsx` (`503/600 LOC`) must be decomposed before adding features.
4. **White-Label Firewall Constraints**: Every `/api/v1/public/*` and `/api/v1/portal/*` JSON key is checked against `/(?i)(provider|upstream|cost|route|proxy|margin)/` in `internal/api/whitelabel_firewall_test.go`, and `web/scripts/check-whitelabel-leaks.mjs` scans non-admin chunks for forbidden internal terms. Portal tasks/usage/models MUST use sanitized white-label DTOs (e.g. boolean `available`, never `route_count`; reuse `multimodal.SanitizeTask`; never serialize raw `domain.AsyncTask`). The M5 firewall test must also forbid `storage_key|webhook_url|webhook_secret` and walk `POST /api/v1/portal/keys` plus every new `/api/v1/public/*` and `/api/v1/portal/*` endpoint.
5. **Financial, Security & Auth Invariants**:
   - Subscription `reset-quota` MUST reset `subscription_window_usage.used_micro = 0` ONLY on the subscription's active anchored 5h/7d windows (`domain.AnchorWindow(sub.StartsAt, now, ...)`; 0 rows affected is an idempotent success), **never touch `held_micro`** so in-flight CAS holds settle/release accurately, and write `admin_audit_logs` in the same transaction.
   - `POST /api/v1/admin/proxies/{id}/test` MUST reject/disallow arbitrary user-supplied probe URLs; it executes a server-controlled `HEAD` probe against the fixed safe endpoint `https://www.gstatic.com/generate_204` (test-injectable only) via `internal/egress.Pool.Do` (`EgressProxyRequired` + SSRF post-DNS `DialControl` + `5s` timeout) with full `egress.ScrubCredentials` redaction.
   - Self-registration MUST default to **disabled** (`registration_enabled: false`, `403 registration_disabled`), always mint `RoleUser` + `0` balance, and registration and password change both enforce password length `>= 8` without breaking existing `HashPassword` unit tests. Registration/password/disable flows use a dedicated per-IP limiter (`internal/ratelimit/ip_limiter.go`) keyed strictly on `RemoteAddr` (never blindly trusting `X-Forwarded-For`).
   - Disabling a user (`users.status = 'disabled'`) MUST reject self-disable for the current admin and atomically purge sessions via `DeleteUserSessions` in `internal/store/m5_auth.go` (blocking both sessions and API keys immediately; `LoginWithTOTP`, `AuthenticateSession`, and `AuthenticateAPIKey` already reject non-active users); password change uses `DeleteUserSessionsExcept` in the same file.
   - Playground MUST run against the real `/v1/*` data plane using a user-supplied virtual API key kept in React memory only (never stored in `localStorage`/`sessionStorage`, never bypassed via session cookie).
6. **Minimal Schema Impact**: Existing tables (`users`, `usage_records`, `supplier_attempts`, `user_subscriptions`, `subscription_window_usage`, `payment_orders`, `async_tasks`, `media_assets`, `settings`, `admin_audit_logs`) already cover ~90% of M5. Only one minimal dual-engine migration `0006_m5_console.sql` (`announcements` table + 4 read indexes) is needed; zero new top-level `internal/*` packages.
7. **Fact Alignment, File-Splitting & LOC/i18n Ratchets**:
   - Canonical names everywhere: `admin_audit_logs` (not `audit_logs`), `GET /api/v1/auth/session` for the frontend session probe, and `GET /api/v1/admin/users/{id}` explicitly returns nullable `explicit_override` alongside `effective_tier` and `effective_limits` (`users` has no `tier_id` column).
   - Zero new top-level `internal/*` packages. Backend additions go into dedicated `m5_*` files (e.g. `internal/store/m5_auth.go`, `internal/store/m5_settings.go`, `internal/api/m5_*.go`), never piling onto `internal/store/auth.go`, `internal/store/m3_tasks.go`, or `internal/multimodal/service.go`.
   - Frontend splits `web/src/apps/admin/i18n.ts` into `web/src/apps/admin/i18n/{en,zh-CN,index}.ts` and updates `web/scripts/check-i18n.mjs`; Admin keys are strictly excluded from shared `web/src/i18n/`. `PortalApp.tsx` and `DocsApp.tsx` are decomposed to `<= 300 LOC` each; every production file stays `<= 600 LOC` (target `<= 450 LOC`).

---

## 2. Locked Product & Architecture Decisions (D1–D6)

| Decision | Locked M5 Behavior |
| :--- | :--- |
| **D1 · Three-Surface Physical Isolation + Seamless Admin Navigation** | Keep `chunk-docs` / `chunk-portal` / `chunk-admin` physically split and white-label isolated; add lightweight History-API sub-routing (`web/src/lib/router.ts`) with bookmarkable URLs and back/forward support; render a zero-coupling `/admin` route shortcut in Portal for `role === "admin"` without importing `@/apps/admin/*`, and `/portal` & `/docs` shortcuts in Admin; fix `app-shell.tsx:82` so the live `/health` indicator renders alongside `sidebarFooter` (not replaced by `??`); make `Cmd+K` a real scoped command palette per surface. |
| **D2 · Single-Owner Settings, Atomic Save & Bug Elimination** | Remove duplicate guardrails controls from Settings; `Guardrails` is the sole owner of guardrails settings, `Ops & Audit` owns `media_s3`/`backup_s3`, and `Settings` becomes a 4-tab view (`Brand`, `Announcements & Modules`, `Commerce & Paymux`, `Auth & Security`). Fix all 6 confirmed overwrite/reset bugs (Section 1.1) in both frontend payloads and backend handlers/store with regression tests. Replace multi-step settings writes with atomic `PUT /api/v1/admin/settings`: backward-compatible with flat legacy top-level commerce fields OR optional blocks `{commerce?, guardrails?, paymux?, media_s3?, backup_s3?, console_config?}`; all sub-fields inside submitted blocks use pointer semantics (omitted block or `nil` sub-field preserves stored DB value; secret `*string == nil` preserves stored ciphertext and frontend never echoes masked placeholders); single-transaction `SaveSettingsAtomic` reads existing rows, merges patches, validates ALL blocks (including commerce `revision` CAS and currency-change lock) BEFORE writing, then atomically upserts modified keys + writes `admin_audit_logs` in 1 transaction (zero partial writes, zero premature `revision++`); returns unified snapshot including `console_config`. |
| **D3 · Admin 5-Group Operations Cockpit** | Reorganize Admin navigation into 5 operational groups with a new default landing **Dashboard** (`/admin/dashboard`): (1) Observe & Revenue (`Dashboard`, `Margin Analytics`, `Request Logs`), (2) Model-First Core (`Models & Routes`, `Providers & Egress`), (3) Commerce & Customers (`Users & Tiers`, `Billing Ops` [Plans, Subscriptions, Orders, Redeem]), (4) Runtime & Ops (`Plugins & Tasks`, `Guardrails`, `Ops & Audit`), (5) System (`Settings`). All audit viewers read `admin_audit_logs`. |
| **D4 · Customer Portal White-Label Workspace + Module Visibility** | Organize Portal into `Workspace` (`Overview`, `Models & Pricing`, `API Keys`, `Usage Logs`, `Async Tasks & Media`, optional `Playground`) and `Billing & Account` (`Billing & Subscriptions`, `Account & Security`), governed by admin-configured `console_config.portal_modules` flags (admin veto authority; disabled module returns `403 module_disabled` and is hidden from nav) while strictly preserving zero supplier/cost/route leakage. Tasks & Media returns strict white-label DTOs (`PortalMediaItem`) with freshly minted signed URLs. |
| **D5 · Full Account Self-Service (Safe by Default)** | Add optional self-registration (`POST /api/v1/auth/register`, off by default → `403 registration_disabled`, per-IP limiter keyed strictly on `RemoteAddr`), self-service password change (`PUT /api/v1/portal/auth/password`, verifying current password and revoking sibling sessions via `DeleteUserSessionsExcept`), and user self-service RFC 6238 TOTP 2FA (`POST /api/v1/portal/auth/totp/{setup,enable,disable}`), reusing `internal/auth` TOTP/credential primitives (no parallel crypto). Password creation/change requires length `>= 8` without breaking existing `HashPassword` unit tests. |
| **D6 · Design System, Full EN/ZH i18n & LOC Discipline** | Strictly obey `docs/DESIGN.md` (3-layer tokens, `Geist` + `JetBrains Mono` with `tabular-nums`, flat `1px` hairlines, zero raw colors/gradients/emoji/third-party primitives in `apps/**`); add wrapped `Modal`, `Drawer`, `Toast`, `Pagination`, `CommandPalette` under `web/src/components/ui/`; split Admin dictionary into `web/src/apps/admin/i18n/{en,zh-CN,index}.ts` (Admin keys strictly excluded from shared `web/src/i18n/`) and update `web/scripts/check-i18n.mjs`; achieve 100% EN/ZH key parity across all 3 surfaces; decompose `PortalApp.tsx` and `DocsApp.tsx` to `<= 300 LOC` each; keep every production file `<= 600 LOC` (target `<= 450 LOC`); each phase `M5-1`→`M5-4` keeps `web/e2e/smoke.spec.ts` updated and 100% green in the same commit. |

---

## 3. Three-Surface Module & Route Matrix

### Docs (`/docs/*`, public, `chunk-docs`)

| Route | Module | Key Capabilities | Backend APIs |
| :--- | :--- | :--- | :--- |
| `/docs` | Model Catalog & Pricing | Unified catalog with modality filters (`LLM`/`Image`/`Video`/`Audio`/`Embedding`), `retail_spec_json` tiered pricing rendering, `whitelist_only` visibility notes, plan cards. | `GET /api/v1/public/models`, `GET /api/v1/public/plans` |
| `/docs/quickstart` | Multi-Protocol Quickstart & Inspector | Per-model request inspector for Chat/Responses/Messages/Gemini/Image/Video/Audio with language tabs, parameter reference, 6-state async lifecycle. | `GET /api/v1/public/models` |
| `/docs/plans` | Subscription Plans & Public Status | Plan comparison (5h/7d windows, duration), live sanitized status strip, active announcements. | `GET /api/v1/public/plans`, `GET /api/v1/public/status`, `GET /api/v1/public/announcements` |
| `/llms.txt`, `/openapi.json`, `/mcp` | AI Discovery | Live catalog-derived Markdown/OpenAPI 3.1/read-only MCP JSON-RPC 2.0; surfaced in Docs discovery panel including `POST /mcp`. | `GET /llms.txt`, `GET /openapi.json`, `POST /mcp` |

### Portal (`/portal/*`, `requirePortal`, `chunk-portal`)

| Route | Module | Key Capabilities | Backend APIs |
| :--- | :--- | :--- | :--- |
| `/portal/overview` | Workspace Overview | Active plan + wallet/held/debt, 7d spend, interactive daily trend chart, announcements, quick-connect snippets, active keys preview, `/admin` route shortcut for admins (no `@/apps/admin/*` import). | `GET /api/v1/auth/session`, `GET /api/v1/portal/overview`, `GET /api/v1/public/announcements`, `GET /api/v1/public/console-config` |
| `/portal/models` | Models & Pricing | Storefront catalog annotated with per-user tier eligibility (`available: bool`) and itemized pricing. | `GET /api/v1/portal/models` |
| `/portal/keys` | API Keys | Create, edit (`PUT`), view budget/limits/expiry, revoke; one-time secret reveal; never leaks internal fields. | `GET|POST|PUT|DELETE /api/v1/portal/keys[/{id}]` |
| `/portal/usage` | Usage Logs | Filters (`days`, `model`, `api_key_id`, `status`), pagination, summary totals, latency/TTFT/cache/error/protocol columns, detail drawer, CSV export. | `GET /api/v1/portal/usage` |
| `/portal/tasks` | Async Tasks & Media Gallery | Sanitized task list/detail/cancel, status badges, owner-scoped `PortalMediaItem` DTO with fresh signed white-label `/v1/media/{id}?exp=&sig=` URLs/previews. | `GET /api/v1/portal/tasks`, `GET /api/v1/portal/tasks/{id}`, `POST /api/v1/portal/tasks/{id}/cancel` |
| `/portal/playground` | Playground (optional) | Real `/v1/chat/completions` SSE chat + `/v1/images/generations` test using user-supplied `sk-rm-*` key held in React memory only. | Browser → `/v1/*` directly |
| `/portal/billing` | Billing & Subscriptions | Subscription history, preset top-up + paymux checkout link, redeem voucher, orders list, wallet opt-in toggle. | `GET /api/v1/portal/subscriptions`, `POST /api/v1/portal/orders`, `GET /api/v1/portal/orders`, `POST /api/v1/portal/redeem`, `PUT /api/v1/portal/subscription/wallet-opt-in` |
| `/portal/account` (+ `/portal/register`) | Account & Security | Profile/session info, password change (revokes sibling sessions), TOTP setup/enable/disable; `/portal/register` shown only when `registration_enabled`. | `GET /api/v1/auth/session`, `PUT /api/v1/portal/auth/password`, `POST /api/v1/portal/auth/totp/{setup,enable,disable}`, `POST /api/v1/auth/register`, `GET /api/v1/public/console-config` |

### Admin (`/admin/*`, `requireAdmin`, `chunk-admin`)

| Route | Module | Key Capabilities | Backend APIs |
| :--- | :--- | :--- | :--- |
| `/admin/dashboard` | Dashboard (default landing) | Health, 24h/7d revenue/cost/margin/requests/errors, open circuits, margin-guard blocks, active async tasks, live alerts. | `GET /api/v1/admin/dashboard` |
| `/admin/analytics` | Margin Analytics | PAYG vs subscription revenue, metered vs monthly contract cost splits, trend chart tooltips, provider settlement, alerts, full CSV export. | `GET /api/v1/admin/analytics/margin` |
| `/admin/logs` | Request Logs | Filterable/paginated usage table (`days`/`user_id`/`model_id`/`provider_id`/`status`/`error_code`) with summary, retry-chain + computed profit/margin detail drawer. | `GET /api/v1/admin/usage`, `GET /api/v1/admin/usage/{request_id}` |
| `/admin/models` | Models & Routes | Unified catalog CRUD, structured cost-spec editor, route policy/plugin binding, price simulator, Margin Guard preview. | `/api/v1/admin/models*`, `/api/v1/admin/routes*` |
| `/admin/providers` | Providers & Egress | Provider CRUD with complete `extra_headers` round-trip, probe result display, circuit reset, pricing sync preview/apply, proxy pool CRUD + server-controlled connectivity test (fixed probe endpoint, no user URL). | `/api/v1/admin/providers*`, `/api/v1/admin/proxies*`, `POST /api/v1/admin/proxies/{id}/test` |
| `/admin/users` | Users & Tiers | User list + detail drawer (tier override, keys, subscriptions, ledger adjustments, recent usage), enable/disable (no self-disable, atomic session purge), tier CRUD with full fields, admin key issuance/revoke. | `/api/v1/admin/users*`, `GET /api/v1/admin/users/{id}`, `PUT /api/v1/admin/users/{id}/status`, `/api/v1/admin/tiers*`, `/api/v1/admin/keys*` |
| `/admin/billing` | Billing Ops | Tabs for Plans, Subscriptions (extend/revoke/reset-quota), Orders (filter/paginate), Redeem batches (expiry + revoke). | `/api/v1/admin/plans*`, `/api/v1/admin/subscriptions*`, `/api/v1/admin/orders`, `/api/v1/admin/redeem-batches*` |
| `/admin/plugins` | Plugins & Tasks | Goja plugin bundles CRUD/test report, async task list/detail/cancel drawer. | `/api/v1/admin/plugins*`, `/api/v1/admin/tasks*` |
| `/admin/guardrails` | Guardrails | RE2 rules CRUD (create/edit/toggle/delete), external moderation engine config, tier/model exemptions — sole owner of guardrails settings. | `/api/v1/admin/guardrails/rules*`, `PUT /api/v1/admin/settings` |
| `/admin/ops` | Ops & Audit | S3/R2 media & backup config (TTL/retention/max-stage/schedule), manual backup runs, audit log viewer (`admin_audit_logs`) with action/actor filters. | `GET|PUT /api/v1/admin/settings`, `/api/v1/admin/ops/backups*`, `GET /api/v1/admin/audit-logs` |
| `/admin/settings/{brand,announcements,commerce,security}` | Settings (4 tabs) | `Brand` (multi-host editor + live preview), `Announcements & Modules` (CRUD + portal module toggles + registration toggle), `Commerce & Paymux`, `Auth & Security` (admin TOTP, admin password change). | `/api/v1/admin/brands*`, `/api/v1/admin/announcements*`, `PUT /api/v1/admin/settings`, `/api/v1/admin/auth/totp*` |

---

## 4. Dual-Engine Migration (`0006_m5_console.sql`) & New/Extended HTTP Contracts

### Migration `0006_m5_console.sql` (mirrored `migrations/sqlite/` & `migrations/postgres/`)

- **`announcements` table**: `id`, `title`, `body`, `level CHECK('info'|'warning'|'critical')`, `pinned`, `enabled`, `starts_at`, `ends_at`, `created_by`, `created_at`, `updated_at`. SQLite uses `INTEGER CHECK (x IN (0,1))` booleans; PostgreSQL uses `BOOLEAN` + `TIMESTAMPTZ`, matching prior migrations.
- **4 read indexes**:
  - `idx_usage_created_model` on `usage_records(created_at DESC, model_id)`
  - `idx_usage_provider_created` on `usage_records(provider_id, created_at DESC)`
  - `idx_orders_status_created` on `payment_orders(status, created_at DESC)`
  - `idx_subs_status_expires` on `user_subscriptions(status, expires_at DESC)`
- **`settings` KV key `'console_config'`** (no schema change, stored via existing settings JSON pattern):
  `{"registration_enabled": false, "portal_modules": {"overview": true, "models": true, "keys": true, "usage": true, "tasks": true, "billing": true, "playground": true}}`.

### HTTP Contracts

**Public (`whiteLabelStrict`):**
- `GET /api/v1/public/console-config` — returns `registration_enabled`, `portal_modules`.
- `GET /api/v1/public/announcements` — active enabled announcements within `starts_at`/`ends_at` window, pinned first.
- `GET /api/v1/public/status` — sanitized health (`status`, `version`) + anonymized model availability (`id`, `available: bool`, `modality`) — zero supplier/route keys.

**Auth:**
- `GET /api/v1/auth/session` — canonical frontend session probe (current user/role, CSRF context; no secret leakage).
- `POST /api/v1/auth/register` — gated by `registration_enabled` (`403 registration_disabled` when off); dedicated per-IP limiter (`internal/ratelimit/ip_limiter.go`) keyed strictly on `RemoteAddr` (never blindly trusting `X-Forwarded-For`); validates email + password length `>= 8` (without breaking existing `HashPassword` unit tests); always creates `RoleUser` with `0` balance and returns session + CSRF; never accepts `role`/`balance_micro`.

**Portal (`requirePortal`, white-label firewall enforced):**
- `GET /api/v1/portal/models` — storefront catalog annotated with user tier eligibility `available: bool` (firewall-clean; no route/provider keys).
- `GET /api/v1/portal/usage` — extended with `days`, `model`, `api_key_id`, `status`, `limit`, `offset` + `summary` totals (`requests`, `input_tokens`, `output_tokens`, `charge_micro`, `errors`) + `total` count.
- `GET /api/v1/portal/tasks`, `GET /api/v1/portal/tasks/{id}`, `POST /api/v1/portal/tasks/{id}/cancel` — sanitized white-label DTO + fresh signed `/v1/media/{id}?exp=&sig=` URLs; owner-scoped. Owner-scoped `ListMediaAssetsByTask` (ready & non-expired) returns strict white-label DTO `PortalMediaItem{id, content_type, size_bytes, url, expires_at}` with freshly minted URLs (never returning expired `result_json` URLs or raw `domain.MediaAsset` / `storage_key`).
- `GET /api/v1/portal/subscriptions` — active + historical user subscriptions with plan snapshot.
- `PUT /api/v1/portal/auth/password` — current password + new password (`>= 8`); atomically revokes all sibling sessions via `DeleteUserSessionsExcept` in `internal/store/m5_auth.go`.
- `POST /api/v1/portal/auth/totp/{setup,enable,disable}` — reuses `internal/auth` TOTP methods for the session user.

**Admin (`requireAdmin` + CSRF on mutations):**
- `GET /api/v1/admin/dashboard` — health, 24h/7d revenue/cost/margin/requests/errors, open circuits, margin guard blocks, active async tasks.
- `GET /api/v1/admin/usage` — filterable by `days`/`user_id`/`model_id`/`provider_id`/`status`/`error_code` + pagination + summary; `GET /api/v1/admin/usage/{request_id}` — full usage record + ordered `supplier_attempts` retry chain + computed profit/margin.
- `GET /api/v1/admin/users/{id}` — detail: user + nullable `explicit_override` alongside `effective_tier` and `effective_limits` (`users` has no `tier_id` column) + keys + subscriptions + recent ledger adjustments + recent usage; `PUT /api/v1/admin/users/{id}/status` (`active|disabled`, atomic session purge via `DeleteUserSessions` in `internal/store/m5_auth.go`, rejects self-disable).
- `GET /api/v1/admin/subscriptions` — filterable by `user_id`/`status`/`plan_id`; `POST /api/v1/admin/subscriptions/{id}/{extend,revoke,reset-quota}` — atomic audited tx; `reset-quota` resets ONLY `used_micro = 0` on the subscription's active anchored 5h/7d windows (`domain.AnchorWindow(sub.StartsAt, now, ...)`; 0 rows affected = idempotent success), NEVER modifies `held_micro`, and writes `admin_audit_logs` in the same tx.
- `GET /api/v1/admin/orders` — filterable by `user_id`/`status`/`kind` + pagination.
- `POST /api/v1/admin/proxies/{id}/test` — rejects/disallows arbitrary user-supplied URLs; executes a server-controlled `HEAD` probe against the fixed safe probe endpoint `https://www.gstatic.com/generate_204` (test-injectable only) via `internal/egress.Pool.Do` (`EgressProxyRequired` + SSRF post-DNS `DialControl` + `5s` timeout) with full `egress.ScrubCredentials` redaction.
- `GET|POST|PUT|DELETE /api/v1/admin/announcements[/{id}]`.
- `PUT /api/v1/admin/settings` — backward-compatible with flat legacy top-level commerce fields OR optional blocks `{commerce?, guardrails?, paymux?, media_s3?, backup_s3?, console_config?}`; all sub-fields inside submitted blocks use pointer semantics (omitted block or `nil` sub-field preserves stored DB value; secret `*string == nil` preserves stored ciphertext and frontend never echoes masked placeholders). Single-transaction `SaveSettingsAtomic` reads existing rows, merges patches, validates ALL blocks (including commerce `revision` CAS and currency-change lock) BEFORE writing, then atomically upserts modified keys + writes `admin_audit_logs` in 1 transaction (zero partial writes, zero premature `revision++`); returns unified snapshot including `console_config`. `GET /api/v1/admin/settings` returns the same unified snapshot including `console_config`.
- `GET /api/v1/admin/audit-logs` — reads `admin_audit_logs`; extended with `action`/`actor`/`limit`/`offset` filters + pagination.

---

## 5. Explicit M5 Non-Goals

- **No affiliate / referral / rebate commission system** (deferred to a future milestone).
- **No third-party OAuth / Passkey / WebAuthn / SMTP email verification flows** — keep local email+password + RFC 6238 TOTP clean in M5.
- **No Sub2API OAuth account pools or channel-first user groups** (permanent Non-Goal).
- **No bundled payment processor SDKs** — `paymux` remains strictly external and untouched.
- **No server-side session-proxied Playground inference** — Playground uses the user's virtual `sk-rm-*` key directly against `/v1/*`.
- **No heavy frontend chart/UI-kit libraries** that violate `docs/DESIGN.md` or bloat bundles — use lightweight token-styled SVG charts and wrapped Radix primitives.

---

## 6. Phased Execution Plan (`M5-0` → `M5-4`) & Objective Pass Gates

All work lands on branch `work/m5-console`; no unattended merge to `main` without human sign-off. Every phase `M5-1` through `M5-4` keeps `web/e2e/smoke.spec.ts` updated and 100% green in the same commit.

**M5 Commit Ledger:** `c2ac743` (M5-0 spec & roadmap alignment) → `4874264` (M5-1 atomic settings, 6 overwrite fixes, shared UI, sub-routing) → `eed705c` (M5-2 migration `0006`, 5-group Admin cockpit) → `d74a529` (M5-3 self-service Portal, IP limiter, signed media DTO, multi-protocol Docs) → `163edd3` (M5-4 white-label firewall, store hardening, full E2E closure).

### M5-0 · Branch Cut, Spec Approval & Roadmap Alignment (Completed on `work/m5-console`)
- Branch cut from `99ea531`; spec approved with Phase 0 revisions; M5 row/station contract added to `docs/ROADMAP.md` and `docs/subsystems/README.md`.
- **Gate:** Docs-only diff; roadmap/subsystem index references resolve.

### M5-1 · Critical Bug Fixes, Atomic Settings, Shared UI Foundation & Sub-Routing
- Fix ALL 6 data-overwrite/reset bugs in both frontend payloads and backend (dedicated `m5_*` files, never piling onto `store/auth.go`/`store/m3_tasks.go`/`multimodal/service.go`): `ProvidersView` `extra_headers`, `SettingsBrandView` vs `GuardrailsOpsView` + `media_s3` S3 fields, `TiersKeysPanel` tier/override fields, `PlansUsersView` plan `sort_order`, `ModelFormPanel` `min_hold_micro`/`sort_order`/`retail_spec_json`; implement atomic `SaveSettingsAtomic` (`PUT /api/v1/admin/settings` contract in Section 4) + regression tests.
- Add `web/src/lib/router.ts`; wrapped `Modal`, `Drawer`, `Toast`, `Pagination`, interactive `CommandPalette` (`Cmd+K`); fix `app-shell.tsx:82` so live `/health` status renders alongside `sidebarFooter`; Portal `/admin` route shortcut for `role === "admin"` without importing `@/apps/admin/*`; Admin ⇄ Portal surface switcher.
- Decompose `PortalApp.tsx` and `DocsApp.tsx` to `<= 300 LOC` each; split Admin i18n into `web/src/apps/admin/i18n/{en,zh-CN,index}.ts` and update `web/scripts/check-i18n.mjs` (Admin keys strictly excluded from shared `web/src/i18n/`); wire unused existing endpoints (`PUT /portal/keys/{id}`, `PUT /admin/guardrails/rules/{id}`, `ProbeResult` display, `/mcp` in Docs, `embedding` & `retail_spec_json` rendering, `GET /api/v1/auth/session`); establish full EN/ZH i18n keys for all 3 surfaces; update `web/e2e/smoke.spec.ts`.
- **Gate:** Regression tests prove all 6 fixes survive partial updates (provider `extra_headers`, guardrails `external_*`/`exempt_*`, S3 `prefix`/`force_path_style`/`signed_url_ttl_sec`/`retention_days`/`max_stage_bytes`/`schedule_hours`, tier `max_async_tasks`/`is_default`/`sort_order` + user overrides, plan `sort_order`, model `min_hold_micro`/`sort_order`/`retail_spec_json`); atomic settings test proves validation failure (incl. revision CAS) leaves zero writes and no `revision++`; `check:loc`, `check:i18n`, `check:whitelabel`, `smoke.spec.ts` green.

### M5-2 · Migration `0006` + Admin Operations & Revenue Closure
- Dual-engine `0006_m5_console.sql` (`announcements` + 4 read indexes) with SQLite + PostgreSQL migration parity tests.
- Backend + Admin UI: `Dashboard` landing view, `Request Logs` with retry-chain & margin drawer, enhanced `Margin Analytics` (full breakdown + tooltips + full CSV), `Users & Tiers` detail drawer (`explicit_override`, `effective_tier`, `effective_limits`) & enable/disable, `Billing Ops` (`Subscriptions` extend/revoke/reset-quota + `Orders` + `Redeem` expiry), `Providers` server-controlled proxy test & `Models` structured cost editor, `Plugins/Tasks` & `Ops/Audit` (`admin_audit_logs`) detail drawers, and 4-tab `Settings` (`Brand` preview, `Announcements & Module Visibility`, `Commerce & Paymux`, `Auth & Security`).
- **Gate:** `reset-quota` resets only `used_micro = 0` on active anchored windows, leaves `held_micro` intact under concurrent-hold tests, treats 0 rows as idempotent success, and audits in the same tx; self-disable rejected; `DeleteUserSessions` purges sessions in the same tx; proxy test rejects user URLs and uses fixed safe `HEAD` endpoint via egress with redaction; all admin endpoints covered by Go handler tests; `smoke.spec.ts` green.

### M5-3 · Customer Self-Service Portal & Enhanced Public Docs
- Backend + Portal UI: optional self-registration (`POST /api/v1/auth/register`, disabled by default, `RemoteAddr`-only IP limiter, `RoleUser` + `0` balance, password `>= 8`), self-service password change (`DeleteUserSessionsExcept`, password `>= 8`) & user TOTP 2FA (`Account & Security`), `Overview` announcements + interactive trend chart, `Models & Pricing` with tier eligibility, upgraded `Usage Logs` (filter/pagination/summary/detail drawer/CSV), `Async Tasks & White-Label Media Gallery` (`/portal/tasks*`, owner-scoped `ListMediaAssetsByTask` → `PortalMediaItem` with fresh signed URLs), `Billing` subscription history & preset top-up UX, optional `Playground` (key-in-memory SSE Chat + Image test), and upgraded `Docs` multi-protocol Quickstart (Chat/Responses/Messages/Gemini/Multimodal).
- **Gate:** Registration off by default (`403 registration_disabled`); registration mints `RoleUser` + `0` balance and enforces password `>= 8`; password change revokes sibling sessions; user TOTP enable/disable round-trip works; portal module flags enforced server-side; portal media never exposes expired `result_json` URLs or raw `domain.MediaAsset`/`storage_key`; `smoke.spec.ts` green.

### M5-4 · Security Hardening, White-Label & Full Verification Closure
- Expand `whitelabel_firewall_test.go` to forbid `storage_key|webhook_url|webhook_secret` in addition to existing keys and cover `POST /api/v1/portal/keys` plus EVERY new `/api/v1/public/*` and `/api/v1/portal/*` endpoint (key regex + seeded supplier/upstream/ref value leak checks).
- Expand `web/e2e/smoke.spec.ts` (Desktop Light/Dark `1440x900` + Mobile `390x844`) covering new sub-routes, `Cmd+K`, live `/health` indicator alongside `sidebarFooter`, Admin Dashboard/Logs/Billing/Announcements, Portal Keys edit/Usage/Tasks/Account, and zero horizontal overflow.
- Full green pass across `gofmt -l .`, `GOOS=linux`/`GOOS=windows` `go vet`, `go test -count=1 ./...` (+ PostgreSQL parity), `pnpm run typecheck`, `lint`, `test:eslint-rules`, `check:loc` (all files `<= 600 LOC`), `build`, `check:whitelabel`, `check:i18n`, `test:e2e`, and close `docs/ROADMAP.md` & `docs/subsystems/README.md`.
- **Gate:** All Section 7 checklist items pass with zero skipped tests.

---

## 7. Acceptance Checklist (Pass/Fail Gates)

- **Bug / Regression Gates**:
  - [x] Editing a provider without touching headers preserves stored `extra_headers` (Go store test + UI payload test).
  - [x] Saving Settings (`Brand`, `Commerce`, `Announcements`) preserves `guardrails.external_*` / `exempt_*`, `media_s3`, `backup_s3`, `paymux`, and `console_config` blocks; saving Guardrails preserves `media_s3`/`backup_s3` including `prefix`, `force_path_style`, `signed_url_ttl_sec`, `retention_days`, `max_stage_bytes`, and `schedule_hours` (never zeroed).
  - [x] Updating an access tier preserves/updates `max_async_tasks`, `is_default`, `sort_order`; user tier assignment round-trips RPM/concurrency/async overrides (`internal/store/auth.go` no longer zeroes omitted fields).
  - [x] Editing a subscription plan preserves `sort_order`; switching model billing modes preserves `min_hold_micro`, `sort_order`, and `retail_spec_json`.
  - [x] Atomic `PUT /api/v1/admin/settings`: flat legacy commerce payloads remain accepted; optional blocks `{commerce?, guardrails?, paymux?, media_s3?, backup_s3?, console_config?}` use pointer semantics (omitted block / nil sub-field preserves DB; secret nil preserves ciphertext; no masked placeholders echoed); `SaveSettingsAtomic` validates all blocks (incl. commerce `revision` CAS + currency-change lock) before any write, writes upserts + `admin_audit_logs` in one tx, and returns unified snapshot including `console_config`.
  - [x] `PUT /api/v1/portal/keys/{id}`, `PUT /api/v1/admin/guardrails/rules/{id}`, `ProbeResult`, `/mcp`, `embedding`, `retail_spec_json`, and extended usage/S3/redeem/margin fields are exercised by UI and tests.
- **Security / Financial Gates**:
  - [x] `POST /api/v1/admin/proxies/{id}/test` rejects user-supplied URLs and executes only the server-controlled `HEAD` probe against the fixed safe endpoint (`https://www.gstatic.com/generate_204`, test-injectable only) via `internal/egress.Pool.Do` (`EgressProxyRequired` + post-DNS SSRF `DialControl` + `5s` timeout) with full `egress.ScrubCredentials` redaction.
  - [x] `reset-quota` resets only `used_micro = 0` on the subscription's active anchored 5h/7d windows (`domain.AnchorWindow(sub.StartsAt, now, ...)`), treats 0 rows as idempotent success, never modifies `held_micro`, writes `admin_audit_logs` in the same tx; concurrent holds settle/release without corruption.
  - [x] Self-registration defaults off; disabled returns `403 registration_disabled`; enabled always creates `RoleUser` with `0` balance, enforces password `>= 8` without breaking existing `HashPassword` unit tests; registration/password/disable limiters are per-IP keyed strictly on `RemoteAddr` (never blindly trusting `X-Forwarded-For`).
  - [x] Admin cannot disable self; disabling a user atomically deletes sessions via `DeleteUserSessions` (`internal/store/m5_auth.go`) and blocks existing sessions + API keys.
  - [x] Password change verifies current password (`>= 8`) and revokes sibling sessions via `DeleteUserSessionsExcept`; user TOTP uses `internal/auth` RFC 6238 primitives.
  - [x] Playground keeps virtual key in React memory only (no `localStorage`/`sessionStorage`/cookie) and calls `/v1/*` directly.
- **White-Label / Visual / i18n / Shell Gates**:
  - [x] `whitelabel_firewall_test.go` walks `POST /api/v1/portal/keys` and every `/api/v1/public/*` and `/api/v1/portal/*` response with zero forbidden keys/values; forbids `storage_key|webhook_url|webhook_secret`; portal tasks/media returns strict `PortalMediaItem{id, content_type, size_bytes, url, expires_at}` from owner-scoped `ListMediaAssetsByTask` with freshly minted signed URLs and never leaks raw `domain.AsyncTask`, `domain.MediaAsset`, `storage_key`, expired `result_json` URLs, or upstream URLs.
  - [x] `check:whitelabel` confirms 3 physically split chunks and zero forbidden terms outside admin/vendor chunks; Portal `/admin` shortcut does not import `@/apps/admin/*`.
  - [x] `check:i18n` (updated `web/scripts/check-i18n.mjs`) confirms 100% EN↔ZH parity across shared and split `web/src/apps/admin/i18n/{en,zh-CN,index}.ts` dictionaries; Admin keys strictly excluded from shared `web/src/i18n/`; no hardcoded user-facing strings in new/modified surfaces.
  - [x] ESLint visual rules pass: 3-layer tokens only, `Geist`/`JetBrains Mono` `tabular-nums`, flat `1px` hairlines, no raw colors/gradients/emojis/third-party primitives in `apps/**`.
  - [x] Every production file `<= 600 LOC` (target `<= 450 LOC`); `PortalApp.tsx` and `DocsApp.tsx` each `<= 300 LOC`; zero new top-level `internal/*` packages, backend additions in dedicated `m5_*` files.
  - [x] `web/src/components/shell/app-shell.tsx:82` renders live `/health` status indicator alongside `sidebarFooter` (not replaced by `??`); `web/e2e/smoke.spec.ts` updated and green in each phase `M5-1`→`M5-4`.
  - [x] Playwright Desktop Light/Dark `1440x900` + Mobile `390x844` smoke suites pass with zero console errors, zero horizontal overflow, and working bookmarkable sub-routes.
- **Verification Gates**:
  - [x] `gofmt -l .` clean; Linux + Windows `CGO_ENABLED=0 go vet ./...` clean; `go test -count=1 ./...` green including SQLite/PG migration parity.
  - [x] `pnpm run typecheck`, `lint`, `test:eslint-rules`, `check:loc`, `build`, `check:whitelabel`, `check:i18n`, `test:e2e` all green.
  - [x] `docs/ROADMAP.md` and `docs/subsystems/README.md` closed with commit references; no changes to `paymux`, `cmd/adapter-cli` runtime isolation, or permanent Non-Goals.
