# M2 Hard Specification · Commerce, Margin Guard, Live White-Label Console + `paymux` V1 Contract

**Status:** Draft (Awaiting Human Sign-Off — ZERO M2 code before approval)  
**Target Modules:** `Mod 0` (`ops` audit log, FX store), `Mod 2` (`pricingsync`), `Mod 3` (`pricing`, `subscription`, `payment`, `ledger` funding sources), `Mod 6` (`guardrails` hook only), `Mod 7` (public/portal/admin APIs + 4 flagship views)  
**Prerequisite:** M1 (`8853b47`) + M1 self-review fixes.  
**Clean-Room Note:** Wanflux `llm-cost`, `fx-sync`, `llm-pricing-sync`, `provider-pricing-sync`, and redeem-code flows were read for first-party lessons only. Third-party pricing formats (e.g. New API public `/api/pricing` ratios) are parsed from public docs into behavior specs + Golden fixtures; zero third-party source is copied.

---

## 1. Money Model & Unified `cost_spec_json` v1

- **Base currency** (`settings.base_currency`, `CNY` or `USD`): 1 credit = 1 base-currency unit = `1_000_000` micro. **Immutable once any `ledger_entries` row exists** (changing it would silently re-denominate history).
- **FX** stored as integer `rate_ppm` = base units per 1 USD × 1e6 (e.g. 7.24 → `7_240_000`). Conversion: `cost_base = ceil(cost_usd_micro × rate_ppm / 1e6)` via existing `domain.MulDivCeilInt64`. Zero floats anywhere in billing.
- **Retail** stays on `models` (M1 columns) + `models.retail_spec_json.tiers` for per-unit tiers (M3 multimodal).
- **Cost** lives only on `model_routes.cost_spec_json` (one schema for all modalities):

```json
{
  "v": 1,
  "currency_mode": "usd_live | base_1to1 | custom_fx | fixed_monthly",
  "custom_fx_ppm": 7240000,
  "input_micro_per_1m": 0, "output_micro_per_1m": 0,
  "cache_read_micro_per_1m": 0, "cache_write_micro_per_1m": 0,
  "per_call_micro": 0,
  "tiers": { "<tier_key>": 0 },
  "monthly_fee_micro": 0,
  "pricing_sync": { "locked": false, "listing_code": "", "last_synced_at": "" }
}
```

  Prices are in the *source* currency (USD for `usd_live`/`custom_fx`, base for `base_1to1`). `fixed_monthly` ⇒ marginal cost `0`, ROI = 30-day attributed revenue ÷ `monthly_fee_micro`. Empty `{}` (all M1 routes) ⇒ status `cost_unknown`.

## 2. Dual-Engine Migration Draft (`0003_m2_commerce.sql`)

| Table / Change | Key Columns (`*_micro` = int64) | Invariant |
| :--- | :--- | :--- |
| `settings` | `key PK`, `value_json`, `updated_by`, `updated_at` | `base_currency`, `margin_floor_bps` (def `0`), `fx_bounds`, `guardrails`, `paymux` (secret encrypted via store vault). |
| `fx_rates` | `id`, `pair` (`USD/CNY`), `rate_ppm`, `source`, `fetched_at` | Append-only; out-of-bounds (`CNY ∈ [4.0, 10.0]`) never written. |
| `admin_audit_logs` | `id`, `actor_user_id`, `action`, `target`, `detail_json`, `ip`, `created_at` | Every lossy override, pricing apply, balance adjust, settings change. |
| `subscription_plans` | `id`, `name`, `price_micro`, `duration_days`, `daily/weekly/monthly_quota_micro` (`0` = unlimited), `model_scope_json`, `enabled`, `sort_order` | **Physically separate from `access_tiers`** (billing ≠ access). |
| `user_subscriptions` | `id`, `user_id`, `plan_id`, `status`, `starts_at`, `expires_at`, `source` (`admin/redeem/payment`), `source_ref` | One user may stack plans; consumed in `expires_at ASC` order. |
| `subscription_window_usage` | `id`, `user_subscription_id`, `window_kind` (`day/week/month`), `window_start`, `used_micro`, `held_micro`, `UNIQUE(sub, kind, start)` | CAS: `used + held + Δ <= quota`. |
| `redeem_batches` / `redeem_codes` | batch: `kind` (`wallet/plan`), `amount_micro`, `plan_id`, `count`, `code_expires_at`; code: `code_hash UNIQUE`, `code_hint`, `status`, `redeemed_by/at` | Plaintext shown once at creation (CSV); CAS `unused → redeemed`. |
| `payment_orders` | `id`, `user_id`, `kind` (`topup/plan`), `plan_id`, `amount_micro`, `currency`, `status` (`pending/paid/failed/expired/amount_mismatch`), `provider_ref`, `checkout_url`, `paid_at` | CAS `pending → paid` exactly once. |
| `payment_webhook_events` | `event_id PK`, `order_id`, `payload_sha256`, `received_at` | Replays are 200 no-ops. |
| `ALTER holds` | `+ funding_source` (`wallet/subscription`), `+ user_subscription_id NULL` | Settle routes overflow correctly. |
| `ALTER usage_records` | `+ cost_micro`, `+ funding_source` | Gross margin = Σcharge − Σcost per provider/model. |
| `ALTER providers` | `+ pricing_sync_json` | Sync config + last drift snapshot. |

