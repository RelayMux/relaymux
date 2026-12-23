# M8 Specification · Managed Model Deployment & GPU Compute Control Plane

**Status:** Verified on the M8 branch. See the [roadmap](../ROADMAP.md) for commits and merge status.

**Target Module:** `Mod 9 · compute` (`internal/compute` at `L4`; Admin/composition wiring at `L5`). The package layer is enforced in `internal/archtest/ratchet_test.go`.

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
| `deployer` (`hub/plugins/compute/server/deployer.mjs`) | Mod 9 `compute` control plane (`L4`): stable deployment identity/version, idempotent jobs, recovery/reconciliation, explicit publication/withdraw, drain/stop; Admin APIs/UI at `L5`. |
| `runner` (`hub/scripts/wanflux-modal-runner.py`) | Same-product, versioned, isolated Modal CLI Runner executing only allowlisted operations; M8's first implementation for the Modal deployment path (compute stays an optional product feature). |
| `worker` (`hub/plugins/compute/templates/modal/ace_step_15.py`) | Target-platform workload outside the gateway request process: CPU HTTP app plus GPU Worker; first M8 worker is ACE-Step 1.5 text-to-music through the unified route adapter. |

Explicitly not migrated: Wanflux shared-file plaintext credentials, plaintext state keys, account impersonation/credential borrowing, Sub2API coupling, or runtime dependency on Wanflux.

---

## 2. Architecture & Invariants

1. **DAG and catalog**: `internal/compute` runs at `L4`, may import `L0`–`L3` and acyclic `L4` peers, and never imports `L5`; Admin/HTTP publication and composition stay at `L5`. Published inference enters the existing `providers`/`models`/`model_routes`, authentication, `access_tiers ∩ key_scope`, exact ledger, and margin guard — never a parallel catalog. Publish reuses existing price/access/margin validation through `internal/pricing/policy.go`.
2. **Drivers vs inference protocols**: M8 implements one Modal driver behind a provider-neutral deployment driver/capabilities contract; deployment driver and inference protocol are chosen independently. Future local GPU, RunPod, or Kubernetes drivers and capabilities (including version iteration/upgrade or traffic switching) are optional later work with no date or parity promise.
3. **Optional compute, workloads, and Runner**: GPU workloads run on target platforms (including local GPUs), independent of the gateway request process. Managed compute is an optional feature of the same product; the static gateway with compute disabled needs no Runner, Modal CLI, or deployment credentials. M8's first implementation selects the Modal CLI Runner, required only when enabling the Modal deployment path. The Runner is a versioned trusted artifact executing only explicit allowlisted operations (never arbitrary form Python/shell/commands). Because it runs Modal CLI as an isolated child process, its transport does not traverse Go `internal/egress`: it enforces its own bound restricted/Fail-Closed proxy and network policy, and acceptance proves a bad or missing proxy produces zero direct connections. Go-side health probes, inference, and media HTTP use `internal/egress` fail-closed with no silent downgrade. Local GPU private-network access for Go-side HTTP is allowed only through explicitly administrator-authorized deployment targets reusing `internal/egress`; subprocess Runners apply their own bound restricted network policy; global SSRF defaults are not weakened.
4. **Lifecycle, jobs, and reconciliation**: Deployments keep stable identity/revision/version. M8 implements create/deploy, observe/health/reconcile, publish/withdraw, and drain/stop; automatic rolling upgrades and traffic switching are not part of M8. Deployment jobs are separate from customer inference `async_tasks`/Poller and billing meters; submissions and recovery are idempotent. An unconfirmed remote/cloud outcome (timeout or crash around an action) is not treated as failure: reconcile remote state before retrying; never blind-retry or pretend success. Lifecycle transitions are audited.
5. **Publication, drain, and authentication**: Remote deploy success never auto-sells or enables a model. After CPU-only health/verification, explicit Publish validates price/access/margin and binds existing catalog/provider/route records without overwriting human-maintained configuration; failed validation or enable leaves the model unpublished/unexposed. Drain/offline blocks new submissions, shares a transactional fence with new-task admission (route selection and task admission are separate transactions today, so a zero count alone can miss a pre-selected request; fake-driver E2E covers select→drain→admit), keeps the old revision's provider and credentials available for polling old tasks, waits for tasks to finish or reach their existing deadline (bounded), then stops the remote target. Cancellation promises only existing gateway task semantics and never claims remote GPU work is guaranteed stopped. Modal inference uses the encrypted provider credential as `Authorization: Bearer wk.ws`, matching Modal's official bearer support without plaintext extra headers or dual-sending.
6. **Credentials, inference, media, and billing**: Deployment credentials are operator-only, encrypted at rest, audited, redacted, and isolated from customer/provider inference call credentials; never return deployment credentials or orchestration logs in public/portal/customer responses. The first worker is asynchronous through the existing 6-state engine/Poller. Existing Goja `5s` per-hook interrupt remains for short `submit`/`poll` hooks; protected authenticated large media/audio (same origin, same egress) is streamed/custodied by Go with its own bounded I/O outside the hook. Vendor-neutral core gaps for this path are written and verified in M8; there is no wholesale Wanflux endpoint/UI migration. First version uses a fixed retail price with a conservative procurement cost estimate/upper bound; GPU elapsed time is observation only, worker self-reported seconds are never cloud bills and do not force a new meter, and existing exact `int64` ledger settlement remains.

