# RelayMux Multimodal Plugins (`plugins/*`) & Supervised PR Pilot Rules

First-wave Goja adapter plugins embedded into the single static RelayMux binary:

| Plugin ID | Modality | Mode | Endpoints |
| :--- | :---: | :---: | :--- |
| `openai-images` | `image` | Sync | `/v1/images/generations` |
| `fal-video` | `video` | Async (6-state) | `/v1/videos` |
| `kling-video` | `video` | Async (6-state + HS256 JWT) | `/v1/videos` |
| `openai-audio` | `audio` | Sync | `/v1/audio/speech`, `/v1/audio/transcriptions` |

---

## Authoring & Build-Time Verification (`cmd/adapter-cli`)

Generate a clean-room plugin scaffold from a public vendor API markdown doc:

```bash
go run ./cmd/adapter-cli generate --spec ./vendor-doc.md --out ./plugins/<name>/
```

Verify a single plugin or the entire `plugins/` directory inside the real bounded Goja sandbox:

```bash
go run ./cmd/adapter-cli verify ./plugins/
```

---

## Supervised `plugins/*` Semi-Automated PR Pilot Governance (M3+)

To keep community and agent-assisted adapter contributions safe without compromising core financial or white-label invariants:

1. **Strict Path Scope**: Automated/agent PRs under this pilot may touch **only** `plugins/<adapter>/{plugin.js,manifest.json,contract_test.json}`. Any diff touching `internal/*`, `migrations/*`, `cmd/*`, or `.github/*` exits the pilot and requires full Red/Yellow human review per `.github/CODEOWNERS`.
2. **Clean-Room Origin**: Every plugin must be 100% original JS authored strictly from public vendor API documentation — zero copied third-party GPL/AGPL code and zero external npm packages.
3. **5 Pure Hooks & 3 Host Primitives Only**: Plugins must export `manifest`, `submit`, `poll`, `cancel`, and `normalizeUsage`, interacting with external services exclusively through `host.http.request`, `host.crypto`, and `host.media.stage`.
4. **White-Label Media Custody Firewall**: Every returned image, video, or audio artifact must be staged via `host.media.stage(...)` so only `/v1/media/{id}?exp=...&sig=...` reaches customers; raw upstream vendor URLs or secrets are mechanically rejected by `pluginrt.ValidateNoUpstreamLeak`.
5. **Mandatory CI Gate**: Every `plugins/*` PR must pass `go run ./cmd/adapter-cli verify ./plugins/` and `go test -count=1 ./internal/pluginrt/... ./cmd/adapter-cli/...` before a human maintainer approves merge.
