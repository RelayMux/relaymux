# RelayMux Multimodal Plugins (`plugins/*`) & Supervised PR Pilot Rules

First-wave Goja adapter plugins embedded into the single static RelayMux binary:

| Plugin ID | Modality | Mode | Endpoints |
| :--- | :---: | :---: | :--- |
| `openai-images` v1.2.1 | `image` | Sync | `/v1/images/generations`, `/v1/images/edits` |
| `openai-videos` v1.0.0 | `video` | Async (6-state) | `/v1/videos`, status, content and cancellation |
| `fal-video` | `video` | Async (6-state) | `/v1/videos` |
| `kling-video` | `video` | Async (6-state + HS256 JWT) | `/v1/videos` |
| `openai-audio` | `audio` | Sync | `/v1/audio/speech`, `/v1/audio/transcriptions`, `/v1/audio/translations` |
| `managed-speech` | `audio` | Async (6-state + pure validate) | `/v1/audio/speech` (Modal managed TTS workers such as `voxcpm2`, `indextts25`) |
| `managed-dubbing` | `video` | Async (6-state + pure validate) | `/v1/videos/dubbing` (Modal `video-dub-media`: L4 `prep` + pure-CPU `mix`; `video-lipsync-tbdub`: L40S Apache-2.0 TBDub V1.1 `lipsync`) |
| `volcengine-image` | `image` | Sync | `/v1/images/generations`, `/v1/images/edits` |
| `volcengine-video` | `video` | Async (6-state) | `/v1/videos`, status and content |
| `volcengine-audio` | `audio` | Async (long submit) | `/v1/audio/generations` |

## P1 routes

| Plugin IDs | Configure the upstream model and route |
| :--- | :--- |
| `dashscope-image`, `dashscope-video`, `dashscope-audio` | Use the account's regional Model Studio endpoint. Image and video jobs use the Task API. The audio route accepts CosyVoice or Qwen TTS and Paraformer ASR. Multipart recordings use the provider's temporary OSS upload policy. |
| `minimax-image`, `minimax-video`, `minimax-audio` | Use the region's MiniMax API endpoint and select the appropriate image, Hailuo video, T2A, or music model. Videos resolve the returned file ID before staging. |
| `kling-image`, `kling-video` | Set the credential as `access_key:secret_key` for HS256. Video routes may select `text2video`, `image2video`, or `omni-video` via the `operation` route setting. |
| `fal-image`, `fal-video`, `fal-audio` | Use the fal queue endpoint. The upstream model identifies the submit path. Set `queue_model` if the status and cancellation base differs from the first two segments. |
| `vidu-video` | Set the native Vidu model, and optionally choose `text2video`, `img2video`, `start-end2video`, or `reference2video` via `operation`. |
| `runware-image`, `runware-video` | Set the Runware model ID. Image routes may select `upscale` or `layered` via `operation`. Supplier cost is parsed as integer micro-units in adapter usage. Retail charges use the route's price book. |
| `elevenlabs-audio` | Set the synthesis, Scribe, or sound model on the matching route. `voices` maps customer aliases to approved voice IDs. Only operator routes with `allow_voice_cloning: true` can create a clone or use an unlisted voice ID. |
| `gemini-image`, `gemini-video` | Use the Developer API endpoint and key. Imagen uses `:predict`, Gemini image models use `:generateContent`, and `gemini-video` supports the Veo `:predictLongRunning` contract with same-origin authenticated custody. Google lists Veo 3.1 Preview as shut down on the Developer API. The adapter verifies the documented Veo wire contract offline. Use the provider's model availability information when enabling a route. [Google video documentation](https://ai.google.dev/gemini-api/docs/video) |

For `/v1/rerank`, register a `rerank` catalog model with a `documents` item or another explicitly reported meter. Select `rerank_format: "cohere"` with the provider's v1 or v2 prefix, or `rerank_format: "dashscope"` with `/api/v1`. Jina and SiliconFlow use the flat request with the v1 prefix.

On an existing database, open **Adapters & Tasks** in Admin and publish `openai-images` v1.2.1 using the adapter update operation. Use the same operation for stored `openai-audio`, `fal-video`, and `kling-video` bundles. Startup seeds missing bundles, including `openai-videos` v1.0.0, and preserves stored versions. Use `per_token` for token-priced image models or the `images` meter for per-image retail pricing.

For OpenAI-compatible video, bind `openai-videos` to a video model route with the provider's base URL and API key. Set `path_profile` to `openai_videos` (default), `videos_generations`, or `video_generations` to select the submit path. Status, cancellation, and content use the `/videos/{id}` resource. Completed videos are staged from a direct link or from the provider's authenticated `/content` endpoint.

The adapter CLI verifies the fixture set. Run `go test -count=1 -run TestP1BuiltinPluginLoopbackMatrix ./cmd/adapter-cli` for local HTTP contracts and `go test -count=1 -run '^TestP1' ./internal/api` for gateway settlement, upload formats, task, and custody checks.

## Configure and verify Ark routes

1. Set the Provider base URL to `https://ark.cn-beijing.volces.com/api/v3` in Admin. Store your own Ark key in the Provider API key field. For Ark Chat, Responses, and Embeddings set `outbound_profile: {"path_mode":"prefix","version_prefix":"/api/v3"}` and use the corresponding protocol and model modalities.
2. Create public catalog models and map each to its Ark model or endpoint ID. Bind Seedream to `volcengine-image`, Seedance to `volcengine-video`, and Seed Audio 1.5 to `volcengine-audio`. Enable private media storage. Use item pricing with the applicable `images`, `output_tokens`, `output_video_ms`, or `audio_ms` meters. Seed Audio customer billing uses `final_duration_ms` when supplied, then `duration_ms`.
3. Use a RelayMux client key for calls to the gateway. Seedream accepts one or several reference images through JSON or multipart edits. A mask request requires an adapter with mask support. Seedance returns a video ID for GET status and GET/HEAD content. DELETE cancels active queued work when Ark acknowledges it. Seed Audio returns a task ID for polling `GET /v1/tasks/{id}`. Use native `content[].role` values to select reference audio/video, stem separation, or translation. Speech through `openai-audio` returns audio bytes by default and a signed RelayMux media URL with explicit `Accept: application/json`.
4. Run `go test -count=1 -run TestArk ./internal/api` and `go run ./cmd/adapter-cli verify ./plugins/` for loopback verification. To exercise your own Ark account, submit one small request per enabled route and retrieve the hosted result. Ark bills inference requests according to your account and model. [Ark image generation](https://docs.volcengine.com/docs/ark/image-generation-api), [Ark video generation](https://docs.volcengine.com/docs/ark/video-generation-tutorial), [Seed Audio 1.5](https://console.volcengine.com/ark/region:cn-beijing/docs/seed-audio-1-5).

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
