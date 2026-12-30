# RelayMux — Agent Entry Index

RelayMux is a Model-First, white-label-ready commercial AI gateway and a control plane for deploying and selling self-hosted models across GPU platforms in Go (single static `CGO_ENABLED=0` gateway binary) + React 19 + TypeScript.

## Mandatory Reading (Read Before Editing)

- Architecture constitution (10-module DAG): [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- Full-lifecycle roadmap & pass gates: [docs/ROADMAP.md](docs/ROADMAP.md)
- [Transitional design principles](docs/DESIGN.md) and [M12 design roadmap](docs/subsystems/m12-openrouter-ui-rebuild.md)
- Engineering standards, LOC/DAG & Clean-Room rules: [docs/code-standards.md](docs/code-standards.md)
- Subsystem status, specs & merge tiers: [docs/subsystems/README.md](docs/subsystems/README.md)
- Contributor intake & security checklist: [docs/contributors.md](docs/contributors.md)
- Modal & open-source model production playbook: [docs/MODAL-OSS-KNOWLEDGE-BASE.md](docs/MODAL-OSS-KNOWLEDGE-BASE.md)
- Distilled rework lessons: [LESSONS.md](LESSONS.md)

## Non-Negotiable Redlines

1. **10-Module DAG & Unified Catalog**: Enforce strict `L0(domain/store/egress/ops) ← L1(auth/brand/ratelimit) & L2(catalog/router/pricingsync) ← L3(ledger/pricing/subscription/payment) ← L4(protocol/multimodal/media/pluginrt/guardrails/compute) ← L5(api/web)` DAG; `internal/compute` is registered at L4 in `internal/archtest/ratchet_test.go` with Admin/composition at L5. Keep one unified Model-First `models`/`model_routes` registry for all modalities (never split LLM/multimodal tables or add `switch (vendor)` in core).
2. **Financial & Access Isolation**: Keep `access_tiers` physically separate from `subscription_plans` (`whitelist_only` explicitly ignores bare `"*"`); represent all money/credits in exact `int64` fixed-point micro-units with atomic CAS `Hold/Settle/Release` and `user_debts`.
3. **Clean-Room Copyright Redline**: Never copy, paste, or line-rename third-party GPL/AGPL source code (e.g. New API) or add GPL/AGPL deps; distill public docs/issues/quirks into behavior specs and Golden tests only, writing 100% original code from vendor docs, MIT/Apache-2.0 patterns, or first-party `Wanflux` experience.
4. **Permanent Non-Goals**: No concrete payment SDKs in `relaymux` (live strictly in private `paymux`), no Sub2API auth/group coupling, and no LLM-assisted gateway decision logic at runtime (routing/protocol translation stays deterministic, normal customer requests may still forward to LLM models, and `cmd/adapter-cli` is build-time only). Managed compute (Mod 9 `compute`, M8; see [docs/subsystems/m8-managed-compute.md](docs/subsystems/m8-managed-compute.md)) keeps GPU workloads on target platforms outside the gateway request process, isolates operator-only encrypted/audited deployment credentials from inference call credentials, enforces fail-closed egress/proxy policy, is optional (the M8 Modal deployment path needs the versioned allowlisted Runner only when enabled), never depends on Wanflux at runtime or reuses its shared plaintext credential/state files, account impersonation or Sub2API, and never leaks deployment credentials/logs to users.
5. **LOC & White-Label Ratchets**: Keep non-generated production files `<= 600 LOC`. Keep `docs`, `portal`, and `setup` free of supplier and internal cost terms. The ESLint import firewall also bars these surfaces and shared `components` and `lib` from importing `apps/admin`.
6. **Milestone SOP & Merge Governance**: Every session reads `AGENTS.md` + `ARCHITECTURE.md` + `ROADMAP.md` → draft 1–2 page `docs/subsystems/<milestone>.md` for human sign-off before coding → implement & verify empirically (falsify bugs first, look for harm first) → check off `ROADMAP.md` & record commit → retire session. **No unattended auto-merge to `main` during M0–M2**; `.github/CODEOWNERS` redlines require human approval.

## Dual-Track Protocol Constitution

- **Track A · Standard contracts.** Keep the industry request and response contracts at `/v1/chat/completions`, `/v1/responses`, `/v1/messages`, `/v1beta/models/*`, `/v1/embeddings`, `/v1/rerank`, `/v1/images/{generations,edits}`, `/v1/audio/{speech,transcriptions,translations}`, `/v1/videos`, `GET /v1/videos/{id}`, and `GET /v1/videos/{id}/content`. Speech is TTS-only and defaults to raw audio (`audio/mpeg` or negotiated format). An explicit `Accept: application/json` requests white-label URL metadata.
- **Track B · Native audio.** Carry nonstandard audio, dubbing, stem separation, and video translation losslessly through `POST /v1/audio/generations`. Use the six-state `GET /v1/tasks/{id}` lifecycle, white-label `/v1/media/{id}` custody, SSRF/allowlist guards, and exact micro-unit settlement on actual `duration_ms`. Keep `/v1/audio/music` for music generation and `/v1/audio/music/transcriptions` for music transcription. Never put these tasks on speech or introduce vendor/task-specific public paths.

## Local Verification Commands

```bash
# Backend format, cross-platform vet, DAG/LOC ratchets, and tests
gofmt -l .
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
go test -v ./...                 # Linux CI also runs: CGO_ENABLED=1 go test -race ./...

# Frontend typecheck, lint, LOC ratchet, build, white-label & i18n checks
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
