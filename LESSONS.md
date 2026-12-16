# LESSONS.md — Nightly Reflection & Rework Distillation Log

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
