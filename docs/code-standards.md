# RelayMux Permanent Engineering & Verification Standards

Rules promoted from [LESSONS.md](../LESSONS.md) and foundational architectural invariants live here. Every invariant below is enforced mechanically by CI, ESLint, Go tests, or types whenever feasible.

---

## 1. Architectural Structural Ratchets (Mechanically Enforced)

### 1.1 Production File Ceiling (`<= 600 LOC`)
- **Scope**: Every non-generated production source file under `internal/**`, `cmd/**`, `web/src/apps/**`, and `web/src/components/**` MUST remain `<= 600` lines.
- **Exclusions**:
  - Test files (`*_test.go`, `*.test.ts`, `*.test.tsx`, `*.spec.ts`).
  - Machine-generated files carrying a standard generated header (`Code generated ... DO NOT EDIT.`).
  - Explicit allowlist entries documented directly inside the ratchet with a concrete architectural rationale and expiry milestone.
- **Enforcement**:
  - Go and Python (including `scripts/compute`): `TestProductionFileLOCLimit` in `internal/archtest/ratchet_test.go` (executed by `go test ./...`).
  - Frontend: `web/scripts/check-loc.mjs` (`pnpm run check:loc`, executed in CI `frontend-and-e2e`).

### 1.2 Unidirectional Package DAG (`L0 ← L1 & L2 ← L3 ← L4 ← L5`)
- Internal Go packages under `internal/<pkg>` are assigned to fixed architectural layers:
  - **`L0` (`foundation`)**: `domain`, `store`, `egress`, `ops`
    - `domain` MUST NOT import any other `internal/*` package.
    - `store`, `egress`, `ops` may only import `L0` peers (and `migrations` for `store`). None of `L0` may import `L1`–`L5`.
  - **`L1` (`identity`)**: `auth`, `brand`, `ratelimit` — may import `L0` and acyclic `L1` peers only. Must NOT import `L2`–`L5`.
  - **`L2` (`catalog`)**: `catalog`, `router`, `pricingsync` — may import `L0` and acyclic `L2` peers only. Must NOT import `L1` or `L3`–`L5`.
  - **`L3` (`commerce`)**: `ledger`, `pricing`, `subscription`, `payment` — may import `L0`–`L2` and acyclic `L3` peers only. Must NOT import `L4`–`L5`.
  - **`L4` (`runtime & safety`)**: `protocol`, `multimodal`, `media`, `pluginrt`, `guardrails`, and `compute` — may import `L0`–`L3` and acyclic `L4` peers only. Must NOT import `L5`.
  - **`L5` (`composition & edge`)**: `api` (and `cmd/*`) — may import `L0`–`L4`.
  - **Test-only package**: `archtest` (contains `_test.go` architectural ratchets only; never imported by production code).
  - **Managed compute**: `internal/compute` is registered at `L4`. Admin HTTP handlers and server wiring stay at `L5`.
- **Enforcement**: `TestInternalPackageDAG` in `internal/archtest/ratchet_test.go` statically parses all non-test `.go` imports via `go/parser`, rejecting unknown top-level `internal/*` packages, upward/cross-peer violations, and import cycles.

---

## 2. Clean-Room Competitive Reference & Copyright Policy

RelayMux maintains **100% original copyright ownership** to support dual licensing (AGPL-3.0 + Section 7 & Commercial White-Label License).

- **Strictly Forbidden**:
  1. Copying, pasting, translating, or line-by-line renaming source code from any third-party GPL/AGPL project (including New API, One API, or similar gateways).
  2. Introducing GPL/AGPL Go modules or npm packages into `go.mod` or `web/package.json`.
  3. Consulting decompiled or proprietary third-party code to reconstruct implementations.
- **Explicitly Allowed**:
  1. Reading public vendor API documentation (OpenAI, Anthropic, Google Gemini, Fal, Kling, etc.) and public protocol specifications.
  2. Studying public competitor docs, issue trackers, and known ecosystem protocol quirks to write **original behavioral specifications**, **Golden SSE/JSON regression fixtures**, and **lossless migration/pricing-import contracts**.
  3. Referencing permissive MIT/Apache-2.0 architectural patterns and first-party owned production experience (such as `D:\AgyRepo\Wanflux`), then writing 100% original Go/TypeScript implementations tailored to RelayMux's architecture.

