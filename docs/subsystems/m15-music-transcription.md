# M15 · 通用音乐转录独立 API 与独立 SheetSage2 Modal 算力规格

**状态：Batches A–E 已全部完成并通过离线门禁 + Modal L4 真机闭环验收（零残留清理已核验，实测总消耗 $0.06 / $3.00 预算）**

本规格书将「通用音乐转录（Music Transcription）」落地为 RelayMux 的一等独立能力接口，首版对接独立部署的 **`sheetsage2`** Modal 算力节点，支持**外部录音直传（≤ 128 MiB）**与**平台已有音频资产引用（`audio_asset_id`）**双输入、8 项按需导出格式（合并 `analysis.json` + 独立 `abc`/`midi`/`events` 文件）、以及统一模型能力发现（`GET /v1/models` 中的 `capabilities.music_transcription`）。

全程严格遵循 [ARCHITECTURE.md](../ARCHITECTURE.md) 10 模块 L0–L5 单向 DAG、`<= 600 LOC` 生产文件棘轮、[code-standards.md](../code-standards.md) Clean-Room 版权红线、白标物理隔离、EN/ZH 100% i18n 对齐与 [AGENTS.md](../../AGENTS.md) 双轨协议宪法，**不改动 `paymux` 仓库，不阻塞现有 `/v1/audio/music`（YuE2 / ACE-Step / MiniMax）与 `/v1/audio/transcriptions`（ASR）链路**。

---

## 0. 已锁定产品与架构决策

| 决策项 | 锁定结论 | 说明 |
| :--- | :--- | :--- |
| **首个模型访问模式** | `sheetsage2` 默认 **`public`**（`commercial_use_allowed: true`） | 与已提交基线 `b07587d` 中 `yue2` 的商业上架策略一致；运营方仍可在 Admin 手动切换为 `whitelist_only`。 |
| **首版算力范围** | **Modal 优先**（独立 `sheetsage2` Artifact） | 彻底从 `yue2_music` 拆出为独立 Modal App（`art-modal-sheetsage2-v1`）；**Portable 多云版延后至 M15.2**（验收项 A9 中的 Portable 对齐随 M15.2 补齐，保留现有 YuE2 参考转谱回归）。 |
| **GPU 选型与冷启动** | **Modal `L4`（24GB，4c/16G）+ 开启 GPU Snapshot** | `MERT-v2-FullSong`（~632M）+ `SheetSage2`（~57M）总计 ~0.69B 参数（权重 ~2.76 GB，5 分钟曲目峰值显存 6–12 GB）；`L4` 原生支持硬件 BF16 + SDPA，开启 `enable_memory_snapshot=True` + `enable_gpu_snapshot=True` + `scaledown_window=15s`（`min_containers=0` 零保活费），推理硬超时放宽至 **240s**（容器超时 360s）以覆盖 300s 长音频。**不与 YuE2/ACE-Step/SeedVR2/Lokarts 合并 GPU 容器**（避免依赖版本冲突、24GB 显存 OOM 与长短任务队头阻塞）。 |
| **单文件上传上限** | **128 MiB**（`134217728` 字节，仅计文件本身） | 独立流式 multipart 通道，不放宽其他 `/v1/*` 接口的 32 MiB 上限；同步将 [deploy/nginx.conf.example](../../deploy/nginx.conf.example) 的 `client_max_body_size` 调至 `140m`（预留 multipart 表单开销）。 |
| **计费口径** | **按实际解码音频时长（`audio_ms`）计费** | 完整成功（`partial=false`）与部分导出成功（`partial=true`）均按实际解码 `duration_ms` 结算一次（防止恶意构造 ABC 失败白嫖 `beats`/`melody`/`chords`/`midi`）；推理失败、全部导出失败或成功取消 100% 退还预冻结余额。 |

---

## 1. 公共 API 契约与模型发现

### 1.1 路由清单（均复现现网 `/v1/*` 鉴权与 CORS 白名单策略）

| 操作 | 路由 | 行为与状态码 |
| :--- | :--- | :--- |
| 模型与能力发现 | `GET /v1/models` | 沿用 `access_tiers ∩ api_key_scope` 可见性规则；若模型配置了 `capabilities_json`，在 `data[]` 中输出 `capabilities` 对象。 |
| 提交转录任务 | `POST /v1/audio/music/transcriptions` | 支持 `multipart/form-data`（外部上传）与 `application/json`（资产引用）；校验通过返回 `202 Accepted` 及 `object: "audio.music.transcription"`。 |
| 查询任务与刷新链接 | `GET /v1/audio/music/transcriptions/{id}` | 返回 `200 OK` 与任务状态；完成态实时重签每个产物链接（15 分钟 TTL），7 天保留期过期返回 `media_expired: true` 与 `outputs: []`。 |
| 取消活跃任务 | `DELETE /v1/audio/music/transcriptions/{id}` | 活跃态取消返回 `200 OK`（`object: "audio.music.transcription.deleted"`, `deleted: true`）；已取消幂等返回 `200 OK`；已完成或已失败返回 `409 Conflict`。 |

