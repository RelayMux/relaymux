# M6 Hard Specification · Visual Ergonomics, Interactive Charts & Motion, Analytics & Developer Onboarding

**Status:** Completed on `work/m6-polish` (`4e50f0c`), awaiting human merge review. Spec approved on 2026-12-17. | **Prerequisite:** M5 (`9632e32` / `b9aeb43`).
**Target Modules:** Mod 0 (`store`), Mod 1 (`auth`), Mod 7 (`api`, `web/src/styles`, `web/src/components/{ui,charts,shell}`, `web/src/apps/{docs,portal,admin}`, `web/src/i18n`).
**Clean-Room Note:** Informed by functional/ergonomic comparison with commercial gateways (New API v1.0.0-rc.52) while preserving 100% original Go/React/TypeScript code, Model-First routing, physical 3-surface white-label isolation, and Linear-inspired restraint.

---

## 1. Empirical Pre-M6 Visual Ergonomics & Feature Gap Audit

1. **Flattened micro-typography**: Live DOM measurements show `83%–99%` of text nodes `<= 13px` and `37%–61% <= 12px`, with missing `h1` hierarchy on many views. `web/src/styles/tokens.css:51` lacks a CJK font fallback stack, and blanket negative letter-spacing compresses Chinese glyphs at operational sizes.
2. **Always-open inline CRUD forms**: 7+ Admin views keep create/edit forms permanently expanded above the data table, crowding the fold with zero progressive disclosure (primary task vs. configuration noise has no separation).
3. **Box-in-box border clutter & harsh polarity**: A single usage view renders `167` visible borders; `Panel` wraps bordered `MetricStrip`/`DataTable` producing nested frames. Light mode uses `#111318` ink on `#FFFFFF` (`18.5:1` glare) with a weak `#F7F8FA` canvas-vs-panel separation; Dark mode uses near-black `#0B0C0E` canvas.
4. **Cramped vertical rhythm & monospace overuse**: Controls are `h-8` (`32px`), cards use `p-3/p-4` with `8px` sharp panel corners and tight stacking, while `JetBrains Mono` covers `85%` of table screen area (body text, labels, and prose rendered as code).
5. **Static charts & missing micro-motion**: Charts have no cursor crosshair, floating tooltip, legend toggles, or line/bar switching; Radix overlays enter/exit without transitions; sidebar cannot collapse; copy/loading actions lack immediate micro-feedback.
6. **Incomplete EN/ZH i18n & non-persistent preferences**: Legacy Admin views (`ModelsRoutesView`, `ProvidersView`, `MarginAnalyticsView`, `UsersTiersView`, `BillingOpsView`, `GuardrailsView`, `OpsAuditView`, `SettingsTabsView`) still emit hardcoded English strings; locale is memory-only and resets on reload.
7. **Functional console gaps**:
   - Admin/Portal analytics lack model-level technical telemetry (RPM/TPM, cache hit rate, latency, TTFT, throughput, Top Models/Users drill-down) and per-model spend/token/request share with prompt-cache savings.
   - Model Marketplace lacks Card ⇄ Table view, `/1M ↔ /1K` price units, one-click Copy Model ID, anonymized 24h health badges/sparkline, and Model Detail Drawer.
   - Developer onboarding lacks one-click client config templates, collapsible 3-step Portal onboarding, endpoint latency tester, FAQ accordion, and notification bell.
   - `DataTable` lacks column sorting, column visibility, page-size selector, and Reset Filters; Redeem UI lacks individual code rows and purge-invalid; API keys lack pause/resume (`active↔disabled`); Account lacks active session device manager; Playground is single-turn only; Task lists lack `task_id`/date filters and duration display.
8. **Zero SQL migrations needed — Phase 0 verified real schema mapping**: Existing tables (`api_keys.status`, `sessions`, `redeem_codes`, `usage_records`, `async_tasks`, `settings['console_config']`) already support 100% of M6 with zero DDL changes and zero new top-level `internal/*` packages:
   - `usage_records` real columns are `duration_ms` (not `latency_ms`), `cached_input_tokens` (not `cache_read_tokens`), `status_code`, and `error_code` (success = `status_code < 400 AND error_code = ''`); derive `avg_tps`, `cache_hit_bps`, cache savings, and the 24h sparkline from existing columns + `models` pricing.
   - `redeem_codes` real columns are `(code_hash, batch_id, code_hint, status, redeemed_by, redeemed_at)`; individual rows `JOIN redeem_batches` (`kind`, `amount_micro`, `plan_id`, `code_expires_at`, `created_at`) + `LEFT JOIN users` (`redeemed_by_email`); `purge-invalid` atomically marks expired `unused` codes as `'revoked'` inside a single transaction and writes `admin_audit_logs`.
   - `async_tasks` primary key is `id` (`task_id` query filters `id`); duration is computed from `created_at → completed_at` (terminal) or `created_at → now` (active).

---

## 2. Locked Product & Design Decisions (D1–D6)

