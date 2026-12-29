# Headless Delivery & Entitlements Control Plane

**Status:** Approved for implementation (zero SQL migrations, zero new top-level packages)  
**Baseline:** `main@50d90e7`  
**Layers:** `L0 (domain, store)` ← `L1 (auth)` ← `L3 (subscription)` ← `L5 (api, cmd/server)`

---

## 1. Purpose & Architectural Boundaries

Enable external white-label storefronts, desktop/browser clients, and B2B distribution channels running alongside a private/loopback `RelayMux` instance to complete the full commercial delivery lifecycle—redemption, atomic zero-ghost-user provisioning, batch key pre-provisioning, key-status-independent entitlement inspection, single-code revocation, and least-privilege storefront token isolation—without coupling `RelayMux` to any downstream vertical product.

**Explicit Non-Goals (Permanent):**
- No downstream industry heuristics, payload rules, IP-region classifiers, or manual review workflows.
- No downstream brand key prefixes, external order tables, or e-commerce channel attributes (`source_ref` remains the generic idempotency key).
- No SQL schema migrations (`users`, `user_tier_overrides`, `api_keys`, `redeem_batches`, `redeem_codes`, `user_subscriptions`, `admin_audit_logs` are reused as-is across SQLite and PostgreSQL).

---

## 2. API Contracts

### 2.1 Admin Headless Redemption (`REQ-1`)
- **`POST /api/v1/admin/users/{id}/redeem`** (`requireStorefront`, supports Admin session+CSRF, `RELAYMUX_ADMIN_API_TOKEN`, and `RELAYMUX_STOREFRONT_API_TOKEN` for non-admin target users).
- Strict JSON body: `{"code": "RMX-XXXX-XXXX-XXXX-XXXX"}`.
- Behavior:
  - Verifies target user exists **before** mutating `redeem_codes` (`404 not_found` when missing, preventing FK violations).
  - Reuses the atomic single-use CAS redemption transaction (`beginLedgerWrite`, M18 `ledger_generation`/`migrated_redemptions` check, expiry check) without browser-user 10/min rate limits.
  - Writes `admin_audit_logs` (`action = "user.redeem_code"`, recording `code_hint`, `batch_id`, `kind`, `plan_id`, `subscription_id`; never plaintext code or `code_hash`).
  - Returns `200 OK` with enhanced `domain.RedeemResult` (`Cache-Control: no-store`).

### 2.2 Atomic Redeem-and-Provision & Read-Only Inspection (`REQ-2`)
- **`POST /api/v1/admin/redeem-codes/provision`** (`requireStorefront`).
  - Strict JSON body:
    ```json
    {
      "code": "RMX-XXXX-XXXX-XXXX-XXXX",
      "email_prefix": "guest",
      "email_domain": "headless.local",
      "tier_id": "tier_standard",
      "key_name": "auto-provisioned",
      "allowed_models": ["model-a"]
    }
    ```
    Only `code` is required; omitted `allowed_models` defaults to `["*"]` (standard `whitelist_only` rules still apply).
  - Single-transaction atomicity:
    1. Lock and validate `redeem_codes` + `redeem_batches` + `ledger_generation` + expiry first (`400 invalid_redeem_code` with zero `users`/`api_keys` writes on any failure).
    2. Validate optional `tier_id` exists in `access_tiers` (`404 not_found` on miss).
    3. Create `RoleUser` account with `balance_micro = 0` and a non-loginable `locked$` password hash (`auth.LockedPasswordHash()`, constant-time rejected by `VerifyPassword`, zero PBKDF2 CPU DoS).
    4. Optional `user_tier_overrides` insert, atomic code redemption (wallet or plan), `api_keys` insert (with encrypted `key_ciphertext`), and `admin_audit_logs` (`action = "redeem_code.provision"`, never storing raw code/hash/secret).
    5. Commit and invalidate `hotAuthUser`, `hotAuthKey`, and `hotUserTierOverride`.
  - Response: `201 Created` (`Cache-Control: no-store`) with `{user, key, secret, redeem}`.
- **`POST /api/v1/admin/redeem-codes/inspect`** (`requireStorefront`).
  - Strict JSON body: `{"code": "RMX-XXXX-XXXX-XXXX-XXXX"}`.
  - Read-only inspection matching exact `RedeemCode` expiry and `ledger_generation` rules. Returns `200 OK` (`Cache-Control: no-store`) with `{valid, status, batch_id, code_hint, kind, amount_micro, plan_id, plan_name, quota_unit, quota_total, quota_5h_micro, quota_7d_micro, stacking_mode, duration_days, code_expires_at, redeemed_by_user_id, redeemed_by_email, redeemed_at}` (`status` in `unused | redeemed | revoked | expired | not_found | invalid_format | ledger_generation_mismatch`). Never returns `code_hash` or plaintext code.

