# 音乐生成 API 开发者接入指南（`/v1/audio/music` · YuE2）

> **适用对象**：音游客户端/后端开发者与多模态业务接入方
> **接口状态**：已上线商业开放版本（标准 API Key 调用、按音频时长或按次商业计费、支持异域浏览器直连与链接自动重签）

---

## 1. 架构分工与能力边界

平台提供**通用、可复用的多模态音乐生成能力**，明确以下职责边界：

| 能力项 | 责任方 | 当前状态 | 说明 |
| :--- | :---: | :---: | :--- |
| `POST /v1/audio/music`（Bearer 鉴权、`Idempotency-Key`、`202` 异步提交） | **平台** | **已上线** | 开放标准 API Key 调用；同 Key + 同 `Idempotency-Key` + 同请求体返回既有任务不重扣；同键异体返回 `409 Conflict`。 |
| `GET /v1/audio/music/{id}` 与 `DELETE /v1/audio/music/{id}` | **平台** | **已上线** | 统一 `object: "audio.music"` 与 Unix 秒级时间戳契约；同时向后兼容 `GET /v1/tasks/{id}` 与 `POST /v1/tasks/{id}/cancel`。 |
| `cot=full / melody / off`、自定义 `abc` 原样回填与完整生成参数 | **平台** | **已上线** | Modal 与 Portable 双引擎行为对齐。 |
| `metadata.abc_score` + `metadata.score_status`（5 态） | **平台** | **已上线** | 持久化在任务结果中，刷新页面可复查；`ready` / `disabled` / `missing` / `truncated` / `invalid` 五态明确区分。 |
| `metadata.duration_ms`（真解码采样帧精确时长） | **平台** | **已上线** | 基于最终交付音频文件解码后的真实 PCM 采样帧数计算，非 MP3 容器头估算。 |
| 短时签名免密钥音频分发 + 重查自动重签 + 保留期过期提示 | **平台** | **已上线** | 单次签发默认 15 分钟有效；7 天保留期内重查任务自动刷新绝对 URL；超期返回 `media_expired: true` 且不吐失效链接。 |
| 浏览器跨域（CORS：`OPTIONS` 预检 + `/v1/media/{id}` 跨域读） | **平台** | **已上线** | 仅对 `/v1/*` 生效（支持 `Authorization`、`Content-Type`、`Idempotency-Key`）；媒体端返回 `Content-Type` 与 `Accept-Ranges: bytes`。 |
| `reference_audio` 参考音频转谱引导（inline base64，≤ 10 MiB） | **平台** | **已上线** | 仅支持内联 base64 / data URI（双端统一禁 `reference_audio_url`）。 |
| 节拍追踪（`beats_ms` / `downbeats_ms`）、`score_beat_index`、逐音符对齐、鼓组事件、自动制谱、难度映射、判定与评分 | **音游侧** | **不纳入生成主链路** | 一次生成、按需复用：音游侧基于平台交付的 `wav`/`flac` 音频与 `abc_score` 在自有后端或前端独立迭代对齐与制谱算法，避免每次调参都重新付费生成音频。 |

---

## 2. 鉴权、计费与浏览器跨域（CORS）

### 2.1 鉴权与商业计费
- **开放调用**：`yue2` 已开放标准商业调用（默认 `public` 模式，支持通配符 `*` 或含 `yue2` 范围的普通虚拟 API Key；运营商也可按需在后台单独配置为白名单模式）。
- **请求头**：所有 `/v1/audio/music*` 与 `/v1/tasks/*` 接口均通过 `Authorization: Bearer <API_KEY>` 鉴权。
- **计费与预扣机制**：
  - 平台支持 **按实际解码音频秒数（`audio_ms`，默认推荐）** 或 **按次（`per_call`）** 两种商业计费模式。
  - 提交任务时，按请求 `duration`（兼容 `seconds` / `duration_seconds`；未传时按默认 **60 秒** 估算）进行余额预冻结；任务终态完成时按**最终交付音频的真实解码毫秒数 `duration_ms`** 多退少补；若任务 `failed` 或 `cancelled`，**100% 退还预冻结金额**。
- **前端密钥安全建议**：浏览器原型联调可直接配置 CORS 白名单使用受限预算/限频 Key；正式上线建议由游戏后端代为签发任务或代理 `/v1/audio/music` 请求，**切勿向媒体签名链接 `/v1/media/{id}` 附带 `Authorization` 头**。