**D1 · Visual Ergonomics & Breathing-Room Calibration (`docs/DESIGN.md` + `tokens.css`)**
- **Light mode**: canvas `#F3F5F8`, panel `#FFFFFF` with subtle semantic `--shadow-panel` (`0 1px 2px rgba(15, 23, 42, 0.04)`, defined in `tokens.css`/`@theme` only — never raw `rgba()` in JSX; zero heavy `shadow-md+`), softer hairline `#E4E7EE`, reduced-glare ink `#181B22`.
- **Dark mode**: softer obsidian canvas `#111318`, panel `#181B22`, elevated `#20242E`, hairline `#272C36`, cloud ink `#EDF0F5`.
- **Typography**: CJK-aware sans stack `"Geist Variable", "Geist", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei UI", "Noto Sans SC", -apple-system, sans-serif`; disable negative letter-spacing on `html[lang="zh-CN"]`; lift scale to `h1 22–24px`, `h2 16px`, body `14px`, minimum label `12px`.
- **Geometry & rhythm**: `h-9` (`36px`) controls, `8px` control radius, `12px` panel radius, `p-5/p-6` panel padding, `space-y-6` section rhythm, `>= 48px` table rows with two-line primary/secondary cells; eliminate box-in-box nesting (`Panel` must not frame bordered `MetricStrip`/`DataTable`); restrict `tabular-mono` strictly to numbers, money, IDs, keys, and code.
- **Existing style fixes**: define/align subtle signal tokens so existing `bg-healthy-subtle`/`bg-danger-subtle` usages resolve; keep new exported hooks in `.ts` files (`eslint --max-warnings 0`).
- **E2E sync**: synchronously update `web/e2e/smoke.spec.ts` body background RGB assertions to `rgb(243, 245, 248)` (light) / `rgb(17, 19, 24)` (dark) in `M6-1`; local Chrome 3-scenario gate covers Desktop Light `1440x900`, Desktop Dark `1440x900`, and Mobile `390x844` (both themes).

**D2 · Progressive Disclosure (Drawer/Modal-First CRUD) & DataTable Ergonomics**
- Move create/edit forms into animated `Drawer`/`Modal` across Providers, Proxies, Models, Routes, Plans, Users, Tiers, Guardrails Rules, Announcements, and Redeem Batches; each main page keeps a clean `PageHeader` + primary CTA + compact `FilterBar` + spacious table/cards.
- Upgrade `DataTable` with column sorting, column visibility popover, page-size selector (`20/50/100`), and one-click Reset Filters while preserving sticky headers, right-aligned `tabular-nums`, and scroll-safe wrappers.

**D3 · Interactive SVG Charts (`web/src/components/charts/`) & Restrained Motion (`web/src/styles/motion.css`)**
- Zero third-party chart libraries; pure token-styled SVG components: `InteractiveTrendChart` (cursor crosshair, floating tooltip, clickable legend toggles, Line/Bar/Stacked toggle, dashed Y-grid), `HorizontalRankChart` (click-to-drill-down), `DonutShareChart` (linked legend hover), `MiniSparkline`.
- Motion constitution (`150–220ms`, `cubic-bezier(0.16, 1, 0.3, 1)`): Radix `data-[state]` Drawer slide, Modal/CommandPalette scale+fade, Toast slide+fade, desktop collapsible sidebar (`220px ↔ 60px`, persisted in `localStorage`), Accordion smooth expand, subtle view/tab fade-in, Copy→Check micro-feedback, button loading spinner, and full `@media (prefers-reduced-motion: reduce)` degradation.
- `web/src/components/ui/accordion.tsx` is a zero-new-dependency WAI-ARIA implementation (CSS `grid-template-rows` smooth expand + ARIA/keyboard support + `prefers-reduced-motion`), requiring no extra Radix npm install.

**D4 · 100% EN/ZH i18n Closure + Persistent Preferences**
- Zero hardcoded English strings across all 3 surfaces (including legacy `BillingOpsView`, `BillingSubsOrdersPanel`, `UsersTiersView`); split Admin i18n into modular files (`en-core.ts`, `en-ops.ts`, `zh-core.ts`, `zh-ops.ts`, `index.ts`) keeping every file `<= 450 LOC` and update `web/scripts/check-i18n.mjs` for parity checks across all modules; note shared i18n entry is `web/src/i18n/index.tsx` (not `.ts`), and keep any new exported hooks in `.ts` files (`eslint --max-warnings 0`).
- Persist locale (`relaymux_locale`) and sidebar collapse (`relaymux_sidebar_collapsed`) in `localStorage`; synchronize `<html lang>` on every locale change and initial boot.

