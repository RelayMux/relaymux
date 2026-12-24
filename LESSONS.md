# LESSONS.md — Nightly Reflection & Rework Distillation Log

<!-- reviewed-through: d02f78f (2026-12-16) -->

This file records rework causes, subtle regressions, and verification gaps discovered during development and review.

## Promotion Rule (Magpie Loop)

1. Whenever a merged commit causes rework, a CI failure, or a production defect, append a dated entry below containing: **Symptom**, **Root Cause**, **Structural Fix**, and **Occurrences**.
2. **3-Day Promotion Rule**: If the same class of mistake recurs across 3 distinct days, promote it out of `LESSONS.md` into a permanent rule in [docs/code-standards.md](docs/code-standards.md) AND encode it as an automated check (ESLint rule, Go test, type constraint, or CI script).
3. Keep entries concrete, empirical, and brief. Do not duplicate prose already enforced by tooling.

---

## Active Log

### 2026-12-16 — M0 Baseline Seeds

- **CGO_ENABLED=0 vs `go test -race` in CI**
  - **Symptom**: Setting `CGO_ENABLED=0` globally in CI workflows silently breaks `go test -race` on Linux runners because the Go race detector requires CGO.
  - **Root Cause**: Confusing the release-binary build environment (`CGO_ENABLED=0`) with the race-test environment (`CGO_ENABLED=1`).
  - **Structural Fix**: Explicitly scope `CGO_ENABLED=1` to the race test job/step and `CGO_ENABLED=0` to cross-platform `go vet` and release binary builds in `.github/workflows/test.yml`.
  - **Occurrences**: 1

- **Single-binary `go:embed` vs clean git working tree**
  - **Symptom**: `//go:embed dist` fails on fresh clones before Vite builds `web/dist`, whereas tracking generated `web/dist/index.html` dirties `git status` on every build.
  - **Root Cause**: Go ignores dotfiles under `//go:embed dist` unless `all:` is specified, and Vite's `emptyOutDir: true` removes placeholder files.
  - **Structural Fix**: Track only `web/dist/.gitkeep`, embed via `//go:embed all:dist` in `web/embed.go`, recreate `.gitkeep` in Vite's `closeBundle` hook, and serve a safe built-in fallback HTML shell if `index.html` is absent during backend-only `go test`.
  - **Occurrences**: 1

- **Docs catalog horizontal overflow on narrow columns**
  - **Symptom**: Fixed-width capability columns clip horizontally inside split-pane desktop layouts and overflow `390px` mobile viewports.
  - **Root Cause**: Unwrapped inline badge/text strings inside non-wrapping table cells without responsive wrapping or scroll containers.
  - **Structural Fix**: Wrap table cells cleanly, place wide operational tables inside horizontal scroll wrappers, and assert `document.documentElement.scrollWidth <= document.documentElement.clientWidth` across Desktop Light, Desktop Dark, and Mobile (`390x844`) in Playwright CI.
  - **Occurrences**: 1

### 2026-12-16 — M1 Post-Merge Self-Review (`8853b47`)

- **Usage fallback billed the JSON envelope**
  - **Symptom**: A same-protocol non-streaming response lacking `usage` billed `2336` output tokens for the content `"ok"`.
  - **Root Cause**: `FinalizeUsage` fallback was fed `string(rawResp)` instead of decoded assistant content.
  - **Structural Fix**: Decode via `protocol.DecodeResponse` and bill only `emittedContent` (text/tool args vs. thinking); locked by `TestMissingUsageNonStreamBillsContentNotEnvelope`.
  - **Occurrences**: 1

- **Upstream 4xx bodies passed through verbatim**
  - **Symptom**: Upstream model id, provider host, and an echoed provider key reached white-label customers.
  - **Root Cause**: The `StatusClientError` branch copied the raw upstream payload to the client.
  - **Structural Fix**: Re-envelope as `upstream_invalid_request` with `sanitizeUpstreamError` (model restore, host replace, credential scrub, 500-char cap); locked by `TestUpstreamClientErrorIsReEnvelopedWithoutLeaks`.
  - **Occurrences**: 1

- **Reported zero usage was overwritten by an estimate**
  - **Symptom**: With 5,000 cache-write tokens and zero ordinary input, a test wallet paid 15,020 micro instead of 10,020. A fully reported zero debited 5,000 micro.
  - **Root Cause**: One flag described the entire usage block. Sparse frames lost zero values and fallback counted cached input again.
  - **Structural Fix**: Merge fields by presence, normalize cumulative totals and estimate only missing counters. `TestMessagesReportedZeroSettlement` checks both the wallet and usage record.
  - **Occurrences**: 1

### 2026-12-24 — Graceful shutdown test

- **Symptom**: The post-merge Linux race job for `4a65b7d` hit the five-second shutdown deadline after its health probe. The PR job passed on the same source tree.
- **Root cause investigation**: The fixture closed the response without consuming its body and left connection reuse to the transport. Its separate active-request check inferred shutdown entry from a 100 ms delay. The runner log did not record socket state, and 24 isolated Linux race runs on the original tree passed.
- **Structural fix**: Drain the probe to EOF and close idle connections before cancelling. Observe the listener exiting before releasing the blocked handler. Keep the five-second shutdown limit and verify the full in-flight response.
- **Occurrences**: One post-merge failure in [CI run 51568578166](https://github.com/RelayMux/relaymux/actions/runs/51568578166/attempts/1).

### 2026-12-24 — Package timeout in Linux race CI

- **Symptom**: The race run on the release commit timed out at 600 seconds in `internal/api`. The active test had run for four seconds.
- **Root cause**: The workflow inherited the ten-minute Go package timeout. Successful runs of the expanded API suite took 468–470 seconds, leaving little margin for a slower runner.
- **Structural fix**: Set the Linux race package timeout to the same 20 minutes used in M18 acceptance. Keep the service and individual test deadlines.
- **Occurrences**: One [timed-out run](https://github.com/RelayMux/relaymux/actions/runs/51568578166/attempts/2).

### 2026-12-24 — Compute gateway dashboard upgrades

- **Symptom**. A v0.1.3 Compute gateway offered a Compose command for the base image.
- **Cause**. Both the command and the helper selected the release tag without preserving the deployed image variant.
- **Fix**. Inspect Docker image defaults at swap time, verify the pulled variant, and persist the healthy image for Compose. The Compute dashboard requires a helper that advertises this capability.
- **Occurrences**. One production installation. A local v0.1.3 Compute gateway reached v0.2.0 through its authenticated Admin API and retained Modal after Compose recreation.
- A real Docker run also exposed a health-check race. Docker can return from exec start while the probe is running. Poll that same exec ID until the exit code is final before deciding whether to roll back.
