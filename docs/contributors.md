# Contributing to RelayMux

Thank you for your interest in RelayMux. This repository operates on a disciplined, security-first **Issue-first intake model** inspired by Magpie, paired with financial-grade human review boundaries.

---

## 1. Issue-First Intake Policy

- **Open an Issue first** for feature requests, bug reports, upstream adapter requests, or architectural proposals.
- Unsolicited external pull requests modifying core gateway packages are not auto-merged. Maintainers and vetted internal agents triage Issues, design structural fixes, and attribute reporters cleanly via Git trailers:

```text
Co-authored-by: Reporter Name <reporter@users.noreply.github.com>
```

---

## 2. "Look for Harm First" Security Review Checklist

Before executing, testing, or importing any external patch, reproduction script, or third-party adapter proposal, reviewers (human and agent) MUST check for:

1. **CI / Workflow Tampering**: Any edit to `.github/workflows/`, `.github/CODEOWNERS`, or release scripts.
2. **Unexpected Network Egress**: Hidden HTTP calls, DNS exfiltration, or SSRF bypasses outside the host-guarded proxy.
3. **Credential / Environment Access**: Reading `~/.ssh`, environment secrets, database files, or host credentials outside test sandboxes.
4. **Supply-Chain & Dependency Risks**: Unnecessary new Go/npm dependencies, postinstall scripts, or obfuscated bundles.
5. **License Contamination**: Introducing third-party AGPL or incompatible copyleft source code into RelayMux (RelayMux maintains 100% original copyright ownership to support dual licensing).

Any finding in the list above immediately halts automated processing and escalates to a human maintainer.

---

## 3. Merge Tiers & Human-Approval Redlines

Protected by `.github/CODEOWNERS`:

- **Red (Mandatory Human Approval)**: `internal/ledger/`, `internal/auth/`, `migrations/`, `internal/router/`, `.github/`, `LICENSE`, `AGENTS.md`, `docs/code-standards.md`.
- **Yellow (Staging Verification Required)**: Admin dashboards, analytics queries, non-financial control-plane APIs.
- **Green (Automated Gate Eligible)**: Upstream adapter plugins (`plugins/*`), documentation (`docs/`), isolated unit tests, token-compliant copy/style fixes.

---

## 4. Licensing & Originality

RelayMux Community Edition is licensed under **GNU AGPL-3.0 with Section 7 Additional Terms** (see [LICENSE](../LICENSE)). By contributing code to this repository, you affirm that your contribution is original work and grant RelayMux the rights required to distribute it under both AGPL-3.0 and the RelayMux Commercial White-Label License.
