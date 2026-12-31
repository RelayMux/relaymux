# 语音合成、视频翻配与改口型 API 开发者接入指南

> **涵盖接口**：
> - `POST /v1/audio/speech`（高保真 48kHz 配音 `voxcpm2` · 情感克隆与硬控时配音 `indextts25`）
> - `POST /v1/videos/dubbing`（原视频拆轨/无损混音 `video-dub-media` · 无遮罩改口型 `video-lipsync-tbdub`）
> - `POST /v1/videos`（`preset: "character_swap"` 参考视频主角替换 `minimax-h3-highspeed`）
> - 统一异步任务查询 `GET /v1/tasks/{id}`、取消 `POST /v1/tasks/{id}/cancel` 与短时签名媒体下载 `GET /v1/media/{id}?exp=...&sig=...`

---

## 1. 模型选型速查表

| 业务场景 | 推荐模型 ID | 接入端点 | 核心特点 |
| :--- | :--- | :--- | :--- |
| 文本配音 / 宣传片 / 播音旁白 / 解说 | `voxcpm2` | `POST /v1/audio/speech` | 48kHz 录音棚干声、自然语言音色设计、自动长文本分块与首块音色锚定、防 BGM 幻觉清洗、16 项调参全开放 |
| 短剧多角色克隆 / 情绪迁移 / 卡时间槽配音 | `indextts25` | `POST /v1/audio/speech` | 零样本音色克隆、独立 `emo_audio` 原声情绪直传、8 维情绪向量、`target_duration_ms` 两遍闭环硬控时、多音字 `<行|HANG2>`、26 项调参全开放 |
| 原视频翻配（保留原片 BGM + 原画质换音轨） | `video-dub-media` | `POST /v1/videos/dubbing` | `action: "prep"` 分离人声/BGM + 转写时间戳 + 多角色声纹聚类；`action: "mix"` 侧链压低原片 BGM + 无损 `-c:v copy` 封回 MP4 + 导出 `.srt` 字幕 |
| 原视频翻配 + 商用级改口型（Lip-Sync） | `video-lipsync-tbdub` | `POST /v1/videos/dubbing` | `action: "lipsync"` 无遮罩 DiT 改口型（`student` 极速 2 步 / `teacher` 30 步特写）、内置镜头级人脸门控（空镜/远景无损透传）、48kHz 音频保真回封装、18 项调参全开放 |
| 爆款参考视频换主角（实拍/广告/短视频） | `minimax-h3-highspeed` | `POST /v1/videos` | 传 `preset: "character_swap"` + 主角图 + 参考动作视频，默认 `9:16` 竖屏保留原运镜/动作/光影无缝换人 |

---

## 2. 通用鉴权、异步生命周期与媒体下载

- **鉴权**：所有 `/v1/*` 接口统一通过 `Authorization: Bearer <API_KEY>` 鉴权；强烈建议附加唯一 `Idempotency-Key` 防止重试重复扣费。
- **异步 6 态状态机**：托管语音、视频翻配、改口型与视频生成接口提交后均返回 **`202 Accepted`** 与 `id`（`tsk_...`）。请每 **2–3 秒** 轮询 `GET /v1/tasks/{id}`：
  - 非终态：`queued` → `submitting` → `in_progress`
  - 终态：`completed`（读取 `url` / `result.audio.url` / `result.video.url` 与 `metadata`）、`failed`（预冻结余额 100% 退还）、`cancelled`（调用 `POST /v1/tasks/{id}/cancel` 取消并全额退还）
- **媒体下载**：完成态返回短时签名链接 `/v1/media/{asset_id}?exp=...&sig=...`（单次签发有效 15 分钟，保留期内重查 `GET /v1/tasks/{id}` 自动重签；**下载媒体链接时请勿携带 `Authorization` 头**）。

---

## 3. 语音合成：`POST /v1/audio/speech`

### 3.1 `voxcpm2`（48kHz VoiceDesign 与可控克隆 · 16 项调参全开放）

