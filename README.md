# RelayMux

**Model-First, White-Label Commercial AI Gateway** — single static Go gateway binary (`go:embed` React 19 SPA) with SQLite/PostgreSQL dual-engine storage, zero-FOUC multi-domain white-label injection, and an industrial Linear-inspired visual constitution. RelayMux is also a control plane for deploying and selling owned models across GPU platforms (planned Mod 9 `compute`, M8; Modal driver first), publishing into the same Model-First catalog and billing path.

## Architecture & Governance

- [AGENTS.md](AGENTS.md) — Agent operating guide and verification commands
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — Ten-module, six-layer DAG architecture, Model-First ER model, and roadmap
- [docs/DESIGN.md](docs/DESIGN.md) — Visual constitution, 3-layer token contract, and Stitch references
- [docs/code-standards.md](docs/code-standards.md) — Permanent Go, React, and testing standards
- [docs/subsystems/README.md](docs/subsystems/README.md) — Subsystem map and merge tiers
- [docs/subsystems/m8-managed-compute.md](docs/subsystems/m8-managed-compute.md) — Proposed M8 managed model deployment & GPU compute control plane (pending approval)
- [docs/contributors.md](docs/contributors.md) — Issue-first intake and security checklist
- [LESSONS.md](LESSONS.md) — Distilled rework log (3-day promotion loop)

## Quick Start (M0)

```bash
# 1. Build three-surface frontend (docs / portal / admin)
cd web
pnpm install
pnpm run build
cd ..

# 2. Run single Go binary with SQLite out of the box
go run ./cmd/server serve --addr :8080 --db-driver sqlite --db-dsn ./relaymux.db
```

Endpoints:

- `GET /health` — Readiness & database ping probe
- `GET /api/v1/brand` — Active host white-label configuration
- `GET /llms.txt` & `GET /openapi.json` — Host-branded machine-readable discovery
- `/docs` · `/portal` · `/admin` — Physically split SPA surfaces with zero-FOUC server-side brand injection

## License

Dual-licensed under **GNU AGPL-3.0 with Section 7 Additional Terms** (Community Edition) and the **RelayMux Commercial White-Label License**. See [LICENSE](LICENSE).