### 2.2 幂等保障（`Idempotency-Key`）
建议每次点击“生成”都生成唯一 UUID 作为 `Idempotency-Key`：
- 相同 API Key + 相同 `Idempotency-Key` + **相同请求体**：返回 `202 Accepted` 及**既有任务投影**（若任务已完成，直接返回含最新绝对 URL 的完整结果，不重复生成、不重复扣费）。
- 相同 API Key + 相同 `Idempotency-Key` + **不同请求体**：返回 `409 Conflict`。

### 2.3 浏览器 CORS 行为
- 平台数据面（`/v1/*`、`/v1beta/*`、`/v2/*`）**默认开箱放开跨站 CORS（`Access-Control-Allow-Origin: *`）**，支持标准 `http(s)://` 及主流浏览器扩展来源；控制面 `/api/v1/*` 永远禁止跨站 CORS 且绝不输出 `Access-Control-Allow-Credentials: true`。企业/私有化部署如需收窄来源或关闭跨站 CORS，可通过启动环境变量 `RELAYMUX_CORS_ALLOWED_ORIGINS` 配置指定 Origin 列表或设为 `none`。
- 放行来源的请求对 `/v1/*` 返回：
  - `Access-Control-Allow-Origin: *`（配置了精确白名单时返回匹配 `<origin>`），**绝不返回 `Access-Control-Allow-Credentials: true`**。
  - API 端点（`/v1/audio/music*`、`/v1/tasks/*`）`OPTIONS` 预检返回 `204 No Content`：
    - `Access-Control-Allow-Methods: GET, POST, DELETE, HEAD, OPTIONS`
    - `Access-Control-Allow-Headers: Authorization, Content-Type, Accept, X-API-Key, anthropic-version, x-goog-api-key, HTTP-Referer, X-Title, X-Requested-With, Idempotency-Key, X-RelayMux-Zone, Session-Id, X-Session-Id, X-Session-Affinity, X-Conversation-Id`
  - 媒体端点（`/v1/media/{id}`）`OPTIONS` 返回 `204`（允许 `GET, HEAD, OPTIONS` 及 `Range, Content-Type`），`GET`/`HEAD` 同时返回 `Content-Type`、`Accept-Ranges: bytes` 与 `Access-Control-Expose-Headers: X-RelayMux-Request-Id, Content-Type, Content-Length, Content-Range, Accept-Ranges`，可直接用于 `fetch()`、`Audio` 标签及 `AudioContext.decodeAudioData()`。

---

## 3. 接口契约（与线上代码 100% 一致）

### 3.1 提交生成任务：`POST /v1/audio/music`

#### 请求体（`Content-Type: application/json`，最大 32 MiB）