- 同步向后兼容通用端点 `GET /v1/tasks/{id}` 与 `POST /v1/tasks/{id}/cancel`。
- 语音转文字继续使用 `POST /v1/audio/transcriptions`，音乐生成继续使用 `POST/GET/DELETE /v1/audio/music`，互不冲突。
- 同步更新 `internal/api/discovery.go`（`/openapi.json`、`/llms.txt`）及 `AGENTS.md` 协议清单。

### 1.2 首个模型能力声明（`GET /v1/models`）

在统一 `models` 表增量引入通用可选列 `capabilities_json`（DDL 迁移 `0013_model_capabilities.sql`，SQLite & PostgreSQL 镜像），绝不拆表。`sheetsage2` 默认发布声明：

```json
{
  "id": "sheetsage2",
  "object": "model",
  "modality": "audio",
  "capabilities": {
    "music_transcription": {
      "input_types": ["upload", "asset"],
      "audio_formats": ["wav", "flac", "mp3"],
      "max_upload_bytes": 134217728,
      "min_duration_ms": 2000,
      "max_duration_ms": 300000,
      "output_formats": ["beats", "melody", "chords", "key", "structure", "abc", "midi", "events"],
      "default_output_formats": ["beats", "melody", "chords", "key", "structure", "abc", "midi", "events"]
    }
  }
}
```

**调度前能力校验**：网关按所选模型 `capabilities.music_transcription` 严格校验：
- 模型不存在 / 未启用 / 无 `music_transcription` 能力 → `400 invalid_model`（或无权访问 `403 model_not_allowed`），不创建任务；
- 输入方式不在 `input_types` 或 `output_formats` 为空/重复/包含未声明项 → `400 unsupported_output_format` / `400 invalid_request`，不静默降级或换模型。

### 1.3 双输入规则与错误码契约

每次请求必须且仅提供一种输入（`file` 与 `audio_asset_id` 互斥；禁止远程 URL、本地路径或 Base64 内联）：

1. **外部文件上传（`multipart/form-data`）**：
   - 字段：`model`（必填文本）、`file`（必填单文件，最大 `max_upload_bytes` = 128 MiB）、`output_formats`（可选文本，合法 JSON 字符串数组）；非文件表单字段总大小限制 `<= 64 KiB`，拒绝多文件或重复 `file` 字段。
   - 必须先完成 API Key 鉴权与模型/参数基本校验，**之后才开始流式读取 `file`**。
   - **纯 Go 受理前魔数与容器预检**（保持极简网关镜像零 `ffmpeg` 依赖）：
     - 忽略客户端后缀和声明 `Content-Type`，严格按文件头真实魔数识别 WAV（`RIFF....WAVE` + `fmt `）、FLAC（`fLaC` + `STREAMINFO`）、MP3（`ID3` 或合法 MPEG Audio 帧同步头）；
     - 非支持格式 → 立即中止读取、清理临时数据、返回 `415 unsupported_audio_format`；
     - 超过 128 MiB → 立即中止读取、清理临时数据、返回 `413 file_too_large`；
     - 文件为空或 WAV/FLAC 头损坏 → `422 audio_decode_failed`；WAV/FLAC 头部可直接精确解出采样率与帧数，若超出 `[min_duration_ms, max_duration_ms]` → `422 duration_out_of_range`；
     - MP3（含 VBR）在网关拦截明显损坏头后，完整解码验证与精确时长判定在 Worker 内执行（失败时任务转 `failed`，错误码 `audio_decode_failed` / `duration_out_of_range` 并退还预冻结）。
2. **平台资产引用（`application/json`）**：
   - 字段：`model`（必填）、`audio_asset_id`（必填）、`output_formats`（可选字符串数组）。
   - 网关校验资产归属当前 `ac.User.ID`、`status == "ready"`、`expires_at > now`；**不存在、已过期或跨租户越权统一返回 `404 asset_not_found`**（零跨租户信息泄露）。
   - 不受 128 MiB HTTP 上传限制，但须受 `media_s3.max_stage_bytes`（默认 256 MiB）及模型格式、时长 `[2s, 300s]` 限制；若资产 MIME 非兼容音频格式，直接返回 `415 unsupported_audio_format`。
3. **幂等键（`Idempotency-Key`）**：
   - 范围：`api_key_id + "/v1/audio/music/transcriptions" + idempotency_key`。
   - 规范化摘要成分：`{model, sorted_output_formats, input_type, input_digest}`，其中上传取文件流式计算出的 `sha256`（完全忽略 multipart boundary、文件名与表单字段顺序），资产引用取 `audio_asset_id`。
   - 同键同摘要重放返回既有任务（不重复生成、不重复扣费）；同键异摘要返回 `409 idempotency_conflict`。

### 1.4 任务结果与 8 项通用输出契约

