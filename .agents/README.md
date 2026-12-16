# RelayMux Agent Sandbox Setup

Scripts in this directory warm up isolated CI/agent sandboxes (Go module cache, pnpm store, and Playwright browsers) without touching host user credentials.

- `setup.sh`: Linux/macOS warmup for Go + Node/pnpm + Playwright.
