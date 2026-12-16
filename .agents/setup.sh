#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

echo "[relaymux] Warming Go module cache..."
go mod download

echo "[relaymux] Installing frontend dependencies..."
cd "$ROOT_DIR/web"
pnpm install --frozen-lockfile || pnpm install

echo "[relaymux] Installing Playwright browsers (Chromium & WebKit)..."
pnpm exec playwright install chromium webkit

echo "[relaymux] Sandbox ready."