| 字段 | 类型 | 必填 | 默认值 | 范围 / 说明 |
| :--- | :--- | :---: | :--- | :--- |
| `model` | `string` | 是 | — | `voxcpm2` |
| `input` | `string` | 是 | — | 待合成文本（兼容别名 `text`，最长 10,000 字符） |
| `voice` | `string` | 否 | 中 `zh_anchor_male` / 英 `alloy` | 内置预设：`alloy`、`echo`、`fable`、`onyx`、`nova`、`shimmer`、`zh_anchor_male`、`zh_drama_female`、`zh_promo_male`、`en_narrator_male`、`en_narrator_female`，或直接传自定义音色描述 |
| `instructions` | `string` | 否 | `""` | 语速、情绪、腔调指令（兼容别名 `style`） |
| `reference_audio` | `string` | 否 | — | 可选音色参考音频（inline base64 或 `data:audio/...;base64,...`，≤ 10 MiB，**禁止传 URL**） |
| `prompt_text` | `string` | 否 | `""` | 续写克隆时配合 `reference_audio` 使用的参考音频原文 |
| `response_format` | `string` | 否 | `mp3` | `mp3`、`wav`、`flac`（48kHz，兼容别名 `audio_format`） |
| `speed` | `number` | 否 | `1.0` | `[0.5, 2.0]` 最终语速调节 |
| `pause_ms` | `integer` | 否 | `320` | `[0, 2000]` 长文本分段句间停顿（毫秒） |
| `cfg_value` | `number` | 否 | `2.0` | `[1.0, 5.0]` 风格引导强度 |
| `inference_timesteps` | `integer` | 否 | `10` | `[4, 30]` 扩散步数（越大细节越稳、耗时略增） |
| `max_chunk_chars` | `integer` | 否 | 自动 | `[20, 400]` 自定义分块最大字符数 |
| `disable_chunking` | `boolean` | 否 | `false` | 设为 `true` 禁用自动分块，整段一次生成 |
| `sanitize_style` | `boolean` | 否 | `true` | 防宣传片 BGM 幻觉清洗开关；传 `false` 可直接调试原始 `instructions` |
| `lock_chunk_timbre` | `boolean` | 否 | `true` | 多块纯音色设计时将第 1 块锁为后续块音色锚点，防止长文串音 |
| `normalize_loudness` | `boolean` | 否 | `true` | 是否启用 EBU R128 母带响度归一化 |
| `target_lufs` | `number` | 否 | `-16.0` | `[-24.0, -10.0]` 目标响度（LUFS） |
| `normalize_text` | `boolean` | 否 | 模型默认 | 底层文本正则化开关 |
| `retry_badcase` | `boolean` | 否 | 模型默认 | 异常发音自动重试开关 |
| `retry_badcase_max_times` | `integer` | 否 | 模型默认 | `[1, 10]` 最大重试次数 |
| `seed` | `integer` | 否 | 随机 | `>= 0` 固定随机种子 |

### 3.2 `indextts25`（多角色克隆、原声情绪直传与硬控时 · 26 项调参全开放）