**D5 · Model Telemetry, Operational Depth & Session Security (Zero Migrations)**
- Add dedicated `m6_*` backend files (no new top-level `internal/*` packages, all files `<= 450 LOC`), with strict white-label firewall coverage on every new public/portal endpoint.
- **Schema & query mapping**: aggregate from real `usage_records` columns (`duration_ms`, `cached_input_tokens`, `status_code`, `error_code`, success = `status_code < 400 AND error_code = ''`) + `models` pricing; `redeem_codes` rows `JOIN redeem_batches` + `LEFT JOIN users`; `async_tasks` filters on primary key `id` and computes duration from `created_at → completed_at` (terminal) or `created_at → now` (active).
- **Session security**: `domain.Session.CSRFToken` carries `json:"csrf_token"`, so session endpoints MUST serialize only a dedicated `SessionView` DTO (never `domain.Session`); add `sessionFromContext()` helper in `internal/api/auth_handlers.go` and normalize login `ip_addr` via `clientRemoteIP(r)`. Never serialize `token_hash`.
- **Redeem codes**: individual rows expose `code_hint` and never `code_hash`; `purge-invalid` atomically marks expired `unused` codes as `'revoked'` inside a single transaction and writes `admin_audit_logs`.
- **Key status**: `PUT /api/v1/{portal,admin}/keys/{id}/status` enforces `revoked` terminal (`409 Conflict`), and `UpdateAPIKey` is relaxed to `status IN ('active', 'disabled')` so paused keys remain editable.
- **Batch probe**: `POST /api/v1/admin/providers/probe-batch` reuses `catalog.Service.ProbeProvider` with a concurrency semaphore capped at 4 and per-provider timeout capped at `10s`.
- **Console config & firewall**: extend `domain.ConsoleConfig`, `ConsoleConfig.Validate()`, `ConsoleConfigPatch`, `mergeConsolePatch`, `admin_settings_m5.go`, and `public_console.go` for `faq_items` (max 30 plain-text items) and `gateway_endpoints` (max 10 `http://`/`https://` URLs). In `whitelabel_firewall_test.go`, add `token_hash|csrf_token|code_hash` to the global forbidden key regex + seeded secret leak values; specifically assert zero raw request counts (`requests`/`count`) on `GET /api/v1/public/models/metrics` while allowing user-scoped request/token/spend share on `GET /api/v1/portal/analytics/models`.

**D6 · Model Marketplace, Developer Onboarding & Multi-Turn Playground**
- Model Marketplace: Card ⇄ Table toggle, `/1M ↔ /1K` toggle, one-click Copy Model ID, anonymized 24h health/latency/throughput badges + Sparkline, Model Detail Drawer.
- Developer onboarding: one-click client config templates (Claude Code / Codex CLI / Cursor / Cherry Studio / OpenAI & Anthropic SDKs), collapsible 3-step Portal onboarding, endpoint latency card, FAQ accordion, and topbar notification bell.
- Playground: multi-turn conversation with system prompt, `temperature`/`max_tokens`, and live TTFT/token display; memory-only `sk-rm-*` key with `credentials: "omit"` and direct `/v1/*` calls.

---

## 3. New / Extended HTTP Contracts (Zero Migrations)

**Public (`whiteLabelStrict`, firewall-tested):**
- `GET /api/v1/public/models/metrics` — anonymized 24h metrics per storefront-visible enabled model (`id`, `success_rate_bps`, `avg_latency_ms`, `avg_tps`, `sparkline_24h` [24 normalized hourly buckets]); derived from `duration_ms`/`cached_input_tokens`/`status_code`/`error_code` + `models` pricing; ZERO supplier/provider/route/cost/raw-request-count (`requests`/`count`) leakage.
- `GET /api/v1/public/console-config` — extended with optional `faq_items` (`[{question, answer}]`, max 30 plain-text items) and `gateway_endpoints` (`[{name, description, url}]`, max 10 `http://`/`https://` URLs) stored in existing `settings['console_config']`, validated via `ConsoleConfig.Validate()`.

**Portal (`requirePortal` / `requirePortalModule`, firewall-tested):**
- `GET /api/v1/portal/analytics/models?days=7&from=&to=` — user-scoped model spend/token/request share plus prompt cache read/write savings (user-scoped `requests` share is permitted here, unlike public metrics).
- `PUT /api/v1/portal/keys/{id}/status` — body `{status: "active" | "disabled"}`; owner-scoped; rejects transitions on `revoked` keys (`409`); `UpdateAPIKey` relaxed to `status IN ('active', 'disabled')` so paused keys remain editable.
- `GET /api/v1/portal/sessions` — lists active non-expired sessions for current user (`id`, `ip_addr`, `user_agent`, `created_at`, `expires_at`, `is_current`) via dedicated `SessionView` DTO (never serializes `domain.Session`, `token_hash`, or `csrf_token`); `sessionFromContext()` helper in `auth_handlers.go`; login `ip_addr` normalized via `clientRemoteIP(r)`.
- `DELETE /api/v1/portal/sessions/{id}` — revokes a single owned session; returns `400` if targeting the current session (use `/auth/logout` instead).
- `POST /api/v1/portal/sessions/revoke-others` — revokes all sibling sessions via `DeleteUserSessionsExcept`.
- `GET /api/v1/portal/tasks` — extended with `task_id` (filters `async_tasks.id`), `from`, `to` query filters; duration computed from `created_at → completed_at` (terminal) or `created_at → now` (active).