---

## 3. Go Backend Standards

### Dual-track public protocol contracts

Track A preserves the industry wire contract for Chat Completions, Responses, Messages, Gemini model actions, Embeddings, Rerank, image generation and edits, audio speech/transcriptions/translations, and video creation, status, and content. Provider profiles govern only outbound routing. Speech serves TTS exclusively and returns raw audio by default. Explicit `Accept: application/json` selects white-label URL metadata.

Track B preserves native nonstandard audio, dubbing, stem separation, and video translation through `POST /v1/audio/generations`. Reuse the six-state `GET /v1/tasks/{id}` lifecycle and white-label `/v1/media/{id}` custody with egress SSRF and allowlist checks. Settle exact micro-units using actual `duration_ms`. Reserve `/v1/audio/music` for music generation and keep vendor/task-specific paths out of the public API.

Provider `outbound_profile` controls southbound paths and streaming usage. With the default profile, a recognized API version in `base_url` is used as-is. `path_mode: "prefix"` selects `version_prefix`, `base_path` uses the complete configured base path, and `legacy` explicitly selects the original protocol default. `operation_paths` are absolute-looking suffixes relative to that API base. They cannot change the host. For Chat streaming, `auto` honors an explicit client choice and defaults to including usage, `always` requests usage, and `omit` removes `stream_options`.

`auth_config` is write-only. Omit it to keep the ciphertext or send `null` to clear it. Provider responses expose `has_auth_config`. Native cloud authentication requires its Go host binding before dispatch.

