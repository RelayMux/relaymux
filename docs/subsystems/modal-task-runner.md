# Modal task execution

Approved B design. A connection binds an expected workspace and environment. Every operation validates the token's workspace and selects that environment. An unbound connection requires explicit configuration. Changing a bound target requires a new connection.

The gateway sends a bounded job envelope over a private Unix socket. A separate launcher starts one restricted container from its own immutable Compute image for each operation. It exposes a job-local socket directory, supplies only the selected credentials and verifies the shipped artifact digest. A required proxy gives the job a loopback-only network namespace with a single socket bridge to the assigned proxy. Direct jobs have a separate network from the gateway. SDK metadata is native. Existing inference continues through the provider egress gate.

Container ownership follows the connection and deployment or job ID. The launcher fences simultaneous mutations and reads against the same deployment, and removes its orphan containers before accepting work after restart. Ambiguous results enter reconciliation. Release gates cover native SDK metadata, target mismatch, cross-job access, forced proxy failure, interrupted mutation and resource cleanup. Production rollout and billable deployment are separate operations.

## Recovery and local verification

The launcher holds successful deployment receipts in memory for up to two hours (256 receipts). Reconciliation recovers the endpoint and inference credential only after observing a running app in the original workspace and environment and matching the original job. If a receipt is lost and the remote app is already running, the deployment stays uncertain for operator reconciliation. The driver never retries that deployment automatically.

Run the container acceptance using a locally built image:

```sh
docker build --target runtime-compute -t relaymux:task-check .
python scripts/compute/check-task-launcher.py relaymux:task-check
```

Local acceptance used Docker Engine 28 and SDK 1.7.1. Two synthetic connections exercised isolation, proxy failure, artifact integrity, lost gateway responses and launcher recovery. An authorized workspace was verified separately through the local Admin HTTP endpoint using the release-target image. Its main environment listed zero apps. The live check performed read-only operations.