---

## 3. M8 Scope & Closed Loop

- **One platform driver**: One Modal deployment driver behind the provider-neutral contract/capabilities, implementing create/deploy, observe/health/reconcile, and stop; unsupported actions fail clearly.
- **Worker**: The gateway embeds the ordered sections under `internal/compute/artifacts/modal/ace_step_15/` and assembles a single Python module for Modal. The Runner checks the SHA-256 digest before prewarming or deploying. The `ace-step-music` plugin handles asynchronous submission and polling.
- **Closed loop**: Operator configures the encrypted Modal connection, versioned template/artifact, and the Modal CLI Runner required for this deployment path → Admin deploys with stable identity/version (idempotent, reconciled) → CPU-only health/verification → explicit Publish into the same catalog → API-key async invocation through existing auth/Poller/settlement with protected media streamed same-origin by Go → stop/offline drains via the admission fence and bounded wait before remote stop.

---

## 4. Explicit M8 Non-Goals

- No second driver implementation (local GPU, RunPod, Kubernetes) and no promise of shared capabilities or timelines.
- No automatic rolling upgrades, traffic switching, complex scheduling, autoscaling, cluster manager, multi-region orchestration, training platform, or model marketplace.
- No full Wanflux endpoint/UI migration and no customer-facing deployment console; only the minimal operator Admin surface and one worker closed loop.
- No parallel model catalog/protocol stack, deployment job reuse of customer inference queues/Poller, new mandatory meter, or cloud-bill ingestion.
- No Wanflux runtime dependency, shared-file plaintext credential/state keys, account impersonation, or Sub2API; no global SSRF weakening.
- No change to Goja `5s` hook interrupt; no guarantee cancel stops remote GPU hardware.

---

## 5. Acceptance & Verification

1. **No Runner**: The static gateway builds and runs with managed compute disabled and no Runner binary, Modal CLI, or deployment credentials; existing Go/frontend/LOC/DAG/Playwright, white-label, and i18n gates stay green.
2. **Fake driver (CPU-only)**: Contract compatibility and capability reporting; create/deploy duplicate/idempotent jobs; restart recovery with unconfirmed remote state reconciled before retry (no blind retry or false success); select→drain→admit transactional fence; publish/withdraw/drain/stop without interrupting old-version tasks, keeping old provider/credentials for polling; publish validation, no auto-sell, no manual-config overwrite, failed-enable protection; operator-only credential encryption/audit/redaction; Go HTTP fail-closed via `internal/egress`; Runner allowlist and bad/missing-proxy zero-direct-connect; white-label/leak firewall proves zero deployment credentials/logs in public/portal/customer responses; exact `int64` settlement, access, and usage.
3. **Controlled real Modal E2E**: Paid verification requiring explicit human approval, budget, and teardown: Admin deploy ACE-Step 1.5 → CPU-only health/verify → explicit Publish → API-key async task billed exactly → stop/offline with drain semantics; verify no credential/log/vendor leakage.
4. **Core gaps and closure**: Vendor-neutral core gaps for async audio, protected same-origin streaming custody, or egress handling are documented and covered by M8 tests; `internal/compute` is registered at `L4` in `internal/archtest/ratchet_test.go`, files stay `<= 600 LOC`.

---

## 6. Operator setup and verification

Compute defaults to disabled. For Modal, configure the gateway process with the following settings.

| Variable | Purpose |
| --- | --- |
| `RELAYMUX_COMPUTE_ENABLED` | Set to `true` to enable compute operations. |
| `RELAYMUX_COMPUTE_MODAL_RUNNER` | Absolute path to `scripts/compute/relaymux-modal-runner.py` from the matching release. |
| `RELAYMUX_COMPUTE_MODAL_RUNNER_SHA256` | Optional pin for the exact deployed script bytes. |
| `RELAYMUX_COMPUTE_PYTHON_BIN` | Python interpreter for the Runner. Use Python 3.10 or newer. |
| `RELAYMUX_COMPUTE_MODAL_BIN` | Modal CLI executable. Install `python-dotenv` in the CLI environment when using an optional Hugging Face token. |