**Admin (`requireAdmin` + CSRF on mutations):**
- `GET /api/v1/admin/analytics/models?days=7&from=&to=` — technical telemetry: `total_requests`, `success_rate_bps`, `total_tokens`, `cache_read_tokens`, `cache_write_tokens`, `cache_hit_bps`, `avg_rpm`, `avg_tpm`, `avg_latency_ms`, `avg_ttft_ms`, `avg_tps`, `daily[]`, `top_models[]` (`model_id`, `requests`, `tokens`, `charge_micro`, `success_rate_bps`, `avg_latency_ms`), `top_users[]` (`user_id`, `email`, `requests`, `tokens`, `charge_micro`).
- `GET /api/v1/admin/redeem-codes?batch_id=&status=&limit=50&offset=0` — individual code rows from `redeem_codes JOIN redeem_batches LEFT JOIN users` (`code_hint`, `batch_id`, `kind`, `amount_micro`, `plan_id`, `status`, `redeemed_by_email`, `redeemed_at`, `code_expires_at`, `created_at`); NEVER exposes `code_hash`.
- `POST /api/v1/admin/redeem-codes/purge-invalid` — atomically marks expired `unused` codes as `'revoked'` inside a single transaction and writes `admin_audit_logs`.
- `PUT /api/v1/admin/keys/{id}/status` — body `{status: "active" | "disabled"}`; rejects `revoked` keys with `409`; `UpdateAPIKey` relaxed to `status IN ('active', 'disabled')`; writes `admin_audit_logs`.
- `POST /api/v1/admin/providers/probe-batch` — reuses `catalog.Service.ProbeProvider` with a concurrency semaphore capped at 4 and per-provider timeout capped at `10s`; probes selected (or all enabled) providers and returns a per-provider `ProbeResult` map.
- `GET /api/v1/admin/tasks` — extended with `task_id` (filters `async_tasks.id`), `from`, `to` filters; duration computed from `created_at → completed_at` (terminal) or `created_at → now` (active).
- `GET|DELETE /api/v1/admin/auth/sessions[/{id}]` & `POST /api/v1/admin/auth/sessions/revoke-others` — reuses the same owner-scoped session logic via `SessionView` DTO and `sessionFromContext()` (own sessions only; current-session delete `400`; never serializes `domain.Session` or leaks `token_hash`/`csrf_token`).

---

## 4. Explicit M6 Non-Goals

- No channel × user-group coupling, affiliate/referral/check-in reward systems, or channel-first routing.
- No third-party OAuth/Passkey/WebAuthn/SMTP email verification or embedded payment SDKs (`paymux` remains untouched).
- No third-party heavy chart/UI libraries (`echarts`, `recharts`, `chart.js`, `antd`, `mui`) — token-styled SVG and wrapped Radix primitives only.
- No new SQL migrations, no DDL changes, and no new top-level `internal/*` packages.
- No server-side session-proxied Playground inference (memory-only key against `/v1/*` only).

---

## 5. File & Split Plan (Every M6 File <= 450 LOC & Zero DAG Violations)

**LOC gate precision**: The repo hard ceiling remains `<= 600 LOC` (enforced by `internal/archtest` and `check-loc.mjs`; 8 pre-existing M1–M3 Go files are 470–559 LOC and stay untouched). **All M6 new or modified production files** stay `<= 450 LOC`, and `PortalApp.tsx`/`DocsApp.tsx` stay `<= 300 LOC`.

**Backend (strictly within `L0`–`L5`; no new packages):**

| Planned File | Layer | Est. LOC | Responsibility |
| :--- | :---: | :---: | :--- |
| `internal/domain/m6_polish.go` | `L0` | `~120` | M6 DTOs/constants (`ModelMetrics`, `ModelTelemetry`, `PortalModelShare`, `SessionView`, key status transitions) |
| `internal/store/m6_analytics.go` | `L0` | `~320` | Telemetry aggregation on real `usage_records` (`duration_ms`, `cached_input_tokens`, `status_code < 400 AND error_code = ''`), derived `avg_tps`/`cache_hit_bps`/cache savings + `models` pricing, model/user share, public anonymized 24h metrics/sparkline |
| `internal/store/m6_ops.go` | `L0` | `~340` | Redeem rows `JOIN redeem_batches LEFT JOIN users` + single-tx purge-invalid (`unused` expired → `'revoked'`, audit), key status transition, session listing/revocation reuse, task filters on `async_tasks.id` + duration from `created_at → completed_at`/`now` |
| `internal/api/admin_m6_ops.go` | `L5` (`api`) | `~420` | Admin handlers: model analytics, redeem rows/purge, key status, batch probe (reuses `catalog.Service.ProbeProvider`, semaphore 4, timeout `10s`), task filters, admin sessions |
| `internal/api/portal_m6_ops.go` | `L5` (`api`) | `~300` | Portal handlers: model analytics, key status, sessions (`SessionView` only), task filters; strict white-label DTO mapping |
| Existing: `internal/{domain/m5_console.go,store/m5_settings.go,api/admin_settings_m5.go,api/public_console.go,api/auth_handlers.go,api/whitelabel_firewall_test.go}` | `L0`/`L5` | `<= 450` each | `console_config` extension (`faq_items` max 30, `gateway_endpoints` max 10 URLs) through `Validate()`/`ConsoleConfigPatch`/`mergeConsolePatch`/public DTO; `sessionFromContext()` + `clientRemoteIP(r)` login normalization; `token_hash|csrf_token|code_hash` firewall regex + seeded values; `UpdateAPIKey` relaxed to `status IN ('active','disabled')` |