- 完成态 `GET /v1/audio/music/transcriptions/{id}` 返回：
  - `id`, `object: "audio.music.transcription"`, `model`, `status`, `created_at`, `completed_at`（Unix 秒）
  - `metadata`：
    - `input_type`: `"upload"` | `"asset"`（仅 `"asset"` 附带 `audio_asset_id`）
    - `duration_ms`: 整数，最终解码原始音频的精确毫秒时长（首样本为 0，保留前后静音）
    - `model_revision`: 实际权重/代码标识（白标安全版本串，不暴露私有路径/凭据）
    - `format_status`: 覆盖本次选定的全部请求值，取 `"ready"` | `"empty"` | `"failed"`
    - `format_errors`: 仅当存在 `"failed"` 项时返回，键为格式名，值为 `{code, message}`
    - `partial`: 布尔（无失败项 `false`；部分失败且仍有可交付文件 `true`；全部失败或无文件可交付则任务终态为 `failed`）
  - `outputs[]`：每个元素含 `type`（`"analysis"` | `"abc"` | `"midi"` | `"events"`）、`asset_id`、`content_type`、`url`（完整绝对签名 URL）、`expires_at`、`size_bytes`、`sha256`。
    - 前五项（`beats`、`melody`、`chords`、`key`、`structure`）按需合入单个 `type: "analysis"`（`application/json`）文件；未请求的字段省略；`empty` 项在 JSON 中保留空数组 `[]`。
    - 后三项各自独立文件：`abc`（`text/plain; charset=utf-8`）、`midi`（`audio/midi`）、`events`（`application/json`）。若未请求任何前五项，`outputs` 不含 `analysis`。
- **`analysis.json` 规范（`schema_version: "1.0"`）**：
  - 顶层含 `schema_version`, `task_id`, `duration_ms`, `model`，及按需包含的 `beats`, `downbeats_ms`, `melody`, `chords`, `key`, `structure`。
  - 时间约束：
    - `beats[]`：`{time_ms, beat_in_bar, meter}`，`time_ms` 严格递增且 `0 <= time_ms < duration_ms`；`meter` 为 `[num, den]` 或 `null`；`beat_in_bar` 从 1 起或 `null`；已识别拍位时 `downbeats_ms` 与 `beat_in_bar == 1` 的时间一致。
    - `melody[]`：`{start_ms, end_ms, midi_pitch, track}`，`0 <= start_ms < end_ms <= duration_ms`，`midi_pitch ∈ [0, 127]`，`track ∈ {"vocal", "instrumental", "unknown"}`，允许同时发声的重叠音符。
    - `chords[]` / `key[]` / `structure[]`：`{start_ms, end_ms, label}`，按 `start_ms` 升序，满足 `0 <= start_ms < end_ms <= duration_ms`。
    - 严禁以固定 BPM 等分伪造拍点或伪造置信度。

---

## 2. 系统架构与安全数据流（零大文件入库、零凭据进 JS 沙箱）

### 2.1 输入大文件流式通道与临时生命周期

为满足 RelayMux `read_only: true` 容器、单机低内存、且兼容私有网络 MinIO/S3（远端 Modal 容器无需直连客户私有 S3）的设计目标，采用 **「网关 S3 暂存 + Go 宿主直传流式提交」** 架构：

1. **强依赖 S3/R2 私有媒体托管**：未启用 `media_s3` 时，本接口在受理前直接返回 `503 media_storage_unavailable`。
2. **外部上传流式落盘与暂存**：
   - 网关使用 `os.CreateTemp("", "rm-tx-in-*")` 流式接收 `file`（硬上限 `max_upload_bytes`），同步 `sha256.New()` 算摘要 + 嗅探前 64 KiB 做纯 Go 魔数/WAV/FLAC 时长校验；
   - 校验通过后流式 `s3Client.PutObject` 写入私有隔离前缀 `tmp/transcriptions/<year>/<month>/<id>.<ext>`（**不写入客户可见 `media_assets` 表**，绝不创建公开或客户签名下载链接），并立即删除本地临时文件；
   - `async_tasks.request_json` 仅存轻量 JSON（`{input_type, input_storage_key, input_sha256, input_content_type, input_size_bytes, output_formats}` 或 `{input_type: "asset", audio_asset_id, output_formats}`），总计 `< 1 KiB`。
3. **Go 宿主受控派发（零签名 URL / S3 凭据进入 Goja JS）**：
   - 新增内置适配器 `plugins/managed-transcription/`（遵循 5 钩子契约），但大文件二进制流由 **Go 宿主传输层（`internal/multimodal`）**直接从 S3 `GetObject` 流式转发到目标 Provider 的 `POST /v1/audio/music/transcriptions`（multipart 流式上传，带 Provider Bearer 鉴权），Goja JS 仅负责校验响应 JSON、轮询状态、列出需托管的多个 `pending_media` 产物清单与计量归一化。
4. **临时输入清理与异常回收**：
   - 请求中断 / 校验失败 / 幂等命中重复请求：同步 `defer` 删除本地临时文件及孤立暂存 S3 对象；
   - 任务进入任意终态（`completed` / `failed` / `cancelled`）：主动删除 `tmp/transcriptions/...` 暂存输入对象（绝不触碰用户引用的 `audio_asset_id`）；
   - 后台周期清理器（复用 `internal/media` / `internal/multimodal` 定时协程）：记录暂存键与过期时间（默认 2 小时 TTL），自动回收进程异常崩溃遗留的暂存输入。

