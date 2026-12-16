# RelayMux Agent Sandbox Harness

Scripts in this directory warm up and resume isolated maintainer/agent sandboxes without touching host user credentials. `AGENTS.md` is the single universal entry index for every agent (there is no `CLAUDE.md`).

- `setup`: idempotent warmup for Go + Node/pnpm + Playwright. Validates `go`, `node`, and `pnpm` exist, prints versions, runs `go mod download`, installs frontend dependencies with `pnpm install --frozen-lockfile`, and installs Playwright `chromium` and `webkit`. Set `RELAYMUX_SKIP_PLAYWRIGHT_INSTALL=1` to skip browser downloads.
- `setup.sh`: thin compatibility alias that `exec`s `setup` with the same arguments.
- `resume`: idempotent session resume. Prints the git branch/HEAD/dirty count and the `LESSONS.md` `reviewed-through` cursor, verifies toolchains (`go`, `node`, `pnpm`, optional `docker`), hydrates `web/node_modules` only when missing, and runs fast sanity checks (`go test -count=1 ./internal/archtest/...` plus `pnpm run check:loc` and `pnpm run check:i18n`). Set `RELAYMUX_RESUME_QUICK=1` to skip the sanity checks.

## Usage

```bash
.agents/setup            # first-time sandbox warmup
.agents/setup.sh         # compatible alias of setup
.agents/resume           # per-session context + fast checks
```

Both scripts are POSIX-friendly Bash with LF line endings. GitHub Actions runs deterministic checks only and never calls an LLM; coding and review agents run on the maintainer's own local or VPS host using their own configured models (optionally routed through a deployed RelayMux gateway).