**Frontend (3-surface isolation preserved; every file `<= 450 LOC`, `PortalApp`/`DocsApp <= 300 LOC`):**

| Planned File | Est. LOC | Responsibility |
| :--- | :---: | :--- |
| `web/src/styles/tokens.css` (extended) | `~190` | D1 calibrated light/dark tokens, CJK stack, radii, subtle signal tokens (`healthy-subtle`/`danger-subtle`), token-only `--shadow-panel` in `tokens.css`/`@theme`, typography/geometry tokens |
| `web/src/styles/motion.css` | `~120` | D3 keyframes, Radix overlay transitions, reduced-motion degradation |
| `web/src/components/charts/InteractiveTrendChart.tsx` | `~260` | Crosshair, tooltip, legend toggles, Line/Bar/Stacked |
| `web/src/components/charts/HorizontalRankChart.tsx` | `~130` | Ranked horizontal bars with click drill-down |
| `web/src/components/charts/DonutShareChart.tsx` | `~140` | Share donut with linked legend hover |
| `web/src/components/charts/MiniSparkline.tsx` | `~80` | 24-bucket sparkline |
| `web/src/components/charts/index.ts` | `~15` | Barrel exports |
| `web/src/components/ui/accordion.tsx` | `~90` | Zero-new-dependency WAI-ARIA accordion (CSS `grid-template-rows` smooth expand + ARIA/keyboard + `prefers-reduced-motion`; no Radix install) |
| `web/src/components/ui/table-toolbar.tsx` | `~180` | Sort/column visibility/page-size/reset-filter controls |
| `web/src/components/ui/data-table.tsx` (upgraded) | `~280` | Sorting, visibility, page-size (`20/50/100`), reset filters |
| `web/src/components/ui/{drawer,modal,toast,panel,metric-strip}.tsx` | `~60–110` each | Motion transitions, box-in-box elimination, shadow token usage |
| `web/src/components/shell/app-shell.tsx` (extended) | `~360` | Collapsible `220px ↔ 60px` sidebar persisted in `localStorage`, notification bell slot |
| `web/src/i18n/{index.tsx,en.ts,zh-CN.ts}` (extended) | `<= 450` each | Shared Docs/Portal keys, persistent locale + `<html lang>` sync (exact entry `web/src/i18n/index.tsx`) |
| `web/src/apps/admin/i18n/{en-core,en-ops,zh-core,zh-ops,index}.ts` | `<= 450` each | Split Admin dictionaries with 100% EN/ZH parity |
| `web/src/apps/admin/ModelTelemetryView.tsx` | `~320` | Admin model telemetry dashboard, Top Models/Users, Trend/Rank/Donut charts |
| `web/src/apps/admin/{ProvidersView,ProxiesPanel,ModelsRoutesView,RouteFormPanel,ModelFormPanel}.tsx` | `<= 420` each | Drawer/Modal-first CRUD; Provider batch probe; zero inline form crowding |
| `web/src/apps/admin/{PlansUsersPanel,UsersTiersView,TiersKeysPanel,GuardrailsRulesPanel,AnnouncementsPanel,BillingRedeemPanel,BillingOpsView,BillingSubsOrdersPanel}.tsx` | `<= 420` each | Drawer/Modal-first CRUD, key pause/resume, redeem rows + purge-invalid, 100% i18n on actual Billing/Users panels |
| `web/src/apps/admin/{DashboardView,MarginAnalyticsView,RequestLogsView,PluginsTasksView,OpsAuditView,SettingsTabsView}.tsx` | `<= 420` each | Interactive charts, task filters/duration, 100% i18n, ergonomic spacing |
| `web/src/apps/docs/ClientQuickConfig.tsx` | `~240` | One-click client config templates (Claude Code/Codex CLI/Cursor/Cherry Studio/SDKs) |
| `web/src/apps/docs/{DocsCatalogSection,DocsQuickstartSection,DocsApp}.tsx` | `<= 300` each | Card/Table, `/1M↔/1K`, Copy ID, 24h health badges + Sparkline, Detail Drawer |
| `web/src/apps/portal/{PortalOverviewSection,PortalModelsSection,PortalModelDetailDrawer,PortalOnboarding}.tsx` | `<= 320` each | 3-step onboarding, endpoint latency card, FAQ accordion, model share chart, marketplace upgrade |
| `web/src/apps/portal/{PortalKeysSection,PortalAccountSection,PortalSessionsPanel,PortalTasksSection,PortalPlaygroundSection,PortalPlaygroundChat}.tsx` | `<= 320` each | Key pause/resume, session device manager, task filters/duration, multi-turn Playground |
| `web/src/apps/portal/{PortalApp,PortalBillingSection,PortalTopbarBell}.tsx` | `<= 300` (`PortalApp`) | Notification bell, persistent locale, FAQ/gateway endpoints config rendering |