| 字段 | 类型 | 必填 | 默认值 | 说明 |
| :--- | :--- | :---: | :--- | :--- |
| `model` | `string` | 是 | — | 填 `yue2`（以平台目录实际发布模型 ID 为准）。 |
| `prompt` | `string` | 与 `lyrics` 二选一 | — | 风格/编曲描述（兼容别名 `style`、`tags`，最长 2000 字符）。 |
| `lyrics` | `string` | 与 `prompt` 二选一 | — | 歌词文本（最长 8192 字符）；纯器乐可省略并设 `instrumental: true`。 |
| `instrumental` | `boolean` | 否 | `false` | 是否纯器乐（兼容别名 `is_instrumental`，两者同时传入且取值冲突时返回 `400`）。若未传 `lyrics`，自动按纯器乐处理。注意：`yue2` 原生权重偏重人声歌曲，尤其在 `cot: "full"` 下仍可能在中段漏出人声；对“严格零人声”的纯器乐/游戏 BGM 场景推荐使用 `ace-step-1.5`。 |
| `duration` | `number` | 否 | `60` | 目标时长（秒），范围 `[10, 300]`（兼容别名 `seconds`、`duration_seconds`）。 |
| `bpm` | `integer` | 否 | 自动 | 目标速度，范围 `[30, 300]`。 |
| `key_scale` | `string` | 否 | 自动 | 调性，如 `C major`、`A minor`、`Am`、`F# minor`。 |
| `vocal_language` | `string` | 否 | `unknown` | 语种：`zh`、`yue`、`en`、`ja`、`ko`、`es`、`fr`、`de`、`it`、`pt`、`ru`。 |
| `audio_format` | `string` | 否 | `mp3` | `mp3`、`wav`、`flac`（48kHz 立体声）。**音游精确对拍强烈建议传 `wav` 或 `flac`**（零 MP3 编码前置延迟）。 |
| `cot` | `string` | 否 | `full` | 乐谱推理模式：`full`（双声部完整谱）、`melody`（主旋律谱）、`off`（跳过乐谱直出音频）。 |
| `abc` | `string` | 否 | — | 自定义 ABC 乐谱输入（兼容别名 `abc_score`，最长 32768 字符；需 `cot` 为 `full` 或 `melody`；禁止 `%%` 指令）。 |
| `include_abc_score` | `boolean` | 否 | `cot != "off"` | 是否在完成态 `metadata.abc_score` 返回乐谱原文。 |
| `reference_audio` | `string` | 否 | — | **可选参考音频引导**（经内部转谱生成 ABC 乐谱引导作曲，不克隆人声）。仅支持 **inline base64 或 `data:audio/<mime>;base64,...`**，原始音频上限 **10 MiB**；要求 `cot` 为 `full` 或 `melody`，且**不可与 `abc`/`abc_score` 同时传入**。**不支持 `reference_audio_url`**（传入将被拒绝）。 |
| `seed` | `integer` | 否 | 随机 | 随机种子（`>= 0` 固定，`-1` 随机）。 |
| `cfg_scale` | `number` | 否 | 模型默认 | 引导强度，范围 `[0.0, 5.0]`。 |
| `ode_steps` | `integer` | 否 | `32` | 采样步数，范围 `[8, 64]`。 |
| `abc_max_tokens` | `integer` | 否 | ≤90s 为 `2048`，否则 `4096` | 乐谱最大生成 token 数，范围 `[64, 4096]`。 |

#### 响应（`202 Accepted`）

```json
{
  "id": "tsk_01j...",
  "object": "audio.music",
  "model": "yue2",
  "status": "queued",
  "created_at": 1766450000
}
```

---

### 3.2 查询任务状态与结果：`GET /v1/audio/music/{id}`

> 同时兼容通用端点 `GET /v1/tasks/{id}`（含同款实时重签绝对 `url` / `outputs[]` / `media_expired` 字段与旧版 `result` 字段）。建议客户端每 **3–5 秒** 轮询一次。

#### 6 态任务状态机

| `status` | 类别 | 客户端处理建议 |
| :--- | :---: | :--- |
| `queued` | 非终态 | 继续轮询 |
| `submitting` | 非终态 | 继续轮询 |
| `in_progress` | 非终态 | 继续轮询 |
| `completed` | 终态 | 停止轮询；检查 `media_expired`，读取 `url` / `outputs[0].url` 与 `metadata` |
| `failed` | 终态 | 停止轮询；展示 `error.code` 与 `error.message`，**勿自动换新幂等键重提** |
| `cancelled` | 终态 | 停止轮询；展示已取消（预扣已全额退还） |

#### 场景 A：完成态（7 天保留期内，`200 OK`）

```json
{
  "id": "tsk_01j...",
  "object": "audio.music",
  "model": "yue2",
  "status": "completed",
  "created_at": 1766450000,
  "completed_at": 1766450068,
  "audio_format": "wav",
  "mime_type": "audio/wav",
  "duration_seconds": 60.0,
  "url": "https://<gateway-host>/v1/media/med_01j...?exp=1766450968&sig=...",
  "url_expires_at": 1766450968,
  "outputs": [
    {
      "type": "audio",
      "asset_id": "med_01j...",
      "url": "https://<gateway-host>/v1/media/med_01j...?exp=1766450968&sig=...",
      "expires_at": 1766450968,
      "content_type": "audio/wav",
      "size_bytes": 11520044,
      "sha256": "e3b0c442..."
    }
  ],
  "metadata": {
    "cot": "full",
    "abc_score": "X:1\nM:4/4\nL:1/8\nQ:1/4=120\nK:C\nV: Vocal\nC2E2G2A2|\nV: Ins\nZ1|",
    "score_status": "ready",
    "duration_ms": 60000,
    "sample_rate": 48000,
    "channels": 2,
    "seed_used": 42
  }
}
```

