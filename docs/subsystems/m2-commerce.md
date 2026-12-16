# M2 Hard Specification · Commerce, Margin Guard, Live White-Label Console + `paymux` V1 Contract

**Status:** Approved on 2026-12-16. Implementation in progress.

**Target Modules:** `Mod 0` (`ops` audit log, FX store), `Mod 2` (`pricingsync`), `Mod 3` (`pricing`, `subscription`, `payment`, `ledger` funding sources), `Mod 6` (`guardrails` hook only), `Mod 7` (public/portal/admin APIs + 4 flagship views)

**Prerequisite:** M1 (`8853b47`) and follow-up fixes (`05630ce`, `897d611`).

**Clean-Room Note:** Wanflux `llm-cost`, `fx-sync`, `llm-pricing-sync`, `provider-pricing-sync`, and redeem-code flows were read for first-party lessons only. Third-party pricing formats (e.g. New API public `/api/pricing` ratios) are parsed from public docs into behavior specs + Golden fixtures; zero third-party source is copied.

---

## 1. Approved decisions

**Entry check passed in `897d611`.** A reported zero is a value. Track presence per field across JSON and SSE, merge by protocol and estimate only missing usage. Never add ordinary input for tokens already accounted as cache writes. Record estimates separately. Lock both cases in protocol and HTTP tests that assert the wallet debit, usage record and released hold.

| Decision | M2 behavior |
| --- | --- |
| D1 · Denomination | One base currency per ledger (CNY or USD), fixed once ledger entries exist. 1 credit = 1 base unit = 1,000,000 `int64` micro-units. Confirm the denomination of existing balances without rewriting them. |
| D2 · Funding | Pay as you go or one active monthly plan. Independent 5-hour and 7-day limits anchored to the subscription start. Wallet overage requires opt-in. |
| D3 · Unknown cost | Allow existing M1 routes with an admin warning and unknown margin. Require verified costs for new routes. Never replace valid costs with incomplete imports. |
| D4 · Margin | Start at 0 basis points. Any explicit loss exception requires an audited `allow_lossy_failover`. |
| D5 · Admin access | Include admin TOTP in M2-6. |

The commerce descriptions in [Architecture](../ARCHITECTURE.md) and [Roadmap](../ROADMAP.md) reflect these windows and the separate procurement settings below. M2 covers media metering contracts. M3 supplies actual asynchronous media usage.

### Price books and cost

- Keep retail on `models` and procurement on `model_routes.cost_spec_json`. Normalize M1 per-token and per-call prices into the same evaluator. Publish immutable, versioned prices with a revision check. Admin simulation, pre-hold, settlement and margin checks share the evaluator.
- A price book adds compatible line items. Each selects one rate by model specification, request options and tier. Token, count and duration templates define meter, quote basis, unit price, minimum, cap, step and rounding scope. Validate gaps, overlaps and unavailable fields. Distinguish explicit free service from missing prices. Use full context for thresholds and disjoint usage for charges, including cached reads, separate cache-write lifetimes, reasoning, modalities and tool calls. Select whole-request or incremental tiers explicitly.
- Record each contract's currency (USD/CNY), basis (money or supplier points with a contractual conversion), purchase type (metered or fixed monthly) and FX policy (same currency, synced or fixed). Provider defaults are copied into route revisions. Keep supplier points independent of customer credits. Account for fixed fees once per contract period and report 30-day ROI.
- Store `rate_ppm` as CNY per USD × 1,000,000. USD to CNY multiplies by `rate_ppm / 1,000,000`, reverse uses the reciprocal, same currency skips FX. Use checked integer arithmetic and the contract's rounding boundaries. Avoid intermediate micro-unit rounding before conversion. Lock retail on admission and procurement price, original currency, FX source and rate per dispatch. Retain original and converted amounts for reconciliation.

## 2. Dual-engine migrations (`0003`, `0004`)