**Frontend hygiene**: new exported hooks live in `.ts` files and `eslint --max-warnings 0` must pass; no raw `rgba()`/`#hex` in JSX (only token classes/variables); `--shadow-panel` exists solely in `tokens.css`/`@theme`.

---

## 6. Phased Execution Plan (`M6-0` → `M6-4`) on `work/m6-polish`

All work lands on branch `work/m6-polish`; no unattended merge to `main`. Every phase `M6-1`–`M6-4` keeps `web/e2e/smoke.spec.ts` updated and green in the same commit.

### M6-0 · Branch Cut, Spec Sign-Off & Design Constitution Alignment
- Cut `work/m6-polish` from M5 head (`b9aeb43`); explicit human approval of this spec granted on 2026-12-17 (including Phase 0 empirical revisions); update `docs/DESIGN.md` (calibrated tokens, typography, motion, progressive disclosure), `docs/ROADMAP.md`, and `docs/subsystems/README.md`.
- **Gate:** Docs-only diff; all references resolve; no code changes.

### M6-1 · Visual Ergonomics Tokens, Motion, Charts, DataTable, Shell, i18n Closure
- Apply D1 `tokens.css` + `docs/DESIGN.md` values; add `motion.css`; build zero-dependency WAI-ARIA `Accordion`; build `components/charts/*`; upgrade `DataTable`; make `AppShell` sidebar collapsible with `localStorage` persistence; fix existing undefined `bg-healthy-subtle`/`bg-danger-subtle` via subtle signal tokens; complete D4 EN/ZH i18n closure (split Admin dictionaries, update `check-i18n.mjs`, exact `web/src/i18n/index.tsx`, new hooks in `.ts` files) and persist locale with `<html lang>` sync; update `smoke.spec.ts` body background RGB assertions and animation waits.
- **Gate:** Typography/min-size/CJK/mono-usage ESLint+tests pass (including `--max-warnings 0`); charts interactive; reduced-motion verified; EN/ZH 100% parity; locale/sidebar persistence across reload; `smoke.spec.ts` green.

### M6-2 · Progressive Disclosure, Telemetry & Admin/Portal Operational Depth
- Move all Admin inline CRUD forms into animated `Drawer`/`Modal`; add `ModelTelemetryView` + `GET /admin/analytics/models`; upgrade `DashboardView`/`MarginAnalyticsView`/`PortalOverview` charts (Trend/Rank/Donut); Redeem individual code rows (`JOIN redeem_batches LEFT JOIN users`) + purge-invalid (expired `unused` → `'revoked'`, audited tx); API key pause/resume (`UpdateAPIKey` relaxed to `active`/`disabled`); provider batch probe (reuse `ProbeProvider`, semaphore 4, `10s` timeout); task `task_id`/date filters (on `id`) + duration display; Go handler/store tests; E2E sync.
- **Gate:** Zero always-open create/edit forms; telemetry handler tests cover real-column aggregation + cache bps + Top Models/Users; key pause/resume tests prove paused keys remain editable and `revoked` is terminal (`409`); purge-invalid audits atomically and marks `'revoked'`; batch probe bounded to 4 concurrent with `10s` timeout; E2E green.

### M6-3 · Marketplace, Developer Onboarding, Multi-Turn Playground & Session Security
- Model Marketplace upgrades (Card/Table, `/1M↔/1K`, Copy ID, anonymized 24h health badges + Sparkline, Detail Drawer); Docs client one-click config templates; Portal 3-step onboarding, endpoint latency card, FAQ accordion, notification bell; multi-turn Playground (system prompt, `temperature`/`max_tokens`, live TTFT/token display, memory-only key, `credentials: "omit"`); active session device manager for Portal and Admin using `SessionView` DTO + `sessionFromContext()` + `clientRemoteIP(r)`; task filters in Portal; E2E sync.
- **Gate:** Marketplace metrics endpoint contains zero protected keys or raw request counts; templates copy accurately; Playground multi-turn SSE verified without key persistence; session manager rejects current-session delete (`400`) and never serializes `domain.Session`/`token_hash`/`csrf_token`; E2E green.