| 字段 | 类型 | 必填 | 默认值 | 范围 / 说明 |
| :--- | :--- | :---: | :--- | :--- |
| `model` | `string` | 是 | — | `indextts25` |
| `input` | `string` | 是 | — | 待合成台词（最长 8,000 字符；支持中文显式多音字标记，如 `银<行|HANG2>`） |
| `reference_audio` | `string` | **是** | — | 说话人音色样本（inline base64 或 `data:audio/...;base64,...`，≤ 10 MiB） |
| `language` | `string` | 否 | `AUTO` | `AUTO`、`ZH`、`EN`、`JA`、`KO` |
| `response_format` | `string` | 否 | `mp3` | `mp3`、`wav`、`flac`（兼容别名 `audio_format`） |
| `emo_audio` | `string` | 否 | — | 独立情绪参考音频（inline base64）；适合原视频翻配时直接传入原演员该句人声干轨迁移哭喊/急促情绪 |
| `emo_vector` | `number[8]` | 否 | — | 8 维情绪强度 `[happy, angry, sad, afraid, disgusted, melancholic, surprised, calm]`，每项 `[0.0, 1.2]` |
| `emo_alpha` | `number` | 否 | `0.85` | `[0.0, 1.0]` 情绪迁移混合权重 |
| `emo_text` | `string` | 否 | `""` | 可选情绪文本标签（兼容别名 `instructions`、`style`） |
| `duration_factor` | `number` | 否 | `1.0` | `[0.5, 2.0]` 显式时长缩放倍率（`<1` 加快，`>1` 放慢） |
| `target_duration_ms` | `integer` | 否 | — | `[500, 120000]` **目标时间槽（毫秒）**；单句自动执行两遍闭环时长校准，完成后 `metadata.slot_locked=true` |
| `slot_lock_min_factor` | `number` | 否 | `0.80` | `[0.5, 1.0]` 闭环控时允许的最快压缩下限（默认 `0.80` 保持自然语速；需强压时长可下调至 `0.65`） |
| `slot_lock_max_factor` | `number` | 否 | `1.45` | `[1.0, 2.0]` 闭环控时允许的最大拉长上限 |
| `slot_lock_tolerance_ms` | `integer` | 否 | `180` | `[50, 2000]` 偏差容忍阈值（毫秒），首遍落在该误差内直接返回不跑第二遍 |
| `speed` | `number` | 否 | `1.0` | `[0.5, 2.0]` 后置音频变速 |
| `pause_ms` | `integer` | 否 | `220` | `[0, 2000]` 多分块停顿（毫秒） |
| `max_chunk_chars` / `disable_chunking` | `int` / `bool` | 否 | 自动 / `false` | `[20, 400]` / `bool` |
| `normalize_loudness` / `target_lufs` | `bool` / `number` | 否 | `true` / `-16.0` | 响度开关与 `[-24.0, -10.0]` 目标 LUFS |
| 底层采样控制 | 见右 | 否 | 模型默认 | `temperature` `[0.1, 1.5]`、`top_p` `[0.1, 1.0]`、`top_k` `[1, 100]`、`repetition_penalty` `[1.0, 20.0]`、`num_beams` `[1, 5]`、`interval_silence` `[0, 2000]`、`max_mel_tokens` `[100, 3000]`、`max_text_tokens_per_segment` `[40, 300]`、`use_random` (`bool`)、`seed` (`>=0`) |

#### 示例（cURL：`voxcpm2` 宣传片配音）

```bash
curl --fail-with-body -X POST "https://<gateway-host>/v1/audio/speech" \
  -H "Authorization: Bearer $GATEWAY_API_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{
    "model": "voxcpm2",
    "input": "欢迎来到新一代多模态智能网关。一处接入，全链路掌控声音与影像。",
    "voice": "zh_promo_male",
    "speed": 0.95,
    "pause_ms": 380,
    "cfg_value": 2.0,
    "inference_timesteps": 12,
    "response_format": "wav",
    "seed": 42
  }'
```

---

## 4. 原视频翻配与改口型：`POST /v1/videos/dubbing`

一条完整的原视频翻配流水线拆分为 **3 个独立动作**，可按业务档位自由组合：

- **经济走量档（0 改口型成本，100% 原画质）**：`prep` → 翻译 & `indextts25` 配音 → `mix`（无损 `-c:v copy`）
- **商用精修档（对口型交付）**：在上述 `mix` 成片后，追加 `action: "lipsync"`（`video-lipsync-tbdub`）

### 4.1 动作 1：`action: "prep"`（拆轨 + 转写 + 多角色声纹聚类，模型 `video-dub-media`）

```json
{
  "model": "video-dub-media",
  "action": "prep",
  "source_video_b64": "<base64-mp4>",
  "source_language": "auto",
  "max_speakers": 6
}
```

