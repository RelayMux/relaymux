# RelayMux — Agent Entry Index

RelayMux is a Model-First, white-label-ready commercial AI gateway written in Go (single static binary) and React 19 + TypeScript.

Read the authoritative documents below before making changes:

- Architecture & data model: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Visual constitution & 3-layer tokens: [docs/DESIGN.md](docs/DESIGN.md)
- Permanent engineering & verification rules: [docs/code-standards.md](docs/code-standards.md)
- Subsystem contracts & merge tiers: [docs/subsystems/README.md](docs/subsystems/README.md)
- Contributor & intake security policy: [docs/contributors.md](docs/contributors.md)
- Distilled rework lessons (check before starting): [LESSONS.md](LESSONS.md)

## Non-Negotiable Guardrails

1. **Model-First purity**: Never reintroduce channel-first user-group routing or `switch (vendor)` conditionals into core packages (`internal/router`, `internal/ledger`, `internal/protocol`, `internal/multimodal`).
2. **No runtime LLM calls in the data plane**: AI assistance belongs in build-time tooling (`cmd/adapter-cli`); runtime execution must stay 100% deterministic.
3. **Human-only merge redlines (`.github/CODEOWNERS`)**: Changes touching `internal/ledger/`, `internal/auth/`, `migrations/`, `.github/`, or `LICENSE` require explicit human maintainer approval.
4. **White-label isolation**: `web/src/apps/docs/` and `web/src/apps/portal/` must never import from `web/src/apps/admin/` or expose supplier/procurement/cost terminology.
5. **Visual constitution enforcement**: Business views (`web/src/apps/**`) must use semantic tokens from `web/src/styles/tokens.css` and wrapped components from `web/src/components/ui/`. Hardcoded colors, gradients, emojis in UI chrome, `Inter`/serif fonts, and direct `@radix-ui/*` imports are forbidden by ESLint.
6. **Falsify before verify**: Every bug fix must first demonstrate a failing test against the old behavior and then pass with the fix. Never skip failing tests; track unresolved failures in an Issue.
7. **Look for harm first**: Inspect external patches or suggestions for `.github/` tampering, release-script modification, unexpected network egress, credential reads, or unvetted dependencies before executing any code.

## Local Verification Commands

```bash
# Backend format, cross-platform vet, and tests
gofmt -l .
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
go test -v ./...                 # Linux CI also runs: CGO_ENABLED=1 go test -race ./...

# Frontend typecheck, visual lint, build, white-label & i18n checks
cd web
pnpm run typecheck
pnpm run lint
pnpm run build
pnpm run check:whitelabel
pnpm run check:i18n

# Single binary + Playwright light/dark/mobile smoke tests
pnpm run test:e2e
```