### 2.2 多产物逻辑类型与重签机制

- 在 `media_assets` 不改表的前提下，于 `async_tasks.result_json` 持久化有序/映射产物清单：`outputs: [{type, asset_id, content_type, size_bytes, sha256}]`。
- `GET /v1/audio/music/transcriptions/{id}` 查询时：
  - 通过 `ListMediaAssetsByTask` 获取所有未过期的 `MediaReady` 资产；
  - 按 `result.outputs` 中保存的逻辑 `type`（`analysis` / `abc` / `midi` / `events`）逐一绑定新鲜签名 URL 与 `expires_at`（彻底区分 `analysis` 与 `events` 这两个同为 `application/json` 的文件）；
  - 若任务曾有产出资产但全部超过保留期（7 天），返回 `media_expired: true` 与 `outputs: []`，保留完整 `metadata` 摘要。
- 在 `internal/media/service.go` 的 `extensionForContentType` 补齐 `application/json` → `.json`、`text/plain` → `.txt`、`audio/midi` → `.mid`（`mustForceAttachment` 保持安全白名单，不误把 JSON/MIDI/TXT 当成危险 HTML/SVG）。

### 2.3 独立 `sheetsage2` Modal Artifact 设计

新建独立制品目录 `internal/compute/artifacts/modal/sheetsage2/`（拆分为 `<= 600 LOC` 分片）并注册到 `internal/compute/artifacts/modal/catalog.json`（`slug: "sheetsage2"`, `endpoint_protocol: "/v1/audio/music/transcriptions"`, `plugin: "managed-transcription"`, `access_mode: "public"`, `commercial_use_allowed: true`）：

1. **Pure-CPU 权重下载器（`download_weights`, `gpu=None`）**：
   - 下载 `m-a-p/SheetSage2` + 锁定版本与 SHA-256 的 `m-a-p/MERT-v2-FullSong` 到共享 Volume `/models/sheetsage2/`（与 YuE2 复用同一份 Volume 权重目录，零重复下载！）。
2. **Tier-1 CPU FastAPI 网关（`web_app`, `1.0 CPU / 2048 MiB`, `min_containers=0`, `requires_proxy_auth=True`）**：
   - `GET /health`、`GET /v1/models`（零 GPU 唤醒）；
   - `POST /v1/audio/music/transcriptions`：流式接收上传音频到 `/models/sheetsage2-inputs/<job_id>.<ext>`，执行魔数 + `ffprobe` / 解码预检 + 时长 `[2s, 300s]` 校验，校验 `output_formats`，提交 Volume 后 spawn `SheetSage2Worker`，立即返回 `202`；
   - `GET /v1/audio/music/transcriptions/{job_id}`：返回任务状态、精确 `duration_ms`、`format_status`、`format_errors`、`partial`、及产物清单；
   - `GET /v1/audio/music/transcriptions/{job_id}/outputs/{kind}`（`kind ∈ {analysis, abc, midi, events}`）：流式回传对应产物并附 `Content-Type`；
   - `POST /v1/audio/music/transcriptions/{job_id}/cancel` 与 `DELETE /v1/audio/music/transcriptions/{job_id}`。
3. **Tier-2 GPU Worker（`SheetSage2Worker`, `L4` 24GB, `4.0 CPU / 16384 MiB`, `min_containers=0`, `scaledown_window=15s`, `max_containers=5`, `timeout=360s`, `SIGALRM=240s`, `ENABLE_GPU_SNAPSHOT=True`, `HF_HUB_OFFLINE=1`）**：
   - `@modal.enter(snap=ENABLE_GPU_SNAPSHOT)` 离线加载 BF16 + SDPA 模型至 CUDA，启用 GPU Snapshot 压低冷启动至秒级；
   - 推理入口：
     - 先用 `ffmpeg` 解码原音频获取精确 PCM 帧数与 `duration_ms`（保留首尾静音，首样本为 0）；
     - 执行 `self.model.transcribe(..., output_dir=scratch, melody_only=False, dtype="bf16", preset="default", max_seconds=300)`；
     - **单项容错解析与隔离导出**（在 `scratch` 清理前完成全部请求项解析，单项导出失败绝不抛弃其他可用产物）：
       - `beat.lab` + `downbeat.lab` → `beats[]` & `downbeats_ms[]`（严格单调递增、夹紧 `[0, duration_ms)`、未识别拍位/拍号置 `null`）
       - `melody_full.lab` → `melody[]`（原生轨道 `0 -> "vocal"`、`1 -> "instrumental"`、其余 `"unknown"`）
       - `chord.lab` / `key.lab` / `structure.lab` → `chords[]` / `key[]` / `structure[]`（左闭右开 `[start_ms, end_ms)`）
       - `score.abc` → `abc`（UTF-8 原文，含基础结构校验；仅在请求 `abc` 时导出并单独记录 `abc_export_failed`）
       - `transcription.mid` → `midi`（校验 MThd 魔数）
       - `events.json` → `events`（校验合法 JSON 原样导出）
     - 写出已通过校验的产物到 `/models/sheetsage2-outputs/<job_id>/`，提交 Volume，并在 `finally` 中无条件清理 `/models/sheetsage2-inputs/<job_id>.<ext>`。