完成后 `GET /v1/tasks/{id}` 在 `result.prep` 返回：`prep_job_id`、`duration_ms`、`detected_language`、`speakers[]`（各角色声纹参考信息）及 `segments[]`（每句精确起止时间 `start_s`/`end_s`/`slot_ms`、说话人 `speaker_id` 与识别文本）。

### 4.2 动作 2：`action: "mix"`（侧链压低原片 BGM + 无损 `-c:v copy` 封包，模型 `video-dub-media`）

| 字段 | 类型 | 必填 | 默认值 | 说明 |
| :--- | :--- | :---: | :--- | :--- |
| `model` | `string` | 是 | — | `video-dub-media` |
| `action` | `string` | 是 | — | `"mix"` |
| `prep_job_id` | `string` | 是 | — | 上一步 `prep` 返回的 `prep_job_id`（自动复用分离好的原片 BGM 与画面流） |
| `dubbed_segments` | `array` | 是 | — | 每项含 `idx`、`start_s`、`end_s`、`text`（用于字幕）、`audio_b64`（新配音 base64） |
| `ducking_db` | `number` | 否 | `-3.5` | `[-18.0, 0.0]` 有对白时自动压低原片 BGM 的分贝数 |
| `target_lufs` | `number` | 否 | `-14.0` | `[-24.0, -8.0]` 成片目标响度（LUFS） |
| `max_atempo` | `number` | 否 | `1.15` | `[1.0, 1.35]` 极端超时台词的最大安全微调倍率 |
| `emit_srt` | `boolean` | 否 | `true` | 是否同步产出 `.srt` 字幕 |

### 4.3 动作 3：`action: "lipsync"`（商用级无遮罩改口型，模型 `video-lipsync-tbdub` · 18 项调参全开放）

| 字段 | 类型 | 必填 | 默认值 | 范围 / 说明 |
| :--- | :--- | :---: | :--- | :--- |
| `model` | `string` | 是 | — | `video-lipsync-tbdub` |
| `action` | `string` | 是 | `"lipsync"` | `"lipsync"` |
| `source_video_b64` | `string` | 是 | — | 待改口型的原视频（或上一步 `mix` 产出的翻配 MP4，inline base64，≤ 24 MiB） |
| `driving_audio_b64` | `string` | 否 | — | 可选独立驱动音轨（inline base64）；**不传时自动提取 `source_video_b64` 内的音轨驱动口型** |
| `inference_mode` | `string` | 否 | `"student"` | **`"student"`**（默认主力，2 步蒸馏极速高性价比）或 **`"teacher"`**（30 步旗舰特写精修） |
| `num_steps` | `integer` | 否 | `2` / `30` | `[1, 50]` 扩散步数（默认随 `inference_mode` 切换） |
| `sigma_shift` | `number` | 否 | `1.0` / `5.0` | `[0.1, 10.0]` Flow Matching 噪声调度偏移 |
| `ref_cfg_scale` | `number` | 否 | `2.0` | `[1.0, 6.0]` 外观参考引导强度（`teacher` 模式） |
| `audio_cfg_scale` | `number` | 否 | `6.0` | `[1.0, 15.0]` 音频口型引导强度（`teacher` 模式） |
| `motion_from_latents` | `boolean` | 否 | `true` / `false` | 跨切片潜空间运动连续性开关 |
| `student_first_clip_padding` | `boolean` | 否 | `true` | Student 首段预填充开关 |
| `per_chunk_audio` | `boolean` | 否 | `false` | 按切片独立提取音频特征 |
| `cropped_input` | `boolean` | 否 | `false` | 输入已是 512×512 对齐人脸框时设为 `true` 跳过检测与回贴 |
| `cpu_offload` | `boolean` | 否 | `false` | 低显存兼容卸载模式 |
| `seed` | `integer` | 否 | `42` | `[0, 2147483647]` 固定种子 |
| `output_crf` | `integer` | 否 | `16` | `[10, 28]` 输出 H.264 画质 CRF（越小越清晰） |
| `face_gate_enabled` | `boolean` | 否 | `true` | **镜头级人脸门控**：仅对正脸近景说话片段跑改口型，空镜/远景/背影段原画质透传 |
| `min_face_ratio` | `number` | 否 | `0.08` | `[0.02, 0.5]` 触发改口型的最小人脸高度占比 |
| `max_yaw_deg` | `number` | 否 | `42.0` | `[10.0, 85.0]` 允许改口型的最大侧脸偏航角（度） |
| `min_window_sec` | `number` | 否 | `0.8` | `[0.4, 5.0]` 最短有效人脸窗口时长（秒） |
| `window_merge_gap_sec` | `number` | 否 | `0.4` | `[0.0, 2.0]` 合并相邻窗口的最大闪烁/眨眼间隔（秒） |
| `audio_preserve_mix` | `boolean` | 否 | `true` | 保留完整 48kHz 高清混音轨封装回最终 MP4 |