#### 场景 B：完成态但已超过 7 天媒体保留期（`200 OK`）

媒体文件已过期清理，网关**不返回失效 `url` / `url_expires_at`**，但**继续保留 `metadata`（含已落库的 `abc_score` / `score_status` / `duration_ms`）**：

```json
{
  "id": "tsk_01j...",
  "object": "audio.music",
  "model": "yue2",
  "status": "completed",
  "created_at": 1765800000,
  "completed_at": 1765800068,
  "audio_format": "wav",
  "mime_type": "audio/wav",
  "duration_seconds": 60.0,
  "media_expired": true,
  "outputs": [],
  "metadata": {
    "cot": "full",
    "abc_score": "X:1\nM:4/4\nL:1/8\nQ:1/4=120\nK:C\nV: Vocal\nC2E2G2A2|\nV: Ins\nZ1|",
    "score_status": "ready",
    "duration_ms": 60000,
    "sample_rate": 48000,
    "channels": 2,
    "seed_used": 42
  }
}
```

#### 场景 C：失败态 / 取消态（`200 OK`）

```json
{
  "id": "tsk_01j...",
  "object": "audio.music",
  "model": "yue2",
  "status": "failed",
  "created_at": 1766450000,
  "completed_at": 1766450012,
  "error": {
    "code": "reference_processing_failed",
    "message": "Reference transcription or dispatch failed"
  }
}
```

常见 `error.code`：
- `reference_processing_failed`：参考音频格式非法、超 10 MiB、传入了禁用的 `reference_audio_url` 或转谱失败。
- `media_job_failed`：音频生成任务执行失败。
- `task_timeout`：超过最大任务执行超时时间（1500 秒）。
- `task_cancelled`：任务已被主动取消。

---

### 3.3 取消任务：`DELETE /v1/audio/music/{id}`

> 同时兼容通用端点 `POST /v1/tasks/{id}/cancel`。

- 任务处于 `queued` / `submitting` / `in_progress`：取消任务并 **100% 退还预冻结余额**，返回 `200 OK`：
  ```json
  {
    "id": "tsk_01j...",
    "object": "audio.music.deleted",
    "status": "cancelled",
    "deleted": true
  }
  ```
- 任务已处于 `cancelled`：幂等返回上述 `200 OK`。
- 任务已处于 `completed` 或 `failed`：返回 **`409 Conflict`**（`error.code = "music_not_cancellable"`）。

---

### 3.4 音频媒体下载与重签：`GET /v1/media/{asset_id}?exp=...&sig=...`

- **免密钥直接读取**：浏览器直接 `GET` / `HEAD` 请求 `url`，无需也不应传 `Authorization` 头。
- **签名过期（15 分钟）**：直接访问过期链接返回 **`403 Forbidden`**（`error.code = "invalid_signature"`）。此时只需重新调用 `GET /v1/audio/music/{id}` 即可拿到全新签发、有效期重置 15 分钟的绝对 URL。
- **对象超保留期（默认 7 天）**：即使签名未过期，访问已超保留期的对象也会返回 **`404 Not Found`**（`error.code = "not_found"`），同时 `GET /v1/audio/music/{id}` 返回 `media_expired: true`。音游侧应在任务完成后及时将音频与 `abc_score` 转存至自有 CDN/对象存储。

---

### 3.5 `metadata.score_status` 五态语义

| `score_status` | `metadata.abc_score` | 语义与音游前端建议 |
| :--- | :--- | :--- |
| `ready` | **必返**（UTF-8 原文） | 乐谱完整通过基础结构校验。若请求传了自定义 `abc`，返回实际送入音频生成的版本。 |
| `disabled` | **省略** | 请求设置了 `cot: "off"` 或 `include_abc_score: false`；音频正常可用，前端走无谱/纯音频分析流程。 |
| `truncated` | **返回已截断文本（≤ 32000 字节）** | 乐谱触及 `abc_max_tokens` 或 32000 字节上限，尾部可能不完整；前端提示用户或仅对前半段解析。 |
| `missing` | **省略** | `cot` 为 `full`/`melody` 但模型未产出乐谱；音频已生成，前端降级为无谱模式。 |
| `invalid` | **省略** | 模型产出文本未通过基础 ABC 头/小节校验；前端降级为无谱模式。 |