---

## 3. 分批实施计划（适合 `$cto` / Codex 逐批推进与验收）

### Batch A · 领域模型、DDL 迁移与模型能力发现（L0–L2）
- 新增镜像 DDL 迁移 `migrations/sqlite/0013_model_capabilities.sql` 与 `migrations/postgres/0013_model_capabilities.sql`：为 `models` 表增加 `capabilities_json TEXT NOT NULL DEFAULT '{}'`（向后兼容旧库）。
- 扩展 `domain.Model`（`CapabilitiesJSON`）及类型化校验结构 `domain.MusicTranscriptionCapabilities`；更新 `internal/store/catalog.go`、`internal/api/admin_catalog_handlers.go` 与 `internal/api/dataplane.go`（`GET /v1/models` 增量输出 `capabilities`）。
- 补齐 `internal/media/service.go` 扩展名映射（`.json`/`.txt`/`.mid`）与暂存输入对象存储/清理辅助方法（`StageTransientInput` / `DeleteTransientInput` / TTL 回收，不污染客户 `media_assets` 表）。
- 更新 `deploy/nginx.conf.example`：`client_max_body_size 140m;`。
- **验收**：SQLite + PG 迁移单测、`GET /v1/models` 能力发现与可见性过滤单测。

### Batch B · 音乐转录适配器与多模态大文件/多产物引擎（L4）
- 新增内置适配器 `plugins/managed-transcription/{manifest.json,plugin.js,contract_test.json}`：
  - 声明端点 `["/v1/audio/music/transcriptions"]`，支持轮询、取消、`audio_ms` 用量归一化、以及多文件 `pending_media`（带显式 `output_type`: `analysis` / `abc` / `midi` / `events`）。
- 扩展 `internal/pluginrt` & `internal/multimodal`：
  - 支持 Go 宿主将 `input_storage_key`（暂存上传或已验权 `audio_asset_id`）直接从 S3 流式 multipart 派发给上游 Provider（Goja JS 不接触二进制与 S3 凭据）；
  - 支持 `pending_media` 多文件并行/顺序托管入库并保留每个 `asset_id` 对应的逻辑 `type` 至 `result.outputs`；
  - 终态（`completed`/`failed`/`cancelled`）自动删除暂存 S3 输入（严禁误删用户 `audio_asset_id`），并按真实 `duration_ms` 执行 `audio_ms` 原子结算（`partial=true` 同样按实际解码时长结算）。
- **验收**：`go run ./cmd/adapter-cli verify ./plugins/`（29/29 PASS）；`internal/multimodal` 完整/部分失败/全失败/超时/取消/防误删资产单测。

### Batch C · 转录 HTTP 入口、流式上传预检、幂等与投影接口（L5）
- 新增 `internal/api/music_transcription_handlers.go`（严格 `<= 600 LOC`）：
  - `POST /v1/audio/music/transcriptions`：鉴权 → 能力校验 → 双输入互斥检查 → 流式 128 MiB 接收 + 纯 Go 真实魔数/WAV/FLAC 时长预检 + 流式 SHA-256 → 规范化幂等键（忽略 multipart boundary/文件名/字段顺序）→ 暂存输入或验权资产（越权/过期统一 `404 asset_not_found`）→ 预冻结 + 返回 `202`；
  - `GET /v1/audio/music/transcriptions/{id}`：校验归属与端点，按逻辑 `type` 实时重签每个产物 URL（15 分钟 TTL），7 天超期返 `media_expired: true` 与 `outputs: []`；
  - `DELETE /v1/audio/music/transcriptions/{id}`：活跃取消 `200` + 退预冻结、重复取消幂等 `200`、终态 `409`。
- 更新 `internal/api/server.go`、`internal/api/discovery.go`（OpenAPI + `llms.txt`）、`internal/api/cors.go` 验证 `/v1/audio/music/transcriptions*` 跨域上传/轮询/取消。
- 补齐 Admin 发布抽屉 `web/src/apps/admin/ComputeDeployDrawer.tsx` 对 `sheetsage2`（默认 `public` + `audio_ms` 计费 + 自动写入默认 `capabilities.music_transcription`）的支持及 EN/ZH i18n。
- **验收**：完整 loopback HTTP 矩阵测试，覆盖需求文档验收项 **A1–A8**（含 > 32 MiB 合法 WAV 上传、伪造后缀 `415`、超 128 MiB `413`、损坏/超时长 `422`、跨租户资产 `404`、只支持 `beats` 的 mock 测试适配器能力拒收、部分成功 `partial=true` 正常结算、同键换 boundary 幂等与换文件 `409`、浏览器 CORS + 链接重签 + 过期）。