完成态 `result.metadata` 会返回 `inference_mode`、`num_steps`、`gated_in_count`、`passthrough_count`、`gpu_frames_saved_pct`、`width`、`height`、`duration_ms`，并通过 `result.video.url` 返回可下载的 MP4 托管签名链接。

#### 示例（Python：提交视频改口型并轮询下载）

```python
import base64, os, time, requests

GATEWAY = "https://<gateway-host>"
HEADERS = {"Authorization": f"Bearer {os.environ['GATEWAY_API_KEY']}"}

with open("dubbed_drama.mp4", "rb") as fh:
    video_b64 = base64.b64encode(fh.read()).decode()

sub = requests.post(
    f"{GATEWAY}/v1/videos/dubbing",
    headers={**HEADERS, "Content-Type": "application/json"},
    json={
        "model": "video-lipsync-tbdub",
        "action": "lipsync",
        "source_video_b64": video_b64,
        "inference_mode": "student",
        "num_steps": 2,
        "face_gate_enabled": True,
        "audio_preserve_mix": True,
        "seed": 42,
    },
    timeout=120,
)
sub.raise_for_status()
task_id = sub.json()["id"]

while True:
    poll = requests.get(f"{GATEWAY}/v1/tasks/{task_id}", headers=HEADERS, timeout=60)
    poll.raise_for_status()
    data = poll.json()
    if data["status"] == "completed":
        video_url = data["result"]["video"]["url"]
        if video_url.startswith("/"):
            video_url = GATEWAY + video_url
        mp4 = requests.get(video_url, timeout=180)
        mp4.raise_for_status()
        with open("dubbed_lipsynced.mp4", "wb") as out:
            out.write(mp4.content)
        print("Saved dubbed_lipsynced.mp4", data["result"].get("metadata"))
        break
    if data["status"] in ("failed", "cancelled"):
        raise RuntimeError(f"Task {data['status']}: {data.get('error')}")
    time.sleep(3)
```

---

## 5. 参考视频主角替换：`POST /v1/videos`（`preset: "character_swap"`）

将实拍/爆款参考视频中的人物替换为指定主角图，同时保留原视频的动作、运镜、景别与光影（默认输出 `9:16` 竖屏）：

```bash
curl --fail-with-body -X POST "https://<gateway-host>/v1/videos" \
  -H "Authorization: Bearer $GATEWAY_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "minimax-h3-highspeed",
    "preset": "character_swap",
    "reference_image_urls": ["https://example.com/actor_portrait.png"],
    "reference_video_urls": ["https://example.com/reference_clip_5s.mp4"],
    "aspect_ratio": "9:16",
    "seconds": 5,
    "generate_audio": false,
    "prompt": "Keep clean natural daylight and crisp facial texture."
  }'
```

轮询 `GET /v1/tasks/{id}`（或 `GET /v1/videos/{id}`）完成后，通过返回的托管签名链接下载成片，再视需要串联 `voxcpm2` + `video-lipsync-tbdub` 完成带口播配音的完整成片。