### 2.3 Enhanced `domain.RedeemResult` (`REQ-3`)
- Backward-compatible `omitempty` additions on `domain.RedeemResult` (served on both `/api/v1/portal/redeem` and admin redeem/provision endpoints):
  `plan_name`, `subscription_status` (`active | scheduled`), `starts_at`, `expires_at`, `quota_unit`, `quota_total`, `quota_5h_micro`, `quota_7d_micro`, `stacking_mode`.
- Populated directly from `fulfilPlanDetailsTx` with zero extra queries; strictly white-label clean.

### 2.4 Single-Step User+Tier Creation & Batch Pre-Provisioning (`REQ-4`)
- **`POST /api/v1/admin/users`** backward-compatible extension:
  - Optional `tier_id` (validated and inserted into `user_tier_overrides` in the same DB transaction).
  - Optional `auto_generate_password` (`true` requires empty `password` and `role == "user"`, assigns `auth.LockedPasswordHash()`).
- **`POST /api/v1/admin/subscriptions/batch-provision`** (`requireStorefront`, `1 <= count <= 100`).
  - Strict JSON body: `{plan_id, tier_id?, allowed_models?, key_name?, email_prefix?, email_domain?, count, source_ref_prefix?}`.
  - Single transaction: validates enabled `plan_id` and optional `tier_id`, provisions `count` isolated `RoleUser` accounts (`LockedPasswordHash()`, `<50ms` for 100 accounts), grants `plan_id` with `source='admin'` and `source_ref="<prefix>:<0001..N>"` (duplicate `source_ref_prefix` atomically rolls back with `409 conflict` without replaying raw secrets), mints `sk-rm-...` keys, writes one summary `admin_audit_logs` entry (`action = "subscription.batch_provision"`, zero raw secrets).
  - Response: `201 Created` (`Cache-Control: no-store`) with `{plan_id, plan_name, count, items, csv}`.

### 2.5 Admin User Entitlements Snapshot (`REQ-5`)
- **`GET /api/v1/admin/users/{id}/entitlements`** (`requireStorefront`).
- Validates user existence (`404 not_found`) and returns `base_currency`, `user_id`, `user_status`, `wallet`, `active_entitlements`, `scheduled_entitlements` reusing `toEntitlementSummaryView` / `toScheduledEntitlementView` (`Cache-Control: no-store`), unaffected by disabled/revoked API keys.

### 2.6 Single-Code Revocation & Least-Privilege Storefront Token (`REQ-6`)
- **`POST /api/v1/admin/redeem-codes/revoke`** (`requireStorefront`, zero migration since `redeem_codes` PK is `code_hash`).
  - Strict JSON body: `{"code": "RMX-XXXX-XXXX-XXXX-XXXX"}`.
  - Atomically revokes an `unused` code (`status = 'revoked'`), writes `admin_audit_logs` (`action = "redeem_code.revoke"`, `code_hint` only), returns `200 OK {revoked: true, batch_id, code_hint, status: "revoked"}`. Already-revoked returns idempotent `200 OK {revoked: false, status: "revoked"}`; already-redeemed returns `409 conflict`; unknown returns `404 not_found`; malformed returns `400 invalid_redeem_code`.
- **`RELAYMUX_STOREFRONT_API_TOKEN`** (optional env var, `>= 32` bytes, must differ from `RELAYMUX_ADMIN_API_TOKEN`):
  - Authenticates as `system:storefront_token` strictly on the explicit commercial delivery route subset (`GET plans`, `GET tiers`, `POST users` with `role=user` & `balance_micro=0`, `PUT users/{id}/tier` without `bypass_rate_limits`, `GET users/{id}/entitlements`, `POST users/{id}/subscriptions`, `POST users/{id}/redeem`, `POST redeem-codes/{provision,inspect,revoke}`, `POST subscriptions/batch-provision`, `GET keys?user_id=...` required, `POST/PUT/DELETE keys` & `PUT keys/{id}/status`).
  - Object-level anti-escalation guard: rejects (`403 forbidden`) any attempt by a storefront token to create/modify/inspect `RoleAdmin` users or admin-owned keys, mint wallet balances, bypass rate limits, list all keys without `user_id`, or access any non-allowlisted admin route (`providers`, `models`, `routes`, `proxies`, `settings`, `compute`, `backups`, `audit-logs`, `reset-password`, `adjust`, `redeem-batches`, etc.).

---

## 3. Acceptance Gates

1. Zero new SQL migrations, zero new top-level `internal/*` packages, all production files `<= 600 LOC`, L0–L5 DAG green (`internal/archtest`).
2. Tests cover: zero ghost users on invalid/used/expired/revoked codes, 20-goroutine concurrent race on `provision` and `users/{id}/redeem`, enhanced `RedeemResult` across wallet/active/queue/parallel plans, disabled-key entitlement read via admin endpoint, single-code revoke & inspect (including expired & M18 ledger generation), `batch-provision` duplicate rollback & CSV integrity, `STOREFRONT` token scope & anti-escalation guards, audit log completeness with zero plaintext code/hash/secret leakage, and white-label JSON firewall.
3. Local gates: `gofmt -l .`, Linux + Windows `CGO_ENABLED=0 go vet ./...`, `go test ./...` (and `-race` where supported).
