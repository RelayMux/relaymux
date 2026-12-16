# RelayMux — Agent Entry Index

RelayMux is a Model-First, white-label-ready commercial AI gateway in Go (single `CGO_ENABLED=0` binary) + React 19 + TypeScript.

## Mandatory Reading (Read Before Editing)

- Architecture constitution (9-module DAG): [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Full-lifecycle roadmap & pass gates: [docs/ROADMAP.md](docs/ROADMAP.md)
- Visual constitution & 3-layer tokens: [docs/DESIGN.md](docs/DESIGN.md)
- Engineering standards, LOC/DAG & Clean-Room rules: [docs/code-standards.md](docs/code-standards.md)
- Subsystem status, specs & merge tiers: [docs/subsystems/README.md](docs/subsystems/README.md)
- Contributor intake & security checklist: [docs/contributors.md](docs/contributors.md)
- Distilled rework lessons: [LESSONS.md](LESSONS.md)

## Non-Negotiable Redlines

1. **9-Module DAG & Unified Catalog**: Enforce strict `L0(domain/store/egress/ops) ← L1(auth/brand/ratelimit) & L2(catalog/router/pricingsync) ← L3(ledger/pricing/subscription/payment) ← L4(protocol/multimodal/media/pluginrt/guardrails) ← L5(api/web)` DAG; keep one unified Model-First `models`/`model_routes` registry for all modalities (never split LLM/multimodal tables or add `switch (vendor)` in core).
2. **Financial & Access Isolation**: Keep `access_tiers` physically separate from `subscription_plans` (`whitelist_only` explicitly ignores bare `"*"`); represent all money/credits in exact `int64` fixed-point micro-units with atomic CAS `Hold/Settle/Release` and `user_debts`.
3. **Clean-Room Copyright Redline**: Never copy, paste, or line-rename third-party GPL/AGPL source code (e.g. New API) or add GPL/AGPL deps; distill public docs/issues/quirks into behavior specs and Golden tests only, writing 100% original code from vendor docs, MIT/Apache-2.0 patterns, or first-party `Wanflux` experience.
4. **Permanent Non-Goals**: Never embed heavy GPU `compute` orchestration, concrete payment SDKs (live strictly in private `paymux`), Sub2API auth/group coupling, or runtime data-plane LLM calls (`cmd/adapter-cli` is build-time only).
5. **LOC, Visual & White-Label Ratchets**: Keep non-generated production files `<= 600 LOC`; isolate `web/src/apps/{docs,portal}` from `admin` and supplier/cost terms; enforce 3-layer tokens and `@/components/ui` whitelist via ESLint (no raw colors, gradients, UI emojis, `Inter`/serif, or direct `@radix-ui/*`).
6. **Milestone SOP & Merge Governance**: Every session reads `AGENTS.md` + `ARCHITECTURE.md` + `ROADMAP.md` → draft 1–2 page `docs/subsystems/<milestone>.md` for human sign-off before coding → implement & verify empirically (falsify bugs first, look for harm first) → check off `ROADMAP.md` & record commit → retire session. **No unattended auto-merge to `main` during M0–M2**; `.github/CODEOWNERS` redlines require human approval.

## Local Verification Commands

```bash
# Backend format, cross-platform vet, DAG/LOC ratchets, and tests
gofmt -l .
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
go test -v ./...                 # Linux CI also runs: CGO_ENABLED=1 go test -race ./...

# Frontend typecheck, visual lint, LOC ratchet, build, white-label & i18n checks
cd web
pnpm run typecheck
pnpm run lint
pnpm run test:eslint-rules
pnpm run check:loc
pnpm run build
pnpm run check:whitelabel
pnpm run check:i18n

# Single binary + Playwright light/dark/mobile smoke tests
pnpm run test:e2e
```