| Table / Change | Key Columns (`*_micro` = int64) | Invariant |
| :--- | :--- | :--- |
| `settings` | `key PK`, `value_json`, `revision`, `updated_by`, `updated_at` | `base_currency`, `margin_floor_bps` (def `0`), `fx_bounds`, `guardrails`, `paymux` (secret encrypted via store vault). |
| `fx_rates` | `id`, `pair` (`USD/CNY`), `rate_ppm`, `source`, `quoted_at`, `fetched_at` | Append-only; out-of-bounds (`CNY ∈ [4.0, 10.0]`) never written. |
| `admin_audit_logs` | `id`, `actor_user_id`, `action`, `target`, `detail_json`, `ip`, `created_at` | Every lossy override, pricing apply, balance adjust, settings change. |
| `subscription_plans` | `id`, `revision`, `name`, `price_micro`, `duration_days`, `quota_5h_micro`, `quota_7d_micro`, `model_scope_json`, `enabled`, `sort_order` | Separate from `access_tiers`. Limits are positive or NULL (disabled). Require at least one. |
| `user_subscriptions` | `id`, `user_id`, `plan_id`, `plan_revision`, `status`, `starts_at`, `expires_at`, `source`, `source_ref`, `wallet_opt_in` | One active plan per user. Use the revision locked at order or code creation. Wallet opt-in defaults off. |
| `subscription_window_usage` | `id`, `user_subscription_id`, `window_kind` (`5h` or `7d`), `window_start`, `used_micro`, `held_micro` | Unique (subscription, kind, start). Update enabled windows in one transaction. |
| `redeem_batches` / `redeem_codes` | batch: `kind` (`wallet/plan`), `amount_micro`, `plan_id`, `plan_revision`, `code_count`, `code_expires_at`; code: `code_hash UNIQUE`, `code_hint`, `status`, `redeemed_by/at` | Plaintext shown once at creation (CSV); CAS `unused → redeemed`. |
| `payment_orders` | `id`, `user_id`, `kind` (`topup/plan`), `plan_id`, `plan_revision`, `amount_micro`, `currency`, `status` (`pending/paid/failed/expired/amount_mismatch`), `provider_ref`, `checkout_url`, `paid_at` | CAS `pending → paid` exactly once. |
| `payment_webhook_events` | `event_id PK`, `order_id`, `payload_sha256`, `received_at` | Replays are 200 no-ops. |
| `ALTER holds` | `funding_source`, `retail_revision`, retail snapshot, original subscription and window IDs, `pending_usage_json` | Freeze terms before dispatch. Migration `0004` persists replayable settlement evidence. |
| `ALTER usage_records` | `funding_source`, retail line items, usage provenance, wallet debit, debt, allowance used | One customer settlement per request. |
| `supplier_attempts` | Request, attempt, route, price revision, original amount and currency, FX snapshot, `cost_micro`, reconciliation status | Unknown cost stays distinct from zero. |
| `ALTER api_keys` | Optional budget, held and spent micro-units | Cap spending across sources without creating another wallet. |
| `ALTER providers` | `+ pricing_sync_json` | Sync config + last drift snapshot. |

## 3. Core invariants