### M6-4 · White-Label Firewall, Full E2E & Verification Closure
- Expand `internal/api/whitelabel_firewall_test.go` for EVERY new M6 public/portal endpoint (global forbidden regex `token_hash|csrf_token|code_hash` + seeded secret leak values; assert zero raw `requests`/`count` on public model metrics while allowing user-scoped share on portal analytics models; supplier/route/cost leakage); full local-Chrome 3-scenario Playwright E2E (Desktop Light `1440x900`, Desktop Dark `1440x900`, Mobile `390x844` both themes); single-binary and Docker verification; close `docs/ROADMAP.md` and `docs/subsystems/README.md` with commit refs.
- **Gate:** All Section 7 checklist items pass with zero skipped tests.

---

## 7. Acceptance Checklist (Pass/Fail Gates)

- **Visual Ergonomics Gates**:
  - [x] `tokens.css` matches D1 Light/Dark values (`#F3F5F8`/`#FFFFFF`/`#181B22`/`#E4E7EE`; `#111318`/`#181B22`/`#20242E`/`#272C36`/`#EDF0F5`) with token-only `--shadow-panel` defined in `tokens.css`/`@theme` only (never raw `rgba()` in JSX); no heavy `shadow-md+`; existing `bg-healthy-subtle`/`bg-danger-subtle` resolve via aligned subtle signal tokens.
  - [x] CJK font stack applied; `html[lang="zh-CN"]` disables negative letter-spacing; typography scale `h1 22–24px`, `h2 16px`, body `14px`, min label `12px`; controls `h-9`, panel radius `12px`, panel padding `p-5/p-6`, table rows `>= 48px` with two-line cells.
  - [x] Zero box-in-box nesting on usage/dashboard/analytics views; `tabular-mono` restricted to numbers/money/IDs/keys/code; measured visible border count on the usage view reduced drastically from pre-M6 `167`.
  - [x] No always-open inline create/edit forms in Admin: Providers, Proxies, Models, Routes, Plans, Users, Tiers, Guardrails Rules, Announcements, Redeem Batches all use animated Drawer/Modal CRUD.
- **Chart, Motion & DataTable Gates**:
  - [x] `InteractiveTrendChart` supports crosshair, floating tooltip, legend toggles, and Line/Bar/Stacked switching; `HorizontalRankChart` click drill-down; `DonutShareChart` linked legend hover; `MiniSparkline` renders 24 buckets.
  - [x] Motion timings are `150–220ms` with `cubic-bezier(0.16, 1, 0.3, 1)`; Drawer/Modal/CommandPalette/Toast transitions, sidebar collapse (`220px ↔ 60px`), zero-dependency WAI-ARIA `Accordion` (CSS `grid-template-rows` smooth expand, keyboard support, no extra Radix install), view/tab fade, Copy→Check, and button loading spinner all work; `prefers-reduced-motion: reduce` disables animation.
  - [x] `DataTable` supports sorting, column visibility popover, page size `20/50/100`, and one-click Reset Filters on every upgraded table.
- **i18n & Persistence Gates**:
  - [x] Zero hardcoded user-facing English strings across Docs, Portal, and Admin (including `ModelsRoutesView`, `ProvidersView`, `MarginAnalyticsView`, `UsersTiersView`, `BillingOpsView`, `BillingSubsOrdersPanel`, `GuardrailsView`, `OpsAuditView`, `SettingsTabsView`).
  - [x] Admin i18n split into `{en-core,en-ops,zh-core,zh-ops,index}.ts` with 100% EN↔ZH parity; all files `<= 450 LOC`; updated `check-i18n.mjs` passes; shared i18n entry is `web/src/i18n/index.tsx`; new exported hooks live in `.ts` files with `eslint --max-warnings 0`.
  - [x] Locale persists via `localStorage` (`relaymux_locale`) with `<html lang>` sync; sidebar state persists (`relaymux_sidebar_collapsed`); both survive reload.