### Batch D · 独立 `sheetsage2` Modal Artifact 与离线契约验证
- 新建 `internal/compute/artifacts/modal/sheetsage2/`（`01_runtime.py` 等分片，每片 `<= 600 LOC`）并在 `internal/compute/artifacts/modal/catalog.json` 注册 `art-modal-sheetsage2-v1`（`L4` 24GB, `4c/16G`, **GPU Snapshot 开启**, `scaledown_window=15s`, `SIGALRM=240s`, `timeout=360s`, `access_mode: "public"`, `commercial_use_allowed: true`）。
- 完整实现 `beat.lab` / `downbeat.lab` / `melody_full.lab` / `chord.lab` / `key.lab` / `structure.lab` / `score.abc` / `transcription.mid` / `events.json` 到通用契约的映射、边界钳位与单项导出容错。
- 扩展 `scripts/compute/check-modal-artifacts.py` 与 `internal/compute/m8_pins_test.go`：离线验证 `sheetsage2` 拼装、GPU Snapshot 声明、`HF_HUB_OFFLINE=1` 守卫、以及 8 项解析映射（含前置静音、弱起、变拍、空旋律、ABC 导出失败降级为 `partial=true`）。
- 回归验证现有 `yue2_music` 参考音频转谱、`/v1/audio/music` 和 `/v1/audio/transcriptions` 零回退。

### Batch E · Modal 真机闭环验收（需人工授权预算后执行）
- 严格遵循工作区云计算两级清理与 `>= 120s` 弹性账单看门狗规则：
  1. 复用共享 Volume 预热/核验 `SheetSage2` + `MERT-v2-FullSong` 权重（零 GPU 下载）；
  2. 部署独立 `rm-sheetsage2` Modal App，实测 GPU Snapshot 冷/热启动耗时、峰值 VRAM、300s 长曲目推理耗时；
  3. 用真实测试音频（含前置静音、弱起/变拍、纯器乐、人声双声部，覆盖 WAV/FLAC/MP3 及 > 32 MiB WAV）端到端通过 RelayMux 网关跑通 `upload` 与 `audio_asset_id` 双输入、8 项产出校验、时间轴误差人工抽查记录、计费账本对账与 CORS 跨域直读；
  4. 产出 2 份脱敏联调样例（完整成功 + 部分导出失败）及 OpenAPI 更新记录。

---

## 4. 验收门禁与非目标

### 通过门禁
- 后端：`gofmt` 零差异、`linux/amd64` + `windows/amd64` `go vet` 零告警、`go test -count=1 ./...`（含 `internal/archtest` DAG & `<= 600 LOC` 棘轮）与 PG16 parity 测试全绿、`go run ./cmd/adapter-cli verify ./plugins/` 全部通过。
- 前端：`typecheck`、`lint`、`test:eslint-rules`、`check:loc`、`check:i18n`、`build`、`check:whitelabel` 全绿。
- 契约验收：对照需求单 **A1–A8** 全项通过；现有 `/v1/audio/music`（含 YuE2 参考转谱）与 `/v1/audio/transcriptions` 零回归。

### 明确非目标（本期不做）
- Portable（RunPod / Dedicated）多云版 `sheetsage2` 独立转录（延后至 **M15.2**）；
- 音源分离、鼓组分类、歌词识别或音游谱面生成规则；
- 远程 URL、本地路径或 Base64 内联作为转录输入；
- 任何与 `yue2` / `ace-step-1-5` / `seedvr2` / `lokarts-cv-onnx` 混装的 GPU 容器合并。

---

## 5. Batch E 真机闭环验收记录（Modal L4 + GPU Snapshot）

- **测试时间**：2026-12-23（测试入口：`go test -tags modal_live -v -count=1 -run TestM15SheetSage2ModalLiveBatchE ./internal/api/...`，测试代码：[internal/api/m15_modal_live_test.go](../../internal/api/m15_modal_live_test.go)）。
- **算力规格**：`art-modal-sheetsage2-v1`（独立 Modal App `rm-sheetsage2`，Tier-1 CPU `web_app` + Tier-2 `L4` 24GB / 4c / 16G + `enable_memory_snapshot=True` + `enable_gpu_snapshot=True` + `scaledown_window=15s` + `HF_HUB_OFFLINE=1` + `SIGALRM=240s`）。
- **权重复用与部署**：复用 `relaymux-shared-models` 已有 `/sheetsage2/SheetSage2` 与 `/sheetsage2/MERT-v2-FullSong`（`0 B` 重复下载），CPU 核验 + `modal deploy` 总耗时 **83.3s**；CPU-only `HealthCheck` 耗时 **4.54s**（`gpu_awakened: false`）；显式发布 `sheetsage2`（`access_mode: public`、`billing_mode: items`、`audio_ms` 零售 `10,000 micro/s`、成本 `2,000 micro/s`），`GET /v1/models` 正确返回 `capabilities.music_transcription`。

### 5.1 真机 5 组音频实测矩阵（全链路走 RelayMux 网关、S3 托管、CORS 与账本）