1. **Margin.** Compare like units per component and tier using checked integer products. Block when `retail × (10000 − floor_bps) < cost_base × 10000`. For different meters compare total amounts for each permitted specification using a reliable cost bound. Restrict unbounded combinations or mark them for review. Return `409 margin_inversion` at publication. At dispatch `internal/api` injects the L3 evaluator into `router.MarginEvaluator`. Skip blocked routes, exhaust safe candidates before audited exceptions.
2. **Funding.** Check model access independently of plan scope. Reserve one request against one source. For a plan, reserve every enabled window atomically where `used + held + reservation <= limit`. Anchor each window at `starts_at + floor((now − starts_at) / period) × period`. The smallest remaining allowance wins. A request counts against all enabled limits but is billed once. Plan usage measures allowance, and only actual plan sales count as subscription revenue.
3. **Overage.** If a subscriber's plan cannot cover a request, disclose whole-request wallet billing before dispatch and require prior authorization. Otherwise cap the request within the available budget or reject with the limiting window and reset time. No silent wallet debit, split charge or user debt for plan-funded work. Wallet-funded calls retain M1 debt handling. Apply optional key caps across both sources as budget constraints.
4. **Settlement.** Pin the price, source and original windows through reset, expiry, retry, refund and renewal. Commit ledger, allowance, key spend and final usage atomically with CAS and idempotency. Persist failures for recovery. A retry may incur additional supplier costs but never duplicate customer charges.
5. **Payment exactly-once**: webhook HMAC verified in constant time, `|now − ts| ≤ 300s`, `event_id` unique, amount **and** currency must equal the order (else `amount_mismatch`, no credit). Credit uses `AdjustUserBalance(..., idempotency_key = "payment:<order_id>")` so debt auto-repays first; plan orders grant `user_subscriptions` in the same tx.
6. **Redemption**: uniform `400 invalid_redeem_code` for unknown/used/revoked/expired (no enumeration oracle); 10 attempts/min/user; 80-bit codes `RMX-XXXX-XXXX-XXXX-XXXX` (Crockford base32), stored as SHA-256.
7. **FX and price imports.** Enable `sync_fx` to poll every 6h via `egress` (Frankfurter, then open.er-api). Flag the last valid rate after 48h. Missing FX means unknown cost. For public New API `/api/pricing` and `/api/ratio_config`, preview validated rules only. Never evaluate remote expressions. Flag missing contract terms or unsupported rules. Skip locked routes, reject non-positive import prices, ≥5× jumps and >5% in/out ratio divergence. Require admin confirmation, matching revision and audit logs for price changes.
8. **White-label JSON firewall**: `/api/v1/public/*` and `/api/v1/portal/*` responses must never contain keys matching `provider|upstream|cost|route|proxy|margin` — enforced by a Go test that walks every portal/public handler's JSON output, plus the existing bundle leak scan.

## 4. HTTP Contracts (new in M2)

- **Public** (no auth): `GET /api/v1/public/models` (retail catalog only), `GET /api/v1/public/plans`.
- **Portal** (user session + CSRF): `GET /api/v1/portal/overview` (balance/held/debt + subscriptions with window usage), `PUT /api/v1/portal/subscription/wallet-opt-in`, `GET|POST|PUT|DELETE /api/v1/portal/keys`, `GET /api/v1/portal/usage?days=`, `POST /api/v1/portal/redeem`, `POST|GET /api/v1/portal/orders` (returns `checkout_url`).
- **Admin**: `GET|POST|PUT /api/v1/admin/plans`, `POST /api/v1/admin/users/{id}/subscriptions`, `POST|GET /api/v1/admin/redeem-batches` (+ `/{id}/revoke`), `GET|PUT /api/v1/admin/settings`, `POST /api/v1/admin/fx/sync`, `POST /api/v1/admin/models/{id}/simulate`, `GET /api/v1/admin/models/{id}/margin`, `POST /api/v1/admin/providers/{id}/pricing-sync/{preview|apply}`, `GET /api/v1/admin/analytics/margin?days=30`, `GET /api/v1/admin/audit-logs`.
- **Webhook**: `POST /api/v1/payments/paymux/webhook` — headers `X-Paymux-Event-Id`, `X-Paymux-Timestamp`, `X-Paymux-Signature: v1=<hex(HMAC-SHA256(secret, ts + "." + raw_body))>`.
- **`paymux` V1 wire contract** (implemented in the private repo, separate session): RelayMux → `POST {paymux}/v1/checkouts` (same HMAC scheme) `{order_id, amount_micro, currency, subject, return_url}` → `{checkout_url, provider_ref}`; paymux → RelayMux webhook `{event_id, order_id, status: paid|failed, amount_micro, currency, provider_ref, paid_at}`.
- **New errors**: `409 margin_inversion`, `400 content_blocked`, `400 invalid_redeem_code`, `429 redeem_rate_limited`, `401 webhook_signature_invalid`, `409 order_amount_mismatch`.