- **Functional & Security Gates**:
  - [x] `GET /api/v1/public/console-config` round-trips `faq_items` (max 30 plain-text) and `gateway_endpoints` (max 10 `http://`/`https://` URLs) through `ConsoleConfig.Validate()`/`ConsoleConfigPatch`/`mergeConsolePatch`/`admin_settings_m5.go`/`public_console.go`; `GET /api/v1/public/models/metrics` returns anonymized 24h health/latency/throughput/sparkline derived from `usage_records` (`duration_ms`, `cached_input_tokens`, `status_code < 400 AND error_code = ''`) + `models` pricing with zero supplier/provider/route/cost/raw-count (`requests`/`count`) leakage.
  - [x] Admin model telemetry returns all D5 fields incl. `cache_hit_bps`, `avg_rpm`/`avg_tpm`, `avg_ttft_ms`, `avg_tps`, `daily[]`, `top_models[]`, `top_users[]`; Portal model share returns user-scoped spend/token/request share + cache savings (user-scoped share permitted).
  - [x] API key pause/resume (`active↔disabled`) works in Portal and Admin; `UpdateAPIKey` allows editing paused (`disabled`) keys while `revoked` remains terminal (`409`); Admin mutation writes `admin_audit_logs`.
  - [x] Session endpoints serialize only `SessionView` (never `domain.Session`, whose `CSRFToken` carries `json:"csrf_token"`), list active owned sessions with `is_current`, never leak `token_hash`/`csrf_token`; `sessionFromContext()` helper exists in `auth_handlers.go`; login `ip_addr` normalized via `clientRemoteIP(r)`; delete-current returns `400`; `revoke-others` uses `DeleteUserSessionsExcept`.
  - [x] Redeem code rows JOIN `redeem_batches` + `LEFT JOIN users` (`kind`/`amount_micro`/`plan_id`/`code_expires_at`/`created_at`/`redeemed_by_email`), include `code_hint`, and never `code_hash`; `purge-invalid` atomically marks expired `unused` codes as `'revoked'` in a single transaction, writes `admin_audit_logs`, and is covered by an audit test.
  - [x] Provider batch probe reuses `catalog.Service.ProbeProvider`, caps concurrency at 4, caps per-provider timeout at `10s`, and returns per-provider `ProbeResult`; Admin/Portal task lists filter by `task_id` (against `async_tasks.id`)/`from`/`to` and show duration from `created_at → completed_at` (terminal) or `created_at → now` (active).
  - [x] Playground multi-turn works with system prompt + `temperature`/`max_tokens` + live TTFT/token display; virtual key stays React-memory-only (`credentials: "omit"`, direct `/v1/*`, zero storage).
  - [x] `whitelabel_firewall_test.go` adds `token_hash|csrf_token|code_hash` to the global forbidden key regex + seeded secret leak values, walks every new M6 public/portal endpoint, forbids `storage_key`, `webhook_url`, `webhook_secret`, and supplier/route/cost/raw-count keys, and specifically asserts zero raw request counts (`requests`/`count`) on `GET /api/v1/public/models/metrics` while allowing user-scoped request/token/spend share on `GET /api/v1/portal/analytics/models`.
- **LOC, DAG & Verification Gates**:
  - [x] Repo hard ceiling remains `<= 600 LOC` (`internal/archtest`, `check-loc.mjs`; 8 pre-existing M1–M3 Go files are 470–559 LOC); **all M6 new or modified production files** stay `<= 450 LOC`; `PortalApp.tsx`/`DocsApp.tsx <= 300 LOC`; zero new top-level `internal/*` packages; `internal/archtest` DAG ratchet clean; zero SQL migrations added.
  - [x] `gofmt -l .` clean; `GOOS=linux`/`GOOS=windows` `CGO_ENABLED=0 go vet` clean; `go test -count=1 ./...` green (incl. new M6 store/handler/firewall tests).
  - [x] `pnpm run typecheck`, `lint`, `test:eslint-rules`, `check:loc`, `build`, `check:whitelabel`, `check:i18n`, `test:e2e` all green; local Chrome 3-scenario E2E covers Desktop Light `1440x900`, Desktop Dark `1440x900`, Mobile `390x844` (both themes); `smoke.spec.ts` asserts updated body bg RGB (`rgb(243, 245, 248)` light / `rgb(17, 19, 24)` dark) with zero console errors and zero horizontal overflow.


## 8. Verification Record (2026-12-17)

- **Phase commits:** M6-0 `c90888c`; M6-1 `8a74e36`; M6-2 `c488587` and `14e6226`; M6-3 `1160ccd`; M6-4 `4e50f0c`.
- **Go:** `go test -count=1 ./...` passed with the PostgreSQL test DSN configured and SQLite coverage enabled. Linux `CGO_ENABLED=1 go test -race -count=1 -p 2 ./...`, Linux/Windows `amd64` `CGO_ENABLED=0 go vet ./...`, DAG checks, and `gofmt -l .` on the LF-normalized commit passed.
- **Frontend:** Typecheck, lint with zero warnings, ESLint self-tests, LOC, i18n (1,584 EN/ZH keys), production build, and three-surface white-label checks passed. Of 205 changed Go/frontend production files, the largest is 449 lines; `DocsApp.tsx` is 231 and `PortalApp.tsx` is 298. No migrations, new `internal/*` packages, or dependencies.
- **Browser and distribution:** Chrome passed 14/14 tests against the embedded Windows binary and again against the Linux Docker image (`relaymux:m6-verify`, commit `4e50f0c`, non-root UID 65532). Desktop 1440×900 and mobile 390×844 covered light and dark, with zero console errors or horizontal overflow. Marketplace and multi-turn SSE tests used local fixtures; auth, session revocation, operational APIs, and SSR used the real server.
- **Visual measurement:** A controlled 20-row Portal Usage Logs comparison reduced bordered elements within the page content from 80 to 43. Desktop text nodes at or below 13 px dropped from 232/237 to 82/242; the model input's outer control increased to 36 px. This fixture is separate from the initial audit’s 167-border observation.