Token-priced embeddings require measured upstream usage. A response with missing usage can use a flat call price on a native Gemini entry point. The gateway leaves token quantities unverified for supplier reconciliation. An OpenAI embedding response requires measured usage because the wire contract includes token totals. [OpenAI Embeddings API](https://developers.openai.com/api/reference/resources/embeddings/methods/create), [Gemini Embeddings API](https://ai.google.dev/api/embeddings).

- **Toolchain & Static Single Binary**: Target Go `1.27+`. Production builds must succeed with `CGO_ENABLED=0` across `linux/amd64` and `windows/amd64`.
- **Formatting & Vetting**: All `.go` files must be `gofmt`-clean. Both `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...` and `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...` must pass without warnings.
- **Concurrency & Race Safety**: Run `CGO_ENABLED=1 go test -race ./...` in Linux CI. Guard shared mutable state explicitly; never rely on implicit timing in tests.
- **Dual-Engine SQL Discipline**:
  - Support both pure-Go SQLite (`modernc.org/sqlite`, WAL mode) and PostgreSQL (`pgx/v5`).
  - Keep dialect-specific DDL in `migrations/sqlite/` and `migrations/postgres/` with mirrored sequence numbers (`0001_...sql`).
  - Never interpolate untrusted input into SQL; use parameterized queries exclusively.
- **Isolated Egress Safety (`internal/egress/`)**:
  - Outbound provider HTTP/S and pricing-sync requests MUST traverse `internal/egress`.
  - Support per-provider `HTTP`/`HTTPS`/`SOCKS5h` (remote DNS), **Fail-Closed** when a configured proxy is invalid or unreachable, post-DNS SSRF blocking of private/loopback/link-local/metadata IPs, and strict credential redaction in logs and errors.
- **Financial & Ledger Safety (`internal/ledger/`)**:
  - Represent every balance, hold, charge, cost, and debt using exact **`int64` fixed-point micro-units** — never raw binary floats for ledger mutations.
  - All balance holds, settlements, and releases must be atomic CAS transitions with idempotency keys, backed by `user_debts` for post-stream overdraft reconciliation.
  - Negative-margin routes must be surfaced and blocked by the Margin Guard before activation unless explicitly exempted via audited `allow_lossy_failover`.
- **Managed Compute & Deployment Runner Safety (`internal/compute/`, M8)**:
  - Keep GPU workloads on target platforms (including local GPUs) outside the gateway request process; deployment jobs/state/credentials stay separate from customer inference task queues/Poller, billing meters, and human-maintained catalog configuration.
  - Deployment credentials/platform connections are operator-only, encrypted at rest, audited, and isolated from customer/provider inference call credentials; never expose deployment credentials or orchestration logs to customers/public/portal responses.
  - Go-side outbound health probes, inference, and media custody reuse `internal/egress` with Fail-Closed behavior and no silent downgrade. Any isolated subprocess Runner has its own transport and must enforce an independent bound restricted/Fail-Closed proxy and network policy; acceptance proves a bad or missing proxy sends zero direct bytes. Local GPU private-network access only via explicitly administrator-authorized deployment targets; never weaken global SSRF defaults.
  - Isolated Runners are versioned trusted artifacts executing only explicit allowlisted operations/contracts — never arbitrary operator-supplied Python/shell/commands. Disabling optional compute features requires no Runner or deployment credentials. No runtime dependency on Wanflux, shared-file plaintext credentials/state keys, account impersonation, or Sub2API.
  - Explicit publication into unified `providers`/`models`/`model_routes` reuses existing price/access/margin validation (shared policy; no `compute`→`api` reverse import) and never auto-sells on remote deploy success; failed publication leaves models unpublished.
  - Drain/offline must coordinate with new task admission through a shared transactional fence (route selection and admission must share the fence, not rely on a zero active-task count) and retain old provider credentials for polling old tasks until bounded drain completes. Cancellation promises only existing gateway task semantics and never claims remote GPU work is guaranteed stopped.
- **Brand SSR Security (`internal/api/`, `internal/brand/`)**:
  - Validate and sanitize tenant CSS tokens (such as `--brand-accent`) against a strict allowlist regex before injecting `<style id="brand-tokens">`.
  - Escape `<`, `>`, `&`, and `</script` sequences when serializing `window.__BRAND__` into inline `<script>` tags.
- **No Slop Comments**: Comments explain non-obvious *why* (invariants, protocol quirks, locking contracts), never narrate obvious *what*.

---

## 4. Frontend & Visual Constitution Standards

- **Three-Surface Physical Isolation**:
  - `web/src/apps/docs/`, `web/src/apps/portal/`, and `web/src/apps/admin/` are physically separated into distinct Vite chunks (`chunk-docs`, `chunk-portal`, `chunk-admin`).
  - `docs` and `portal` (plus shared `components/` and `lib/`) must **never** import from `web/src/apps/admin/`.
  - Post-build verification (`pnpm run check:whitelabel`) fails CI if any internal/supplier/cost term leaks into `docs`, `portal`, `shared`, or entry chunks.
- **Token-Only Styling**:
  - Use the upstream Arco Design primitive, semantic, and component tokens. Shared layout utilities may reference those variables without redefining them. Business pages use component variants and layout classes without overriding Arco internals.
  - Hardcoded hex/rgb/hsl/oklch values, raw Tailwind color classes (`bg-blue-500`, `bg-black`, `bg-white`), CSS gradients, and heavy drop shadows are blocked by `web/eslint/relaymux-design-rules.mjs`.
- **Component Whitelist**:
  - Business pages (`web/src/apps/**`) use shared UI primitives from `@/components/ui` and `@/components/shell`. Import Arco only inside `web/src/components/ui`; Radix is not part of the frontend stack.
- **Tabular Monospace Alignment**:
  - Every model ID, key prefix, endpoint, currency amount, cost, margin percentage, and latency metric must render in `JetBrains Mono` with `tabular-nums`.
- **i18n Parity**:
  - `web/src/i18n/en.ts` and `web/src/i18n/zh-CN.ts` (plus admin i18n dictionaries) must maintain 100% identical key sets, verified by `pnpm run check:i18n`.

---

## 5. Testing & Acceptance Discipline (Falsify Before Verify)

1. **Bug Fixes**: Always write or update a test that fails on the unpatched behavior first, then verify it passes after the fix.
2. **Isolated Test Sandboxes**: Tests must use `t.TempDir()` or in-memory SQLite and must never mutate host `$HOME` or repo-tracked files.
3. **Playwright Three-Viewport Gate**: Every UI change must pass Playwright smoke verification against the real compiled Go server across:
   - Desktop Light (`1440x900`)
   - Desktop Dark (`1440x900`)
   - Mobile (`390x844`, both themes)
   Asserting zero console/page errors, `document.documentElement.scrollWidth <= document.documentElement.clientWidth`, active SSR `window.__BRAND__` injection, and working primary controls.
4. **No Skipped Red Tests**: Never silence or skip a failing test to turn CI green; fix the root cause or open a tracked Issue.