## 5. Guardrails Hook (Mod 6, interface only)

`internal/guardrails` (L4): `Hook{ Pre(ctx, CanonicalRequest) Verdict; Post(ctx, CanonicalResponse) Verdict }`, modes `off` (default) / `shadow` (log only) / `enforce`, failure policy `fail_open` / `fail_closed`. M2 wires Pre for all requests and Post for non-streaming only; ships a `noop` hook + test fake. Keyword/external engines and streaming post-checks are M3.

## 6. Explicit M2 Non-Goals

No concrete payment SDK in this repo; no multimodal async/Goja/`adapter-cli`; no moderation engine; no streaming post-moderation; no New API migrator; no Sub2API pricing protocols; no reseller/sub-tenant billing; no automatic (unattended) pricing-sync apply.

## 7. Acceptance tests and implementation order

- **Usage and pricing.** For 5,000 cache writes, zero ordinary input and 20 output tokens at 2 micro per write and 1 per ordinary token, debit 10,020 micro. Explicit zero debits zero. Cover missing usage, partial streams and cache-only reads. At 210k input including 190k cached, cross a 200k threshold with only 20k ordinary input. Assert preview and settled item totals agree for identical usage.
- **Procurement.** Fuzz invalid price specs. Test both FX directions, same currency, point conversions, small-amount rounding, stale rates, unknown costs, monthly fees, edit conflicts and immutable snapshots. At 7.20 CNY/USD and USD 0.10/s against CNY 5 per call, allow 5s and block 8s. Verify config-time 409, audited override and runtime routing. Use original New API fixtures for missing multipliers, unsupported rules, 5× jumps and divergence.
- **Funding.** Race 50 reservations against both limits and the key cap. Test reset, cross-window settlement, opt-in, rollback on failed usage insert and idempotent replay. Race 20 redemptions for one success. Verify webhook signatures, timestamps, replays, amount and currency mismatch. Exercise both SQL engines and run the white-label response scan and three-viewport Playwright tests on live data.

1. [x] **M2-1 · Schema `0003`, settings, audit log, FX sync** (`fc7bcc6`). Settlement recovery uses `0004` (`58dd2be`).
2. [x] **M2-2 · `internal/pricing`** (`c11c6c1`, `949b767`) — shared simulation, request-based specification matching, cost conversion, margin guard at publication and dispatch, atomic settlement, per-attempt reconciliation, and 30-day margin/monthly-ROI analytics (`GET /api/v1/admin/analytics/margin`).
3. [x] **M2-3 · `internal/pricingsync`** (`d434f96`) — egress-guarded fetch, clean-room New API `/api/pricing` & `/api/ratio_config` parser, `5×` jump & `>5%` dual-multiplier divergence guards, locked-route skip, audited preview/apply API.
4. [x] **M2-4 · Subscriptions, wallet opt-in, API key budgets and redemption codes** (`4cccb0e`, `9e20ac8`) — `internal/subscription`, anchored 5h/7d dual-window atomic Hold/Settle/Release, explicit wallet opt-in overage fallback, cross-source API key spending caps, 80-bit Crockford base32 codes & rate-limited redemption.
5. [x] **M2-5 · `internal/payment` + `paymux` webhook/orders + `internal/guardrails` hook** (`76fe057`) — encrypted `paymux` settings, egress-guarded HMAC checkout adapter, constant-time idempotent webhook with 300s skew & amount/currency verification, L4 Pre/Post guardrails hook (`off`/`shadow`/`enforce`, `fail_open`/`fail_closed`).
6. [x] **M2-6 · Live console and admin TOTP** — pure-Go RFC 6238 admin TOTP 2FA, white-label Public/Portal APIs + recursive JSON firewall test, live React 19 three-surface console (`docs`/`portal`/`admin` with zero mock fixtures), and live 3-viewport Playwright verification. *(Companion private repo `paymux` V1 remains independent.)*