---

## 4. 音游接入关键细节与版本差异提示

### 4.1 音游时间零点与编码延迟（强烈建议读完）
1. **保留原始起止静音**：平台按 48kHz 立体声直接封装输出，不做静音裁切；`metadata.duration_ms` 与最终交付音频文件解码后的真实采样帧时长 100% 对齐。
2. **优先请求 `audio_format: "wav"` 或 `"flac"`**：
   - `wav` / `flac` 为零编码器延迟，浏览器 `AudioContext.decodeAudioData()` 解码后的 `audioBuffer.duration * 1000` 与 `metadata.duration_ms` 一致（误差 < 1ms），最适合音游高精度判点。
   - `mp3` 存在约 23–26ms 编码前置填充延迟且各浏览器解码补偿略有差异；若成品分发需要省流量，建议请求 `wav`/`flac` 完成离线拍点/制谱后再由游戏侧转码并统一标定偏移。

### 4.2 最小 TypeScript / Web Audio 接入范例

```ts
const GATEWAY = "https://<gateway-host>";
const API_KEY = "<your-api-key>"; // 正式环境请由游戏后端代理，勿硬编码长期 Key

export async function generateRhythmTrack(prompt: string, duration = 60) {
  const idempotencyKey = crypto.randomUUID();
  const res = await fetch(`${GATEWAY}/v1/audio/music`, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${API_KEY}`,
      "Content-Type": "application/json",
      "Idempotency-Key": idempotencyKey,
    },
    body: JSON.stringify({
      model: "yue2",
      prompt,
      duration,
      audio_format: "wav", // 音游对拍首选无损零延迟
      cot: "full",
      include_abc_score: true,
    }),
  });
  if (!res.ok) throw new Error(`submit failed: ${res.status} ${await res.text()}`);
  return (await res.json()) as { id: string; status: string };
}

export async function pollUntilReady(taskId: string) {
  while (true) {
    const res = await fetch(`${GATEWAY}/v1/audio/music/${taskId}`, {
      headers: { Authorization: `Bearer ${API_KEY}` },
    });
    if (!res.ok) throw new Error(`poll failed: ${res.status}`);
    const data = await res.json();
    if (data.status === "completed") return data;
    if (data.status === "failed" || data.status === "cancelled") {
      throw new Error(`${data.status}: ${data.error?.code} - ${data.error?.message}`);
    }
    await new Promise((r) => setTimeout(r, 3000));
  }
}

export async function decodeAudioWithAutoRefresh(taskId: string, initialUrl: string, audioCtx: AudioContext) {
  let res = await fetch(initialUrl); // 媒体签名 URL 免传 Authorization
  if (res.status === 403) {
    // 15 分钟签名过期 -> 重查任务自动拿到新签名绝对 URL
    const fresh = await pollUntilReady(taskId);
    if (fresh.media_expired || !fresh.url) throw new Error("audio retention expired (>7d)");
    res = await fetch(fresh.url);
  }
  if (!res.ok) throw new Error(`audio download failed: ${res.status}`);
  return audioCtx.decodeAudioData(await res.arrayBuffer());
}
```

### 4.3 兼容旧端点与新版部署差异说明
- **旧通用端点兼容**：`GET /v1/tasks/{id}` 与 `POST /v1/tasks/{id}/cancel` 保持完全可用；新版网关已为 `GET /v1/tasks/{id}` 同步补齐顶层实时重签绝对 `url` / `url_expires_at` / `outputs[]` / `media_expired`，同时保留既有 `result` 结构中的相对 `/v1/media/{id}` 链接以兼容历史客户端。
- **旧版 Worker 部署升级提示**：若平台中仍挂载升级前部署的旧版 YuE2 Worker，旧 Worker 尚未返回 `score_status` 与解码级 `duration_ms`（网关会以 `round(duration_seconds * 1000)` 自动回退 `duration_ms`，且自定义 `abc` 回填需更新至新版 Worker）；重新部署最新 `art-modal-yue2-v1` 或新版 Portable 镜像后，全量 5 态 `score_status`、自定义 `abc` 回填与精确解码 `duration_ms` 即刻生效。
