# M8 Draft Specification · Managed Model Deployment & GPU Compute Control Plane

**Status:** Draft — pending human implementation approval; not implemented.

**Target Module:** Planned `Mod 9 · compute` (`internal/compute` at `L4`; Admin/composition wiring at `L5`). Registering `internal/compute` in `internal/archtest/ratchet_test.go` is an implementation step.

**Prerequisites:** Existing unified `providers`/`models`/`model_routes` catalog, `L3` pricing/margin/ledger core, M3 6-state async engine/Poller, M5/M6 Admin auth/audit, and `internal/egress`.

**Links:** [Architecture Constitution](../ARCHITECTURE.md) · [Roadmap](../ROADMAP.md) · [Engineering Standards](../code-standards.md) · [Subsystem Index](README.md) · [AGENTS.md](../../AGENTS.md)

---

## 1. Direction & Wanflux Migration Boundary

RelayMux is a commercial AI gateway and a control plane for deploying and selling self-hosted models across GPU platforms, including self-managed local GPUs. Wanflux's Modal self-deployment and compute-control capability moves into RelayMux itself, with Modal as the first platform driver; payment SDKs, Sub2API coupling, and LLM-assisted gateway decision logic at runtime remain permanent non-goals.

| Wanflux concept (source) | New RelayMux boundary |
| :--- | :--- |
| `blueprint` (`hub/plugins/compute/server/blueprints.mjs`) | Versioned platform-agnostic deployment blueprint (workflow, runtime, model/dependency versions, weights source, resources, endpoint protocol) compiled by each driver into a concrete artifact. |
| `template` (`hub/plugins/compute/templates/modal/*.py`) | Versioned deployable artifact — for Modal, the two-tier app with CPU HTTP app (`/health`, async entry) and GPU Worker plus shared volume; trusted artifacts only, no arbitrary form Python/commands. |
| `compute_accounts` (`hub/plugins/compute/server/storage.mjs`) | Tenant/operator platform connection and encrypted credential references (with bound egress/network policy); configured separately from artifacts and operator-only. |
| `deployer` (`hub/plugins/compute/server/deployer.mjs`) | Planned Mod 9 `compute` control plane (`L4`): stable deployment identity/version, idempotent jobs, recovery/reconciliation, explicit publication/withdraw, drain/stop; Admin APIs/UI at `L5`. |
| `runner` (`hub/scripts/wanflux-modal-runner.py`) | Same-product, versioned, isolated Modal CLI Runner executing only allowlisted operations; M8's first implementation for the Modal deployment path (compute stays an optional product feature). |
| `worker` (`hub/plugins/compute/templates/modal/ace_step_15.py`) | Target-platform workload outside the gateway request process: CPU HTTP app plus GPU Worker; first M8 worker is ACE-Step 1.5 text-to-music through the unified route adapter. |

Explicitly not migrated: Wanflux shared-file plaintext credentials, plaintext state keys, account impersonation/credential borrowing, Sub2API coupling, or runtime dependency on Wanflux.

---

## 2. Architecture & Invariants

1. **DAG and catalog**: `internal/compute` is planned at `L4`, may import `L0`–`L3` and acyclic `L4` peers, and never imports `L5`; Admin/HTTP publication and composition stay at `L5`. Published inference enters the existing `providers`/`models`/`model_routes`, authentication, `access_tiers ∩ key_scope`, exact ledger, and margin guard — never a parallel catalog. Publish reuses existing price/access/margin validation (`internal/api/pricing.go:90–110`) via `L5` or an extracted shared policy.
2. **Drivers vs inference protocols**: M8 implements one Modal driver behind a provider-neutral deployment driver/capabilities contract; deployment driver and inference protocol are chosen independently. Future local GPU, RunPod, or Kubernetes drivers and capabilities (including version iteration/upgrade or traffic switching) are optional later work with no date or parity promise.
3. **Optional compute, workloads, and Runner**: GPU workloads run on target platforms (including local GPUs), independent of the gateway request process. Managed compute is an optional feature of the same product; the static gateway with compute disabled needs no Runner, Modal CLI, or deployment credentials. M8's first implementation selects the Modal CLI Runner, required only when enabling the Modal deployment path. The Runner is a versioned trusted artifact executing only explicit allowlisted operations (never arbitrary form Python/shell/commands). Because it runs Modal CLI as an isolated child process, its transport does not traverse Go `internal/egress`: it enforces its own bound restricted/Fail-Closed proxy and network policy, and acceptance proves a bad or missing proxy produces zero direct connections. Go-side health probes, inference, and media HTTP use `internal/egress` fail-closed with no silent downgrade. Local GPU private-network access for Go-side HTTP is allowed only through explicitly administrator-authorized deployment targets reusing `internal/egress`; subprocess Runners apply their own bound restricted network policy; global SSRF defaults are not weakened.
4. **Lifecycle, jobs, and reconciliation**: Deployments keep stable identity/revision/version. M8 implements create/deploy, observe/health/reconcile, publish/withdraw, and drain/stop; automatic rolling upgrades and traffic switching are not part of M8. Deployment jobs are separate from customer inference `async_tasks`/Poller and billing meters; submissions and recovery are idempotent. An unconfirmed remote/cloud outcome (timeout or crash around an action) is not treated as failure: reconcile remote state before retrying; never blind-retry or pretend success. Lifecycle transitions are audited.
5. **Publication, drain, and authentication**: Remote deploy success never auto-sells or enables a model. After CPU-only health/verification, explicit Publish validates price/access/margin and binds existing catalog/provider/route records without overwriting human-maintained configuration; failed validation or enable leaves the model unpublished/unexposed. Drain/offline blocks new submissions, shares a transactional fence with new-task admission (route selection and task admission are separate transactions today, so a zero count alone can miss a pre-selected request; fake-driver E2E covers select→drain→admit), keeps the old revision's provider and credentials available for polling old tasks, waits for tasks to finish or reach their existing deadline (bounded), then stops the remote target. Cancellation promises only existing gateway task semantics and never claims remote GPU work is guaranteed stopped. Modal inference uses the encrypted provider credential as `Authorization: Bearer wk.ws`, matching Modal's official bearer support without plaintext extra headers or dual-sending.
6. **Credentials, inference, media, and billing**: Deployment credentials are operator-only, encrypted at rest, audited, redacted, and isolated from customer/provider inference call credentials; never return deployment credentials or orchestration logs in public/portal/customer responses. The first worker is asynchronous through the existing 6-state engine/Poller. Existing Goja `5s` per-hook interrupt remains for short `submit`/`poll` hooks; protected authenticated large media/audio (same origin, same egress) is streamed/custodied by Go with its own bounded I/O outside the hook. Vendor-neutral core gaps for this path are written and verified in M8; there is no wholesale Wanflux endpoint/UI migration. First version uses a fixed retail price with a conservative procurement cost estimate/upper bound; GPU elapsed time is observation only, worker self-reported seconds are never cloud bills and do not force a new meter, and existing exact `int64` ledger settlement remains.