## 3. Core Invariants

1. **Margin Guard (component-by-component, tier-by-tier)**: for each priced component `c` (input, output, cache read/write, per-call, every tier): lossy iff `retail_c × (10000 − floor_bps) < cost_base_c × 10000`, or `retail_c = 0 < cost_base_c`. Route is lossy if *any* component is lossy.
   - **Config time**: admin route create/update returns `409 margin_inversion` (with per-component report) unless `allow_lossy_failover = true`, which writes an audit log.
   - **Runtime**: `internal/api` composes an `internal/pricing` evaluator into the existing `router.MarginEvaluator` hook (L2 stays free of L3 imports). Blocked routes are skipped; allowed-lossy routes run only after all safe routes fail (M1 ordering already enforces this).
2. **Subscription-first funding with wallet fallback**: `Hold` picks the earliest-expiring active subscription whose scope covers the model and whose day/week/month windows all have room (CAS on each window row in one tx); else wallet (M1 path). `Settle` on a subscription hold: actual consumes window room first → overflow charged to wallet → remainder to `user_debts` (M1 semantics).
3. **Anchored windows**: `window_start = starts_at + k × period`, `k = floor((now − starts_at) / period)`; month = 30 days. Deterministic and auditable (no sliding-log sums).
4. **Payment exactly-once**: webhook HMAC verified in constant time, `|now − ts| ≤ 300s`, `event_id` unique, amount **and** currency must equal the order (else `amount_mismatch`, no credit). Credit uses `AdjustUserBalance(..., idempotency_key = "payment:<order_id>")` so debt auto-repays first; plan orders grant `user_subscriptions` in the same tx.
5. **Redemption**: uniform `400 invalid_redeem_code` for unknown/used/revoked/expired (no enumeration oracle); 10 attempts/min/user; 80-bit codes `RMX-XXXX-XXXX-XXXX-XXXX` (Crockford base32), stored as SHA-256.
6. **FX & pricing sync never auto-apply**: FX sync every 6h (ECB Frankfurter → open.er-api fallback, via `egress`); stale > 48h keeps last good rate + admin alert; `usd_live` with no FX ever ⇒ `cost_unknown`. Pricing sync = preview → admin apply only; blocks non-positive prices, **≥ 5× jump**, and **> 5% in/out ratio divergence** for ratio-derived sources; locked routes skipped; every apply audited.
7. **White-label JSON firewall**: `/api/v1/public/*` and `/api/v1/portal/*` responses must never contain keys matching `provider|upstream|cost|route|proxy|margin` — enforced by a Go test that walks every portal/public handler's JSON output, plus the existing bundle leak scan.

## 4. HTTP Contracts (new in M2)