| 用例 | 输入方式与格式 | 体积 / 时长 | 端到端总耗时 | Worker 推理 / 容器耗时 | 峰值 VRAM / Host RSS | 状态与产出 | 扣费（micro） |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **Case 1**（冷启动 + GPU Snapshot 构建） | `upload` · WAV（2.0s 前置静音 + 弱起 + 旋律/和弦） | 1.59 MB / 18.0s | 40.09s（提交 65ms） | 首启模型加载 14.25s + 推理 | ~2.1 GiB | `completed`, `partial=false`, `[analysis, abc, midi, events]` | `180,000` |
| **Case 2**（等待 28s 缩容后 GPU Snapshot 恢复） | `upload` · FLAC（纯器乐） | 150 KB / 12.0s | **12.01s**（提交 5ms） | **Snapshot 恢复 ~2s**，`infer_s=1.65s`, `wall_s=3.27s` | `2090 / 2142 MiB` | `completed`, **`partial=true`**（`abc_export_failed`），`[analysis, midi, events]` 均完整 | `120,000` |
| **Case 3**（资产引用 + 热容器） | `audio_asset_id` · MP3（双声部） | 282 KB / 14.0s | 12.01s（提交 1ms） | `infer_s=3.75s`, `wall_s=5.54s` | `2080 / 2142 MiB` | `completed`, `partial=false`, `[analysis, abc, midi, events]`，原资产零误删 | `140,000` |
| **Case 4**（> 32 MiB 流式上传 + 300s 满长曲目） | `upload` · WAV（5 分钟） | **52.92 MB** / **300.0s** | **58.26s**（网关接收 231ms，上游流式传输 22.0s） | `infer_s=23.21s`, `wall_s=24.96s`（远低于 240s 熔断） | **`2080 / 2164 MiB`** / **`5.61 GiB`** | `completed`, **`partial=true`**（`abc_export_failed`），`[analysis, midi, events]`（601 beats / 601 notes / 151 chords） | `3,000,000` |
| **Case 5**（4s 近静音极简音频） | `upload` · WAV | 353 KB / 4.0s | 8.01s（提交 4ms） | `infer_s=1.00s`, `wall_s=2.88s` | `2090 / 2140 MiB` | `completed`, `partial=false`, `melody: "empty"` (`melody: []`) | `40,000` |

### 5.2 时间轴误差抽查、账本对账与真机发现的 3 项即时加固
- **时间轴与乐理抽查（Case 1）**：合成基准含严格 `2000ms` 前置静音 + `G4 (67)` 弱起 + `C-Am-F-G` 進行与 `C5-D5-E5-C5 / A4-B4-C5-A4 / F4-G4-A4-F4 / G4-A4-B4-G4` 旋律。真机产出：`chords` 在 `10–2000ms` 标为 `"N"`，首音符精准落在 **`start_ms: 2000`, `midi_pitch: 67`（零偏移）**，`key: C:major`，全部主旋律音高、和弦进行与 `Q:1/4=120` 节拍网格完全吻合。
- **账本与 S3 对账**：测试客户初始余额 `50,000,000 micro`，5 笔精确扣费合计 `3,480,000 micro`（含两笔 `partial=true` 单次按实际 `audio_ms` 结算），终态 `balance_micro = 46,520,000`、`held_micro = 0`、`debt_micro = 0`；暂存上传 `tmp/transcriptions/*` 终态清零，`audio_asset_id` 客户资产完整保留；`/v1/audio/music/transcriptions*` 与 `/v1/media/{id}` CORS 跨域校验全通。
- **真机发现并已离线闭环修复的 3 项问题**：
  1. `scripts/compute/relaymux-modal-runner.py`（及内嵌副本）：`egress_mode == "direct"` 时显式注入 `NO_PROXY=*` / `no_proxy=*`，避免 Windows/macOS 系统代理劫持 Modal CLI gRPC 连接。
  2. `internal/multimodal/media_stage.go` + `internal/multimodal/transcription.go`：托管 `analysis.json` 时将上游内部 `task_id` / `model` 强制改写为 RelayMux 公网 `task.ID` / `task.ModelID`，消除产物 JSON 内上游 job ID 白标泄露（已补单测回归）。
  3. `internal/compute/artifacts/modal/sheetsage2/03_worker_and_web.py`：FastAPI `async def` 路由内的 `jobs_dict` / `weights_vol` / `spawn` 切换为 Modal `.aio()` 异步接口，消除 `AsyncUsageWarning`；同步修复 `m15_modal_live_test.go` 中 `st.Close()` 与 `DrainAndStop` 的 `t.Cleanup` LIFO 顺序。

### 5.3 零残留清理与实测账单核验
- **清理动作**：停止 `rm-sheetsage2`（所有历史 app 均为 `stopped`, `tasks: 0`）、删除临时 Secret `rm-auth-rm-sheetsage2`、临时 Dict `rm-sheetsage2-jobs`、临时 Proxy Token `rm-sheetsage2-edge` 及 `relaymux-shared-models` 下的临时测试目录 `sheetsage2-inputs` / `sheetsage2-outputs`；**完整保留共享 Volume `relaymux-shared-models` 与 `/sheetsage2` 权重**。
- **独立核验**：`modal app list --json` 零运行实例，`secret list` / `dict list` / `workspace proxy-tokens list` 均为空数组 `[]`，`modal volume ls relaymux-shared-models` 无 `sheetsage2-inputs` / `sheetsage2-outputs`。
- **实测费用**：Modal `billing summary --json` 基线 `metered_cost: $5.196101` → 终态 `$5.256120`，**净消耗 `$0.0600` USD**（`deployed_apps: +$0.0614`, `ephemeral_apps: +$0.0024`, `volumes: +$0.0000`, `billed_cost: $0.00`），仅为 `$3.00` 授权预算的 **2.0%**。