---

## 3. M8 Scope & Closed Loop

- **One platform driver**: One Modal deployment driver behind the provider-neutral contract/capabilities, implementing create/deploy, observe/health/reconcile, and stop; unsupported actions fail clearly.
- **One existing Worker**: Preferred `ACE-Step 1.5` text-to-music, asynchronous via the existing Poller with duration/concurrency caps; another existing Worker may substitute before approval. Read-only reference `templates/modal/ace_step_15.py:2250–2360`: the HTTP entry spawns and returns `202`, polling/content use same-origin protected routes, and cancel only flips `queued → cancelled` (`2342–2356`).
- **Closed loop**: Operator configures the encrypted Modal connection, versioned template/artifact, and the Modal CLI Runner required for this deployment path → Admin deploys with stable identity/version (idempotent, reconciled) → CPU-only health/verification → explicit Publish into the same catalog → API-key async invocation through existing auth/Poller/settlement with protected media streamed same-origin by Go → stop/offline drains via the admission fence and bounded wait before remote stop.

---

## 4. Explicit M8 Non-Goals

- No second driver implementation (local GPU, RunPod, Kubernetes) and no promise of shared capabilities or timelines.
- No automatic rolling upgrades, traffic switching, complex scheduling, autoscaling, cluster manager, multi-region orchestration, training platform, or model marketplace.
- No full Wanflux endpoint/UI migration and no customer-facing deployment console; only the minimal operator Admin surface and one worker closed loop.
- No parallel model catalog/protocol stack, deployment job reuse of customer inference queues/Poller, new mandatory meter, or cloud-bill ingestion.
- No Wanflux runtime dependency, shared-file plaintext credential/state keys, account impersonation, or Sub2API; no global SSRF weakening.
- No change to Goja `5s` hook interrupt; no guarantee cancel stops remote GPU hardware; not complete before approval and verification.

---

## 5. Acceptance & Verification

1. **No Runner**: The static gateway builds and runs with managed compute disabled and no Runner binary, Modal CLI, or deployment credentials; existing Go/frontend/LOC/DAG/Playwright, white-label, and i18n gates stay green.
2. **Fake driver (CPU-only)**: Contract compatibility and capability reporting; create/deploy duplicate/idempotent jobs; restart recovery with unconfirmed remote state reconciled before retry (no blind retry or false success); select→drain→admit transactional fence; publish/withdraw/drain/stop without interrupting old-version tasks, keeping old provider/credentials for polling; publish validation, no auto-sell, no manual-config overwrite, failed-enable protection; operator-only credential encryption/audit/redaction; Go HTTP fail-closed via `internal/egress`; Runner allowlist and bad/missing-proxy zero-direct-connect; white-label/leak firewall proves zero deployment credentials/logs in public/portal/customer responses; exact `int64` settlement, access, and usage.
3. **Controlled real Modal E2E**: Paid verification requiring explicit human approval, budget, and teardown (not run as part of this draft): Admin deploy preferred ACE-Step 1.5 → CPU-only health/verify → explicit Publish → API-key async task billed exactly → stop/offline with drain semantics; verify no credential/log/vendor leakage.
4. **Core gaps and closure**: Vendor-neutral core gaps for async audio, protected same-origin streaming custody, or egress handling are documented and covered by M8 tests; `internal/compute` is registered at `L4` in `internal/archtest/ratchet_test.go`, files stay `<= 600 LOC`, and M8 remains `[ ]` until human-approved implementation completes.

---

## 6. Proposed Implementation Order (After Approval)

1. Register `internal/compute` at `L4`; add control-plane domain/store records and dual-engine migrations for connections, artifacts, deployments, jobs, and audit with encrypted credentials; build fake-driver contract tests.
2. Implement the Modal driver/capabilities, versioned Modal CLI Runner (allowlisted operations, own bound fail-closed proxy), idempotent job recovery/reconciliation, drain/stop, and Admin APIs/UI at `L5`.
3. Add the preferred Worker artifact, existing Poller/route integration, protected same-origin Go streaming custody with `internal/egress`, shared publication validation, and fixed-price demo.
4. Run CPU-only/fake-driver verification, then the human-approved paid controlled Modal E2E; close roadmap/index only after verified acceptance.