Use a dedicated Modal workspace with the `main` environment and a unique application name. Configure the platform credentials and egress policy in Admin → Compute. Verify the connection before deploying. Configure protected S3 media custody before serving music. Deployment does not publish a model. Run health verification and explicitly publish with pricing, cost and access rules. Drain and stop the deployment before removing its credentials. Review persistent storage and test resources separately.

### Acceptance record · 2026-12-18

- The approved `TestM8ModalLiveClosedLoop` run passed in 535.64 seconds. It used real Modal deployment and inference, a local in-memory S3 stand-in, and the gateway ledger. It produced a 15-second MP3 (471,884 bytes), settled 200,000 micro-units and released the entire hold. The operator stopped both app instances and verified zero tasks.
- The test Secret, job dictionary and proxy token were removed. The shared `relaymux-shared-models` volume was retained. The final read-only check found no active apps.
- The assembled Worker matched the tested source byte for byte. Subsequent Runner and reconciliation fixes were verified locally with simulated CLI failures and state transitions. Real connection and inspection probes passed. The paid deployment was not repeated.
- For local regression, use the [repository checks](../../AGENTS.md#local-verification-commands). The paid test requires both the `modal_live` Go build tag and `RELAYMUX_MODAL_LIVE=1`, with separate human approval, budget and teardown for each run.

## 7. Modal catalog extension

The operator catalog now includes the 13 registered Wanflux blueprints from revision `c6591bd`. This extends the original single-worker M8 acceptance scope. The release embeds [the catalog](../../internal/compute/artifacts/modal/catalog.json) and the worker sources. It does not import running apps, credentials, prices, task history or files from another installation.

| Operator selection | Gateway operation | Notes |
|---|---|---|
| ACE-Step 1.5, MiniMax-Music3 | POST /v1/audio/music | The tested ACE-Step source digest is unchanged. |
| YuE2-3B with SheetSage2 | POST /v1/audio/music | Public commercial catalog blueprint (also supports optional manual `whitelist_only` override) with per-second (`audio_ms`) or per-call (`per_call`) retail and procurement billing. |
| H3 Lite, Highspeed, Pro | POST /v1/videos | One worker with three profiles. For the high-resolution second stage deploy FlashVSR+ in the same workspace under the default name `rm-flashvsr-video`. |
| FlashVSR+ | POST /v1/videos | Pass an inline video data URI or a validated public video URL in `video_url`. |
| Lokarts ONNX | POST /v1/cv/infer | Hidden whitelist. Use `task` with ben2, depth, sam2 or ocr. |
| SeedVR2 | POST /v1/images/upscale | Supply `image_base64`. |
| Qwen-Image-Layered, Ming Design Layer | POST /v1/images/layer-split | Supply `image_base64`. |
| ComfyUI starter | POST /v1/images/generations | Fixed SDXL Turbo graph matching the checkpoint. Client graph overrides are disabled. |
| vLLM starter | POST /v1/chat/completions | Qwen2.5-7B-Instruct text chat. Streaming packages the completed output in SSE frames. |

Select **Admin → Compute → Jobs & Artifacts** to inspect the scripts. Use **Create from script** to prepare a deployment. Each deployment needs its own app name and an operator-managed connection. The Runner downloads weights into the Modal volume `relaymux-shared-models`. Deployment can incur charges and does not publish the model. Keep test workloads separate from production. Recalculate the runner SHA-256 pin when updating the runner.

Media submissions return a gateway task. Poll GET /v1/tasks/{id} and use the signed asset links in the result. Configure S3 media custody first. Gateway request bodies are limited to 32 MiB including base64 overhead. The plugin HTTP response limit for inline image results is 20 MiB. Internal volume paths and caller-controlled upload URLs are excluded from gateway input.

For YuE2 send a prompt or lyrics and one of the following inputs.

- With inline `reference_audio` (base64 or a base64 audio data URI), SheetSage2 transcribes the recording in its own image before YuE2 runs. Set `cot` to `melody` or `full`. The score guides composition and carries no voice identity. Transcription failure stops the job.
- With `abc` or `abc_score`, the music worker uses the supplied notation directly. Without a reference or score it uses its original text path.

The async task store holds the request payload, including inline media. The transcriber uses per-call scratch files. The separate CPU downloaders prewarm both sets of weights on deployment. SheetSage2 has no public route.

Run the offline worker checks from the repository root with `uv run --no-project --with modal==1.7.1 --with fastapi --with httpx python scripts/compute/check-modal-artifacts.py`. They use real Modal declarations and ASGI handlers with simulated remote calls. Go tests cover the runner with a mock CLI, catalog publication, price and access checks, and plugin contracts. Only the original ACE-Step run has paid GPU evidence.