### 5.4 脱敏联调样例（均来自 Batch E 真机响应）

#### 样例 1：完整成功（`partial=false`，4 类产物）
```json
{
  "id": "tsk_a8e647c747c61ab5b235ce7d",
  "object": "audio.music.transcription",
  "model": "sheetsage2",
  "status": "completed",
  "created_at": 1798023403,
  "completed_at": 1798023441,
  "metadata": {
    "duration_ms": 18000,
    "input_type": "upload",
    "model_revision": "sheetsage2-mertv2-v1",
    "partial": false,
    "format_status": {
      "beats": "ready",
      "melody": "ready",
      "chords": "ready",
      "key": "ready",
      "structure": "ready",
      "abc": "ready",
      "midi": "ready",
      "events": "ready"
    }
  },
  "outputs": [
    {
      "type": "analysis",
      "asset_id": "med_cccb42d02ff22f505c8e39a8",
      "content_type": "application/json",
      "size_bytes": 5583,
      "sha256": "8de1117086695daf43f138fe6b89fb682ca9f8407dc5b1132f1f004f5271d35e",
      "expires_at": 1798024343,
      "url": "https://api.example.com/v1/media/med_cccb42d02ff22f505c8e39a8?exp=1798024343&sig=[redacted]"
    },
    {
      "type": "abc",
      "asset_id": "med_8dbed70c9da61c6bc7014667",
      "content_type": "text/plain; charset=utf-8",
      "size_bytes": 375,
      "sha256": "95bd20e014bd751dc645c4d1de544ba0e4bcce6c96117f81e14be8f645e14016",
      "expires_at": 1798024343,
      "url": "https://api.example.com/v1/media/med_8dbed70c9da61c6bc7014667?exp=1798024343&sig=[redacted]"
    },
    {
      "type": "midi",
      "asset_id": "med_da2f2b2f1f400345e872b444",
      "content_type": "audio/midi",
      "size_bytes": 614,
      "sha256": "5b2843d74dbdd922b576386c95ef7d95ccc10161fa07708667bcb277a6ba72fb",
      "expires_at": 1798024343,
      "url": "https://api.example.com/v1/media/med_da2f2b2f1f400345e872b444?exp=1798024343&sig=[redacted]"
    },
    {
      "type": "events",
      "asset_id": "med_bd272686c6cd93e564f0067e",
      "content_type": "application/json",
      "size_bytes": 24446,
      "sha256": "65d0a09b9fefae265c00b0229211cf772fdc91091c5720e746a3144b45afe12f",
      "expires_at": 1798024343,
      "url": "https://api.example.com/v1/media/med_bd272686c6cd93e564f0067e?exp=1798024343&sig=[redacted]"
    }
  ]
}
```

#### 样例 2：部分导出失败（`partial=true`，ABC 量化失败但其余 3 类产物完整存活且按实测 `audio_ms` 结算）
```json
{
  "id": "tsk_2aecf51a94d8528f524e5d95",
  "object": "audio.music.transcription",
  "model": "sheetsage2",
  "status": "completed",
  "metadata": {
    "duration_ms": 12000,
    "input_type": "upload",
    "model_revision": "sheetsage2-mertv2-v1",
    "partial": true,
    "format_status": {
      "beats": "ready",
      "melody": "ready",
      "chords": "ready",
      "key": "ready",
      "structure": "ready",
      "abc": "failed",
      "midi": "ready",
      "events": "ready"
    },
    "format_errors": {
      "abc": {
        "code": "abc_export_failed",
        "message": "Ins: MIDI note pitch=67 at 11.990104-12.000000 cannot be represented on the decoded subbeat grid"
      }
    }
  },
  "outputs": [
    {
      "type": "analysis",
      "asset_id": "med_[redacted_analysis]",
      "content_type": "application/json",
      "size_bytes": 4016,
      "url": "https://api.example.com/v1/media/med_[redacted_analysis]?exp=1798024383&sig=[redacted]"
    },
    {
      "type": "midi",
      "asset_id": "med_[redacted_midi]",
      "content_type": "audio/midi",
      "size_bytes": 439,
      "url": "https://api.example.com/v1/media/med_[redacted_midi]?exp=1798024383&sig=[redacted]"
    },
    {
      "type": "events",
      "asset_id": "med_[redacted_events]",
      "content_type": "application/json",
      "size_bytes": 17431,
      "url": "https://api.example.com/v1/media/med_[redacted_events]?exp=1798024383&sig=[redacted]"
    }
  ]
}
```
