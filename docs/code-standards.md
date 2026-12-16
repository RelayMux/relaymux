# RelayMux Permanent Engineering & Verification Standards

Rules promoted from [LESSONS.md](../LESSONS.md) and foundational architectural invariants live here. Where possible, every rule below is also enforced mechanically by CI, ESLint, Go types, or tests.

---

## 1. Go Backend Standards

- **Toolchain & Static Single Binary**: Target Go `1.27+`. Production builds must succeed with `CGO_ENABLED=0` across `linux/amd64` and `windows/amd64`.
- **Formatting & Vetting**: All `.go` files must be `gofmt`-clean. Both `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...` and `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...` must pass without warnings.
- **Concurrency & Race Safety**: Run `CGO_ENABLED=1 go test -race ./...` in Linux CI. Guard shared mutable state explicitly; never rely on implicit ordering in tests.
- **Dual-Engine SQL Discipline**:
  - Support both pure-Go SQLite (`modernc.org/sqlite`) and PostgreSQL (`pgx/v5`).
  - Keep dialect-specific DDL in `migrations/sqlite/` and `migrations/postgres/` with mirrored sequence numbers (`0001_...sql`).
  - Never interpolate untrusted input into SQL; use parameterized queries exclusively.
- **Financial & Ledger Safety (`internal/ledger/`)**:
  - Represent money/credits with exact fixed-point integer minor units (micro-units / nanos) or audited decimal math — never raw binary floats for balance mutations.
  - All balance holds, settlements, and releases must be atomic CAS transitions with idempotency keys.
  - Negative-margin routes must be surfaced and blocked by the Margin Guard before activation unless explicitly overridden with an audited policy.
- **Brand SSR Security (`internal/api/`)**:
  - Validate and sanitize tenant CSS tokens (such as `--brand-accent`) against a strict allowlist regex before injecting `<style id="brand-tokens">`.
  - Escape `<`, `>`, `&`, and `</script` sequences when serializing `window.__BRAND__` into inline `<script>` tags.
- **No Slop Comments**: Comments explain non-obvious *why* (invariants, protocol quirks, locking contracts), never narrate obvious *what*.

---

## 2. Frontend & Visual Constitution Standards

- **Three-Surface Physical Isolation**:
  - `web/src/apps/docs/`, `web/src/apps/portal/`, and `web/src/apps/admin/` are physically separated into distinct Vite chunks (`chunk-docs`, `chunk-portal`, `chunk-admin`).
  - `docs` and `portal` (plus shared `components/` and `lib/`) must **never** import from `web/src/apps/admin/`.
  - Post-build verification (`pnpm run check:whitelabel`) fails CI if any internal/supplier/cost term leaks into `docs`, `portal`, `shared`, or entry chunks.
- **Token-Only Styling**:
  - All colors in `web/src/apps/**` and `web/src/components/**` must come from Layer 2/3 semantic tokens in `web/src/styles/tokens.css`.
  - Hardcoded hex/rgb/hsl/oklch values, raw Tailwind color classes (`bg-blue-500`, `bg-black`, `bg-white`), CSS gradients, and heavy drop shadows are blocked by `web/eslint/relaymux-design-rules.mjs`.
- **Component Whitelist**:
  - Business pages (`web/src/apps/**`) must import UI primitives exclusively from `@/components/ui/*` and `@/components/shell/*`, never directly from `@radix-ui/*`.
- **Tabular Monospace Alignment**:
  - Every model ID, key prefix, endpoint, currency amount, cost, margin percentage, and latency metric must render in `JetBrains Mono` with `tabular-nums`.
- **i18n Parity**:
  - `web/src/i18n/en.ts` and `web/src/i18n/zh-CN.ts` must maintain 100% identical key sets, verified by `pnpm run check:i18n`.

---

## 3. Testing & Acceptance Discipline (Falsify Before Verify)

1. **Bug Fixes**: Always write or update a test that fails on the unpatched behavior first, then verify it passes after the fix.
2. **Isolated Test Sandboxes**: Tests must use `t.TempDir()` or in-memory SQLite and must never mutate host `$HOME` or repo-tracked files.
3. **Playwright Three-Viewport Gate**: Every UI change must pass Playwright smoke verification against the real compiled Go server across:
   - Desktop Light (`1440x900`)
   - Desktop Dark (`1440x900`)
   - Mobile (`390x844`, both themes)
   Asserting zero console/page errors, `document.documentElement.scrollWidth <= document.documentElement.clientWidth`, active SSR `window.__BRAND__` injection, and working primary controls.
4. **No Skipped Red Tests**: Never silence or skip a failing test to turn CI green; fix the root cause or open a tracked Issue.