- **Public** (no auth): `GET /api/v1/public/models` (retail catalog only), `GET /api/v1/public/plans`.
- **Portal** (user session + CSRF): `GET /api/v1/portal/overview` (balance/held/debt + subscriptions with window usage), `GET|POST|DELETE /api/v1/portal/keys`, `GET /api/v1/portal/usage?days=`, `POST /api/v1/portal/redeem`, `POST|GET /api/v1/portal/orders` (returns `checkout_url`).
- **Admin**: `GET|POST|PUT /api/v1/admin/plans`, `POST /api/v1/admin/users/{id}/subscriptions`, `POST|GET /api/v1/admin/redeem-batches` (+ `/{id}/revoke`), `GET|PUT /api/v1/admin/settings`, `POST /api/v1/admin/fx/sync`, `GET /api/v1/admin/models/{id}/margin`, `POST /api/v1/admin/providers/{id}/pricing-sync/{preview|apply}`, `GET /api/v1/admin/analytics/margin?days=30`, `GET /api/v1/admin/audit-logs`.
- **Webhook**: `POST /api/v1/payments/paymux/webhook` — headers `X-Paymux-Event-Id`, `X-Paymux-Timestamp`, `X-Paymux-Signature: v1=<hex(HMAC-SHA256(secret, ts + "." + raw_body))>`.
- **`paymux` V1 wire contract** (implemented in the private repo, separate session): RelayMux → `POST {paymux}/v1/checkouts` (same HMAC scheme) `{order_id, amount_micro, currency, subject, return_url}` → `{checkout_url, provider_ref}`; paymux → RelayMux webhook `{event_id, order_id, status: paid|failed, amount_micro, currency, provider_ref, paid_at}`.
- **New errors**: `409 margin_inversion`, `400 content_blocked`, `400 invalid_redeem_code`, `429 redeem_rate_limited`, `401 webhook_signature_invalid`, `409 order_amount_mismatch`.

## 5. Guardrails Hook (Mod 6, interface only)

`internal/guardrails` (L4): `Hook{ Pre(ctx, CanonicalRequest) Verdict; Post(ctx, CanonicalResponse) Verdict }`, modes `off` (default) / `shadow` (log only) / `enforce`, failure policy `fail_open` / `fail_closed`. M2 wires Pre for all requests and Post for non-streaming only; ships a `noop` hook + test fake. Keyword/external engines and streaming post-checks are M3.

## 6. Explicit M2 Non-Goals

No concrete payment SDK in this repo; no multimodal async/Goja/`adapter-cli`; no moderation engine; no streaming post-moderation; no New API migrator; no Sub2API pricing protocols; no reseller/sub-tenant billing; no automatic (unattended) pricing-sync apply.

## 7. Golden Tests & Atomic Tasks

**Required tests**: cost_spec v1 parse/validate fuzz (rejects negatives/unknown modes); FX bounds + stale fallback; margin guard table test (per component/tier, floor bps, `fixed_monthly`, `cost_unknown`); config-time `409` + audited lossy override; runtime skip of blocked routes; Golden `newapi_pricing_*.json` fixtures (ratio math, missing group ratio, 5× jump, divergence); subscription window CAS race (50 goroutines vs quota) + overflow-to-wallet-to-debt; redeem CAS race (20 goroutines, 1 winner) + uniform error; webhook bad signature / stale ts / replay / amount mismatch; white-label JSON key firewall; Playwright 3 viewports on live data for docs catalog, portal overview, admin models/routes, admin margin analytics.

1. **M2-1 · Schema `0003`, settings, audit log, FX sync** (`Mod 0` + `Mod 3`).
2. **M2-2 · `internal/pricing`**: cost_spec v1, base-currency convergence, margin guard; wire config-time `409`, runtime evaluator, `usage_records.cost_micro`.
3. **M2-3 · `internal/pricingsync`**: egress-guarded fetch, New API public parser, diff guards, preview/apply API.
4. **M2-4 · Subscriptions + wallet fallback + redemption codes** (`internal/subscription`, ledger funding sources).
5. **M2-5 · `internal/payment` + `paymux` webhook/orders + `internal/guardrails` hook**.
6. **M2-6 · Live console**: public/portal APIs, 4 flagship views on real data, JSON firewall test, Playwright + white-label scans.

## 8. Decisions Needed Before Coding

| # | Question | Recommended |
| :---: | :--- | :--- |
| D1 | Credits denomination | **1 credit = 1 base-currency unit** (drops Wanflux's dual `credits_per_usd`/`credits_per_cny` anchor that drifted). |
| D2 | Rolling windows | **Anchored to subscription start** (deterministic) vs. true sliding 24h/7d/30d (needs event-log sums). |
| D3 | Routes with `cost_unknown` (all M1 routes today) | **Allow + admin alert** (no M1 breakage) vs. fail-closed. |
| D4 | Default `margin_floor_bps` | **`0`** (block true inversion only; operators raise per need). |
| D5 | Admin TOTP 2FA (deferred from M1) | **Include in M2-6** for admin accounts vs. defer to M3. |
