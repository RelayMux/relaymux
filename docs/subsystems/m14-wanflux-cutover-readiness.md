# M14 · Wanflux 全面替代就绪、纯兑换码变现、通用视频/图像适配、Modal 算力交付与真上游实机验收规格

**状态：Batch A–E 已实施并完成本地验收。Batch D 的 New API 图像实测仍待授权。Batch E 覆盖 10 个本轮 Modal 真机闭环和 3 个历史基线。Linux 部署包已本地验收。发布状态见第 7 节。**

本规格书基于 2026-12-21 已确认的四项产品与采购边界，及对两家真实上游公开文档（`scpyx.com/docs`、`ai.cangyuansuanli.cn/docs`）的实查结果，锁定 RelayMux **「纯兑换码变现、全面替代 Wanflux（含全部 Modal 自托管在售模型）」** 的完整实施与验收方案。

全程严格遵循 [ARCHITECTURE.md](../ARCHITECTURE.md) 10 模块 L0–L5 单向 DAG、`<= 600 LOC` 生产文件棘轮、[code-standards.md](../code-standards.md) Clean-Room 版权红线、白标物理隔离、EN/ZH 100% i18n 对齐与双轨协议宪法，**不新增 SQLite / PostgreSQL DDL 迁移，不改动 `paymux` 仓库，不引入 Sub2API 账号池/用户组耦合**；涉及 Modal 真机算力验证时严格执行工作区两级清理与 `>= 120s` 弹性账单看门狗规则。

---

## 0. 已确认边界与真实上游实查结论

### 0.1 四项已锁定决策
1. **火山引擎音频**：确定为 **火山方舟 Ark · Seed Audio 1.5**（`POST /api/v3/contents/generations`，已内置 [volcengine-audio](../../plugins/volcengine-audio/plugin.js)，无需新建豆包 OpenSpeech 适配器）。
2. **Sub2API 与 New API 接口形态**（已于 2026-12-21 实查两站公开文档与目录）：
   - **Sub2API（`scpyx.com/docs`）**：
     - 协议按 Key 所属平台分组区分（不匹配返回 404），标准认证头为 `Authorization: Bearer`、`x-api-key`、`x-goog-api-key`（禁 URL `?key=`）；
     - 端点：OpenAI（`/v1/chat/completions`、`/v1/responses`、`/v1/embeddings`、`/v1/models`）、Anthropic（`/v1/messages`）、Gemini（`/v1beta/models/{model}:generateContent`）、图像（`/v1/images/generations`、`/v1/images/edits`）、视频（`/v1/videos` 或 `/v1/videos/generations` → `GET /v1/videos/{id}` → `GET /v1/videos/{id}/content` → `DELETE /v1/videos/{id}`）。
     - *接入方式*：严格按标准协议按分组分别建 `Provider`（不耦合 Sub2API 身份/分组模型），在 RelayMux 统一模型目录中挂载路由。
   - **New API（`ai.cangyuansuanli.cn/docs` & `/api/pricing`，实查 243 个在售模型）**：
     - 端点分布：`openai-video`（93 个，全量 90 个带参数规格模型均为 **`apiMode: "videos-json-async"`**，覆盖 Seedance 2.0/2.5/2.6、Kling 4.0/4.5、Vidu Q4、Grok Imagine Video、Omni、Topaz Upscale）、`openai`（58 个）、`openai-image`（57 个，覆盖 GPT-Image-2/2.5/2.6、Nano Banana 2/Pro、Gemini 3 Pro Image、Flux 3、Seedream 5.5、Grok Imagine Image 2.0，**统一收口到 OpenAI `/v1/images/generations` 与 `/v1/images/edits`**）、`gemini`（16 个）、`anthropic`（12 个）、`openai-speech`（14 个）、`openai-music`（14 个）；
     - **关键参数与计费发现**：
       - **图像**：普遍使用 `n / size / quality / background / moderation / output_format / output_compression / response_format / resolution (1K/2K/4K) / aspect_ratio / seed / negative_prompt / watermark / thinking_level / user`，且采购同时存在 **`per_image`（含 1K/2K/4K 分档）** 与 **`per_token`**（如 `gpt-image-2.5-sunburst-o`、`gemini-3-pro-image`）两种计量；
       - **视频**：走异步 JSON `POST /v1/videos` → 轮询 `GET /v1/videos/{id}` → 产物 URL 或 `GET /v1/videos/{id}/content`，普遍使用 `prompt / duration / seconds / resolution / aspect_ratio / size / generate_audio / seed / watermark` 及首尾帧/多模态参考参数（`first_frame_url / last_frame_url / input_reference / reference_images / reference_videos / reference_audios / image_url / video_url / negative_prompt / style / camera_movement / face_mode / face_split / prompt_extend`），采购涵盖 `per_second`（按秒，含参考视频分档）、`per_generation`（按条）、`per_request`（按次）。
3. **Wanflux 在售自托管模型（仅 Modal，无需 RunPod）**：
   - Wanflux 仅使用过 Modal；全部 13 个 Wanflux Modal 蓝图已内嵌于 [internal/compute/artifacts/modal/catalog.json](../../internal/compute/artifacts/modal/catalog.json)（走 M8 原生 Modal Driver，不涉及 M9.3 的 RunPod 26 个组合与外部阶段代理）；
   - M14 同步补齐 **Modal 容器化/发行包支持** 与 **双模式接入**（既支持零停机直连 Wanflux 现有已部署 Modal 端点，也支持通过 RelayMux Admin → Compute 直接纳管部署全部在售 Modal 模型）。
4. **后台术语命名**：统一将前端 Admin 中的「Goja 插件 / Goja 沙箱」改为 **「多模态适配器」**（菜单 **「适配器与任务」**，后端 API `/api/v1/admin/plugins` 与 `plugins/` 目录保持 100% 兼容）。

### 0.2 差距收敛总表

| 维度 | 当前缺口 | M14 交付批次 |
| :--- | :--- | :---: |
| **容器构建与首启安全** | [Dockerfile](../../Dockerfile#L8) 残留已删 `web/patches/` 导致必挂；[install.sh](../../deploy/install.sh#L46) 默认监听 `:8080` 无令牌；领先远端 19 提交且缺首个 Release Tag 与 Linux `-race`/PG16/WebKit/Docker CI | **Batch A** |
| **Modal 算力生产交付** | `Dockerfile` / `docker-compose.yml` 未提供可选 Modal Compute 运行时与环境变量透传；`release.yml` 未打包 `relaymux-modal-runner.py` 及其 SHA-256 | **Batch A + E** |
| **纯兑换码变现 UX** | [PortalBillingSection.tsx](../../web/src/apps/portal/PortalBillingSection.tsx#L219-L265) 在关闭 `paymux` 时仍显示报错的在线充值卡与空订单表；缺发卡购码外链与 `.txt` 码单下载 | **Batch B** |
| **后台术语直观化** | Admin 5 处 i18n 文案暴露「Goja 插件 / Goja 沙箱」 | **Batch B** |
| **New API / OpenAI 兼容视频** | 现有 27 个适配器中**完全缺少 `openai-videos`** | **Batch C** |
| **OpenAI 兼容图像补强** | [openai-images](../../plugins/openai-images/plugin.js) 丢弃 `output_format/background/moderation/resolution/aspect_ratio` 等现代字段、写死 `image/png`、忽略上游 `usage` token | **Batch C** |
| **真上游实机闭环** | Sub2API / New API / 方舟 Seed Audio 1.5 目前均为 loopback 离线验收；Modal 13 蓝图中除 ACE-Step 1.5 / SDXL / vLLM 外其余待按在售清单实机接管 | **Batch D + E** |

---

## 1. Batch A · P0 发布阻断清零、Modal 交付打包与首个 Release

1. **修复 [Dockerfile](../../Dockerfile) 并增设可选 `runtime-compute` 目标**：
   - 删除失效的 `COPY web/patches/ ./patches/`；
   - 保持默认 `runtime` 镜像 100% 精简（零 Python、零 curl、`nonroot 65532`、`read_only`）；
   - `runtime-compute` 与最终默认阶段 `runtime` 同源于 `runtime-base`。显式使用 `--target runtime-compute` 或 Compose 的 `RELAYMUX_DOCKER_TARGET=runtime-compute` 安装 Python 3、固定版本 `modal==1.7.1` 与 `python-dotenv==1.2.4`，并拷贝只读 `/opt/relaymux/scripts/relaymux-modal-runner.py`，保持 `nonroot 65532` 运行权限；
   - 在 [docker-compose.yml](../../docker-compose.yml) 与 [.env.example](../../.env.example) 透传可选 `RELAYMUX_COMPUTE_*` 变量（默认 `RELAYMUX_COMPUTE_ENABLED=false`，零破坏）。
2. **加固裸机安装脚本 [deploy/install.sh](../../deploy/install.sh)**：
   - 默认写入 `RELAYMUX_ADDR=127.0.0.1:8080`；
   - 首次安装自动生成 32 字节随机 `RELAYMUX_SETUP_TOKEN`（存入 mode `0600` 的 `/etc/relaymux/relaymux.env` 并在终端打印一次性初始化提示），关闭公网首启抢注窗口。
3. **随 Release 发布 `relaymux-modal-runner.py`**：
   - 更新 [.github/workflows/release.yml](../../.github/workflows/release.yml)，将 `scripts/compute/relaymux-modal-runner.py` 纳入 GitHub Release 产物与 `checksums.txt`（并在 `docs/DEPLOYMENT.md` 写明一键校验 `RELAYMUX_COMPUTE_MODAL_RUNNER_SHA256` 步骤）。
4. **收口护栏 UI、远端全量 CI 与首个 `v*` Tag**：
   - 审查并提交当前工作区 7 个护栏 UI 改动（[GuardrailsCategoryPicker.tsx](../../web/src/apps/admin/GuardrailsCategoryPicker.tsx) 等）；
   - 本机执行 `docker build`（`runtime`、`runtime-compute`、`updater`）并验证容器启动；
   - T4 已获授权推送 `main`。`test.yml`（Linux `-race`、PG16、Windows、Chromium+WebKit E2E）、`docker.yml`（`amd64/arm64` 烟测）及 `plugins-verify.yml` 对同一提交全绿后发布 `v0.1.0`。

### 1.1 Batch A 本地验证记录

- 默认构建、`runtime`、`runtime-compute` 和 `updater` 均可本地构建。已验证网关的非 root 账号、默认镜像的精简工具集、只读启动及 updater 的 Docker socket 健康检查。计算镜像内的 Runner 与 Release 源文件 SHA-256 一致。
- 已验证安装脚本的 LF、环回地址、令牌生成与回退路径、`0600` 配置权限和现有配置保留。Release 工作流的 Runner 打包、校验和及 provenance 清单已在本地核验。
- Go 格式、双平台 vet、全量测试、27 个适配器契约，以及前端七项门禁均通过。Chromium 和 WebKit 均通过护栏定向回归，覆盖保存失败提示、键盘操作、已有规则分类保留和选中草稿分类移除。
- Chromium 全量首次 83/84。Docs 详情抽屉失败在 `4823d34` 复现，桌面全量复跑 42/42，移动端首次 42/42。WebKit 全量 70/84，失败涉及 `clipboard-write` 权限、遥测跳转、暗色 Admin 导航或焦点、品牌强调色复位。这些用例在 `4823d34` 也出现失败，WebKit 全量门禁仍未通过。

---

## 2. Batch B · 纯兑换码变现闭环与「多模态适配器」更名（Zero-Migration）

### 2.1 纯兑换码变现闭环（零 DDL 迁移）
- **后端（`L0 domain/store` + `L5 api`）**：
  - [internal/api/public_console.go](../../internal/api/public_console.go#L35) 的 `GET /api/v1/public/console-config` 增加只读布尔字段 `online_checkout_enabled`（取自 `paymux.enabled`，不暴露任何 `paymux` 端点或密钥，纳入 `whitelabel_firewall_test.go` 断言）；
  - 在 `domain.ConsoleConfig` / `ConsoleConfigPatch` 新增可选 `redeem_purchase_url`（严格 `http(s)://`、无凭据、`<= 512` 字符，留空即清除）。
- **Portal 账单页（[PortalBillingSection.tsx](../../web/src/apps/portal/PortalBillingSection.tsx) & [PortalApp.tsx](../../web/src/apps/portal/PortalApp.tsx)）**：
  - 当 `online_checkout_enabled === false` 时：
    - 隐藏「钱包在线充值 / 前往结账」卡片（不再触发 `payment gateway disabled` 报错）；
    - 仅当 `orders.length > 0` 时保留历史订单只读表，零历史订单时隐藏空订单表；
    - 将「兑换码核销」扩展为主卡片；若站长配置了 `redeem_purchase_url`，在卡片动作区展示「获取兑换码 / Buy Code」外链按钮；
    - 顶部快捷 CTA 自动显示「兑换码充值 / Redeem Code」。
- **Admin 后台（[ConsoleResourcesPanel.tsx](../../web/src/apps/admin/ConsoleResourcesPanel.tsx)、[BillingRedeemPanel.tsx](../../web/src/apps/admin/BillingRedeemPanel.tsx)、[BillingOpsView.tsx](../../web/src/apps/admin/BillingOpsView.tsx)）**：
  - 资源设置区新增「兑换码购买链接（发卡站/客服）」输入项；
  - 生成兑换码批次后，在一次性明文展示区新增「下载 `.txt`（纯码每行一个，直导发卡站）」与「下载 `.csv`」按钮；
  - 当 `plans == false && !paymux.enabled` 时，账单运营页默认选中「兑换码」标签。

### 2.2 Admin 后台统一更名为「多模态适配器」
仅调整前端中英文文案（[zh-core.ts](../../web/src/apps/admin/i18n/zh-core.ts)、[zh-ops.ts](../../web/src/apps/admin/i18n/zh-ops.ts)、[zh-catalog.ts](../../web/src/apps/admin/i18n/zh-catalog.ts) 及对应 `en-*.ts`）与相关 E2E 断言，零接口/数据库改动：
- 侧栏导航：`适配器与任务` / `Adapters & Tasks`；
- 列表标题：`多模态适配器` / `Multimodal Adapters`；
- 路由绑定字段：`多模态适配器` / `Multimodal Adapter`、`适配器配置 JSON` / `Adapter Config JSON`；
- 编辑器与保存提示：`适配器脚本（JS 沙箱）`、`多模态适配器 "{id}" 已保存并通过安全校验`（彻底消除界面中的 `Goja` 词条）。

---

## 3. Batch C · 面向 Sub2API / New API / 方舟的通用适配器补齐（Clean-Room）

### 3.1 新增通用 OpenAI / New API 兼容视频适配器：`plugins/openai-videos`（v1.0.0）
严格基于公开 OpenAI Video 契约及 `scpyx.com/docs`、`ai.cangyuansuanli.cn/api/pricing`（`videos-json-async`）公开文档编写 Clean-Room 插件，注册 `POST /v1/videos`（6 态异步，`poll_interval_ms: 3000`，`timeout_sec: 1200`）：
- **受控路径档位（`route_config.path_profile`，不接受任意绝对 URL）**：
  - `openai_videos`（默认，适配 OpenAI / New API `videos-json-async` / Sub2API）：
    - 提交：`POST <base>/videos`（无上传文件走 JSON，含 `req._multipart` 时走 multipart），透传白名单字段：`prompt`、`seconds`、`duration`、`size`、`resolution`、`aspect_ratio`、`quality`、`seed`、`watermark`、`generate_audio`、`negative_prompt`、`style`、`camera_movement`、`prompt_extend`、`face_mode`、`face_split`、`first_frame_url`、`last_frame_url`、`input_reference`、`image_url`、`video_url`、`reference_images`、`reference_videos`、`reference_audios`；
    - 轮询：`GET <base>/videos/{id}`，归一状态 `queued / submitted / pending / in_progress / running / processing` → `in_progress`，`completed / succeeded / success` → `completed`，其余终态 → `failed`；
    - 产物托管：若终态 JSON 含直链（`video_url` / `url` / `data.video_url` / `output.video_url`），走 `pending_media` 回源托管；若无直链（OpenAI 标准无直链终态），自动构造同源认证回源 `pending_media`（`url: <base>/videos/{id}/content`, `auth_mode: "provider_bearer"`）由 Go 宿主经 `egress` 写入 S3/R2；
    - 取消：`DELETE <base>/videos/{id}`。
  - `videos_generations` / `video_generations`（兼容 `POST <base>/videos/generations` 或 `/video/generations` 变体，按枚举配置）。
- **精确用量回传**：提取 `usage.output_video_ms` / `duration_ms` / `seconds`（转毫秒）及可选 `output_tokens`、`input_video_ms`，缺失时长时回退请求 `duration`/`seconds` 或 `{calls: 1}`，原生兼容 M10.1 按秒/按次/规格分档零售与毛利守卫。
- **客户投影全通**：自动复用 [video_projection_handlers.go](../../internal/api/video_projection_handlers.go) 的 `GET /v1/videos/{id}`、`HEAD/GET /v1/videos/{id}/content`（支持 `Range`/`206`）与 `DELETE /v1/videos/{id}`。

### 3.2 升级 `plugins/openai-images`（v1.1.0 → v1.2.0，精准对齐 Sub2API & New API 57 个图像模型）
针对 [plugins/openai-images/plugin.js](../../plugins/openai-images/plugin.js) 做 3 项向后兼容增强：
1. **补齐实查参数白名单**：在 `/v1/images/generations`（及 JSON `/edits`）透传 `output_format`、`output_compression`、`background`、`moderation`、`response_format`、`resolution`、`aspect_ratio`、`seed`、`negative_prompt`、`watermark`、`thinking_level`、`user`；
2. **准确识别 MIME 与后缀**：优先取 `item.mime_type` → `data:image/...;base64,` 头 → `req.output_format`（`jpeg`/`webp`/`png`）映射 `content_type` 与 `filename_hint`，不再写死 `image/png`；
3. **提取真实 Token 用量**：当上游返回 `parsed.usage`（`input_tokens`、`output_tokens`、`total_tokens`，覆盖 `gpt-image-2.5-sunburst-o`、`gemini-3-pro-image` 等 `per_token` 采购模型）时，与 `images` 一并回传供账本与 M10.1 跨计量采购成本记账；
4. **同步升级内置种子**：同步文档提示已有库通过 Admin 更新 `openai-images` 至 `1.2.0`，全新库自动植入 `1.2.0` + `openai-videos` `1.0.0`。

### 3.3 核验 Sub2API / New API 四协议 LLM 与 `volcengine-audio`
- 核验 `openai_chat`、`openai_responses`、`anthropic`、`gemini` 在真实 Sub2API 与 New API 上的响应体、SSE 尾帧 `usage`（含缓存读取/写入与推理 token）、工具调用及 `anthropic-beta` 头处理；
- 核验 [plugins/volcengine-audio/plugin.js](../../plugins/volcengine-audio/plugin.js) 对真实火山方舟 **Seed Audio 1.5** 的请求体、长提交超时与多轨/视频结果暂存，发现上游真实字段差异即补 Golden 夹具与精准修复。

---

## 4. Batch D · 真实上游端到端实机验收矩阵（3 组真实 Key）

Batch D 使用真实 RelayMux HTTP 路由、内存 SQLite 和隔离 S3 媒体托管，测试凭据仅在运行期内存中加载。

| 编号 | 上游 | 模态与适配器 | 最小实机用例 | 必须核验的门禁 |
| :---: | :--- | :--- | :--- | :--- |
| **L1** | **Sub2API** (`scpyx.com`) | 图像组授权 | 查询授权目录 | 目录仅覆盖图像，LLM 实测归入 L3 |
| **L2** | **Sub2API** (`scpyx.com`) | 图像（`openai-images` v1.2.0） | `POST /v1/images/generations` + `POST /v1/images/edits`（multipart 改图） | 返回白标 `/v1/media/{id}` 可下载、MIME 正确、按张或跨计量 token 扣费与毛利健康 |
| **L3** | **火山引擎方舟** | LLM | Chat Completions、Responses、Messages、Gemini 非流、SSE、工具调用和跨协议转换 | 检查响应协议、模型名、尾帧用量、精确扣费及 4xx 脱敏 |
| **L4** | **New API** (`ai.cangyuansuanli.cn`) | 图像（`openai-images` v1.2.0） | `POST /v1/images/generations`（含 `1K/2K` 分档或 `per_token` 模型）+ `edits` | 规格分档定价与 `usage` 提取正确、R2 白标托管零上游 URL 泄露 |
| **L5** | **New API** (`ai.cangyuansuanli.cn`) | 视频（`openai-videos` v1.0.0） | `POST /v1/videos` → `GET /v1/videos/{id}` → `HEAD/GET /v1/videos/{id}/content`（含 `Range` 测 `206`）+ 1 笔失败/取消单 | 异步 6 态完整、白标媒体支持拖动播放、按秒/按条精确扣费、失败/取消预扣 100% 释放 |
| **L6** | **火山引擎方舟** | 音频（**Seed Audio 1.5** · `volcengine-audio`） | `POST /v1/audio/generations`（文生音频最小片段；如权限支持再测 1 笔分轨或配音）→ `GET /v1/tasks/{id}` → 下载 `/v1/media/{id}` | 音频可播放、按真实 `final_duration_ms`/`duration_ms` 精确结算、零方舟签名 URL 泄露 |
| **L7** | **纯兑换码闭环** | 商业化全链路 | Admin 批量生码并导出 `.txt` → Portal 核销入账 → 创建受限虚拟 Key → 执行 L1–L6 → 对账 | Portal 无报错在线充值卡、重复核销幂等拒绝、余额变动 = 各笔 `usage_records` 精确之和 |

### 4.1 T1 实测记录（2026-12-22）

| 验收项 | 状态 | 脱敏证据 |
| :--- | :--- | :--- |
| L1–L2 Sub2API | 图像链路通过 | 用同一授权图像模型确认 1 张 JPEG 生图和 1 张 PNG 改图。两个白标签名媒体地址均返回 HTTP 200，头部 MIME 与文件字节一致。生成记录为 8 输入 / 425 输出 token，改图为 109 / 425 token，每张零售扣 100,000 微单位。两次先行改图调用在 25 秒 I/O 窗口超时，本地均退回预扣，上游是否已计费仍待核对。共发出 4 笔单张请求。 |
| L3 四协议 LLM | 方舟实测通过 | New API 测试 Key 授权目录仅含 74 个视频模型，本项使用方舟的 `doubao-seed-2-0-lite-260428`。Chat 与 Responses 原生非流和 SSE、Responses 转 Chat 非流和 SSE、Messages 与 Gemini 转 Chat 非流和 SSE 均通过。Chat 返回工具调用，Messages 非流返回 `tool_use`、流式返回工具参数增量和 `message_stop`。一次真实上游 400 返回脱敏错误、扣费 0。 [方舟 Responses API](https://console.volcengine.com/ark/region%3Acn-beijing/docs/create-model-responses-api) |
| L4 New API 图像 | 授权阻塞 | 视频组 Key 查询图像模型返回 `model_not_found`。实机图像请求返回通用 502、扣费为 0。规格分档、按张零售和跨计量 token 成本已通过离线回归。 |
| L5 New API 视频 | 生成、托管和失败退款通过 | 两条请求各 5 秒，共按 10 秒结算。第二条的无效分辨率被上游忽略，仍完成生成。首条由 `queued` 经 `submitting`、`in_progress` 至 `completed`，白标 `HEAD` 全量和 `GET` 均返回 200，`Range: bytes=0-31` 返回 206 且字节与全量一致，MIME 为 `video/mp4`。随后以无效时长和宽高比验证上游 400、任务 `failed`、100,000 微单位全额释放。取消路径由离线用例覆盖。 |
| L6 方舟音频 | 实测通过 | 首轮夹具只提取凭据中的 UUID，误将 401 归因于方舟鉴权。改用完整凭据后，北京区模型目录和任务列表均返回 200，授权目录共 55 个模型。向 `doubao-seed-audio-1-5-261128` 提交一笔短文本音频，任务约 14 秒完成。白标签名下载返回 200、298,850 字节，验证 WAV 头、长度与 MIME。按 `final_duration_ms=1572` 结算 4,716 微单位，响应、任务与网关日志检查未发现上游域名或原签名。 [方舟 Seed Audio 1.5 教程](https://console.volcengine.com/ark/region%3Acn-beijing/docs/seed-audio-1-5) |
| L7 纯兑换码 | 已授权模态闭环通过 | 关闭在线付款，Admin 批量生码并验证 TXT/CSV 下载。Portal 核销后签发按模型、环回 IP 和预算限制的虚拟 Key，覆盖图像、视频、方舟音频及四协议 LLM，重复核销返回 400。Chromium 和 WebKit 定向测试确认核销只入账一次，在线充值卡、空订单表和订单提交均为零。 |

- 首轮充值 5,000,000 微单位，余额降至 4,890,000，11 条 `usage_records` 合计 110,000，毛利面板收入 110,000、配置采购成本 20,000、毛利率 81.81%。改图复测使用独立钱包，余额由 5,000,000 降至 4,900,000，单条账本和面板收入均为 100,000，配置采购成本 20,000、毛利率 80%。视频失败单的独立钱包余额保持 5,000,000。各轮结束 `held_micro = 0`。这些金额来自本地测试定价，上游实际账单尚未对账。
- 方舟补测共三轮。首轮钱包余额为 4,987,656，12 条 `usage_records` 合计 12,344 微单位。Responses 两次定向复测的独立钱包分别扣 980 和 77 微单位。方舟三轮共 16 条记录，扣减与面板收入均为 13,401，配置采购成本为 4,386，所有钱包 `held_micro=0`。LLM 共 2,814 token，包含达到测试输出上限的 Responses 探测及推理用量。原生 Responses 复测收到文本增量与 `response.completed`，成功请求的用量来自上游。
- S3 桩在环回上验证 SigV4 PUT、GET、Range，客户侧验证视频 HEAD、签名图像与 WAV 下载。两轮共托管 5 个内存对象并在结束时清零。检查的客户响应、任务详情、重定向头及网关日志未发现供应商标识、凭据或回源签名。SQLite 和 S3 均采用临时内存实例。
- 改图复现了上传 MIME 与图像字节不一致的问题，现按已识别的图像类型转发 multipart 文件。图像适配器 v1.2.1 将提交预算显式设为 110 秒并覆盖同步提交和主动异步提交的租约续期。实测改图复跑用时 17 秒，离线回归验证慢提交跨租约和轮询周期仍只执行一次。已有数据库可在 Admin 更新图像适配器，新库随内置版本初始化。
- 音频 Golden 固定了带源站签名 URL 的 WAV 结果、1,572 毫秒结算、托管后的独立白标签名与匿名下载，并保留 `duration_ms` 回退用例。
- Linux/Windows Go vet、Go 全量测试、28 个适配器契约、前端七项门禁和 Docker 三个目标的本地构建与烟测通过。Playwright Chromium 桌面和移动端共 92/92，使用本机缓存的 Chromium。WebKit 的 8 条 M14 用例通过，全量 79/92，13 条失败均在本次改动前的 Windows 基线上复现。
- 第二轮双平台 Go vet、Go 全量测试及 28 个适配器契约复验通过。首次全量运行中，既有嵌入结算用例偶发读取前一笔用量记录，单独运行 20 次复现 2 次，随后全量复跑通过。

---

## 5. Batch E · Wanflux 全量 Modal 自托管模型接入与零停机切换

### 5.1 Wanflux 13 个 Modal 蓝图全量清点（全部仅 Modal，已内嵌源码）

| 分类 | 内嵌 Modal 蓝图（[catalog.json](../../internal/compute/artifacts/modal/catalog.json)） | 北向网关入口 | 适配器 | 当前实机状态 |
| :--- | :--- | :--- | :--- | :--- |
| 音乐（3） | `ace-step-1-5`、`minimax-music-3`、`yue2`（含 SheetSage2） | `POST /v1/audio/music` | `ace-step-music` / `managed-music` | ACE-Step 保留历史实机基线；MiniMax 和 YuE2 本轮通过 |
| 视频（4） | `flashvsr-video`、`minimax-h3-lite`、`minimax-h3-highspeed`、`minimax-h3` | `POST /v1/videos` | `managed-video` | 四项本轮实机通过 |
| 图像/CV（5） | `comfyui-workflow-starter`、`seedvr2-upscale`、`ming-image-design-layer`、`qwen-image-layered`、`lokarts-cv-onnx` | `/v1/images/generations`、`/upscale`、`/layer-split`、`/v1/cv/infer` | `managed-image` | SDXL 保留历史实机基线；其余四项本轮通过 |
| 文本（1） | `vllm-serverless-llm` | `POST /v1/chat/completions` | 原生 `openai_chat` | 已 Modal 真机验通（含真 SSE） |

### 5.2 两阶段无缝接入策略（不丢现有流量，不浪费权重重拉）
1. **阶段 1 · 零停机直连现网 Modal 应用（上线当天全量可用）**：
   - Wanflux 现网已在 Modal 部署并预热好权重的应用，其 FastAPI 端点（`/health`、`/v1/image-jobs`、`/v1/videos`、`/v1/audio/music`、`/v1/chat/completions`）与 RelayMux 内嵌的 `managed-image` / `managed-video` / `managed-music` / `ace-step-music` / `openai_chat` 契约一致；
   - 在 RelayMux Admin 直接把现有 Modal 应用 URL 与 Bearer/Proxy-Auth 凭据建为加密 `Provider`，绑定对应适配器与公开模型路由，验证一笔调用 + `/v1/media/` 托管 + 账本扣费即可立即承接全部在售自托管模型（**无需停服重拉权重**）。
2. **阶段 2 · 通过 RelayMux Modal 控制面全量纳管部署（上线前/灰度期逐项切换）**：
   - 使用 Batch A 交付的 `runtime-compute` 镜像或裸机 `systemd` + `relaymux-modal-runner.py`（带 SHA-256 Pin），在 Admin → Compute 配置加密 Modal 连接，直接复用现有共享权重卷（零重复下载）部署需要由 RelayMux 生命周期接管的蓝图，逐个完成健康探活、试跑、显式发布、平滑排空替换旧路由；
   - 任何付费 Modal 部署测试均单独确认预算上限，并严格执行两级清理（中途失败立即清零算力保卷，最终收官独立核验零残留）与 `>= 120s` 弹性账单看门狗。

### 5.3 生产部署与存量切流清单
1. **生产环境**：PostgreSQL 16 + 私有 R2（`media_s3` + `backup_s3` 定时备份）+ Nginx/Caddy（关闭 SSE 缓冲 + `RELAYMUX_TRUSTED_PROXY_CIDRS`）+ `/setup` + Admin TOTP 2FA + 异地备份 `.relaymux.key`；
2. **纯兑换码配置**：关闭 `paymux`、按需关闭 `portal_modules.plans`、配置可选发卡链接 `redeem_purchase_url`；
3. **存量切换**：二级域名预热验收（Batch D + Modal 端点全通）→ 导出 Wanflux 存量余额并批量签发兑换码/调账 → DNS 切流至 RelayMux → Wanflux 保留只读兜底观察 7 天后正式下线。

### 5.4 T2 方案 2 实测记录（2026-12-22）

在 Linux `runtime-compute`、内存 SQLite 和隔离 S3 桩中运行真实 RelayMux。Modal 1.7.1 CLI 直连成功，Admin → Compute 的加密连接通过 SHA-256 固定的 Runner 验证。Windows CLI 的直连和本机代理路径探测出现超时。凭据通过标准输入送入隔离进程，测试连接与托管对象随实例销毁。

- 首次只读基线为 0 个 App、运行容器、Secret、Dict 和代理令牌，1 个共享卷。共享卷至少保有 ACE-Step 权重，Lokarts 权重由本轮一次成功的 CPU 预热补齐，后续部署复用该目录。
- 首次 Lokarts 远端 CPU 容器重新导入蓝图时缺少 `RELAYMUX_APP_NAME`，触发 `KeyError`。Runner v1.2.2 通过现有部署 Secret 向远端传递应用名和 Secret 名。其后一次部署复测在作业日志发现推理端点，修复后 Runner 在返回日志及错误时统一遮蔽端点域名，并继续将连接地址交给控制面。两条离线回归均已补齐。
- Lokarts 真实调用经过 Admin 创建部署、CPU-only 健康检查及显式发布，再用受限虚拟 Key 提交深度推理。两个独立测试钱包各核销 1,000,000 微单位，下载白标签名 PNG 分别为 60,711 与 60,758 字节。每次扣费均为 200,000 微单位，与各自的单笔用量记录一致，余额均为 800,000，`held_micro=0`。S3 桩验证了 SigV4 写入和读取，客户任务详情及修复后的作业日志通过脱敏检查。
- 首轮两次 GPU 推理后的 Admin 停机请求均返回 202，第二次立即 reconcile 返回 502。独立 CLI 停止和复核均确认测试应用归零。首轮另在 CPU-only 部署复验了 Admin 排空停机 200 与 reconcile `stopped`。第二轮补齐同一 GPU 部署的连续证据。
- 首轮预算使用了过高的假定费率，并将部分未用的清退预留计入累计估算。首轮结束时真实计量快照为 $0.83701820，相对 $0.81674155 增加 $0.02027665。远端汇总存在延迟，最终发票待出账。隔离钱包的微单位用于验证网关商业结算。
- 复验将 Modal 当前每秒公开单价加上 CPU 与内存额度，再以约 2 倍安全系数按单个串行推理计入实际经过秒数。CPU 准备阶段每秒计 $0.00030–$0.00060，GPU 阶段合计费率依次为每秒 L4 $0.00054–$0.00064、A10 $0.00075、L40S $0.00135–$0.00142、H100 $0.00285–$0.00300、RTX PRO 6000 $0.00280。按本地估算和账单观测增量中的较大值进行准入。$16 软线包含下一轮及 120 秒清退预留，并在独立确认计算停止后释放剩余预留。$20 为硬上限，远端账单瞬时失败带退避重试，连续不可用至少 120 秒才停机，确定性鉴权或结构错误立即停机。用模拟时钟验证 119 秒容错、120 秒停机、软停线和预留释放。 [Modal 计费说明](https://modal.com/pricing)
- 复验修复了停机确认过早进入不确定态的问题。驱动确认已收到停止请求后，控制面每 2 秒观察一次，只有确认远端停止或不存在才结束。Ming 的 H100 复验触及最初的 30 秒确认窗口，默认延至 60 秒。Runner v1.2.3 优先使用同名活跃或过渡 App 的状态，并等待已停止 App 的任务数清空。新增回归覆盖暂时读取错误、过渡态收敛、窗口耗尽和同名预热历史。
- Lokarts 复用共享卷权重，通过固定 SHA-256 的 Runner 完成同一部署的全链路。CPU 健康检查后显式发布，白名单层级与受限 Key 同时限定到该模型，GPU 推理及媒体和账本核对耗时 28.1 秒。下载 102,688 字节 PNG，SigV4 写读各一次，单条用量记录扣 200,000 微单位，钱包余额 800,000、预扣为零。该次部署的 Admin 排空停机返回 200，随后 reconcile 确认 `stopped`，独立 CLI 复核活跃测试资源为零。
- 第二轮优先验证的 10 个蓝图全部完成同一部署的 CPU 健康检查、发布、受限 Key 推理、白标媒体下载、微单位对账、排空停机与 reconcile。另 3 个蓝图沿用历史实机基线，本轮通过蓝图离线校验。返工后的 `runtime-compute` 镜像已重建，13 个蓝图校验、Compute/API Go 测试、28 个插件校验、全量 Go 测试及 Linux/Windows Go vet 均通过。
- Batch E 两轮合计的保守本地累计估算为 $5.64022316。独立 CLI 收尾读取 `metered_cost` 为 $3.00328446，较 Batch E 基线增加 $2.18654291，较第二轮基线增加 $2.16626626。运行期间观测到的合计峰值增量为 $2.39654269，两轮额度核对始终取本地累计与远端增量高水位的较大值。计量快照会变化，最终发票待出账。
- 第二轮的独立 CLI 审计确认活跃测试 App、运行容器、临时 Secret、Dict 和代理令牌均为 0，保留 32 条已停止的测试 App 历史。共享卷仍为基线的 1 个，本轮准备的模型权重可复用。隔离数据库与 S3 对象随测试实例销毁。
- 独立 CLI 收尾核验发现 9 条已停止的测试 App 历史，活跃测试 App、运行容器、临时 Secret、Dict 与代理令牌均为 0。既有共享卷核对为 1 个，包含原有 ACE-Step 缓存及本轮准备的 Lokarts 权重。隔离 S3 对象已清零，未创建云端临时卷或推送 GHCR 包。
- 离线门禁覆盖 13 个 Modal 蓝图、Compute/API、28 个插件、全量 Go、Linux/Windows Go vet、Web 七项与三个本地 Docker 构建目标。Playwright Chromium 桌面和移动端各 46 项通过。Windows WebKit 两个项目各 39 项通过、7 项失败，涉及店面、文档与 Portal 用例、焦点断言及个别后台计价或遥测用例。

| 蓝图 | T2 状态 | 本轮费用归属 |
| :--- | :--- | :--- |
| `lokarts-cv-onnx` | 第二轮同一 GPU 部署的健康检查、发布、推理、媒体、对账、排空停机和 reconcile 全部通过。 | 首轮观测增量 $0.02027665；第二轮成功尝试本地估算 $0.03224 |
| `seedvr2-upscale` | A10 实机通过 CPU 健康检查、发布与 2× 改图。36.1 秒完成推理、验收 237,776 字节 PNG 和 200,000 微单位扣费，预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 第二轮本地估算 $0.099936 |
| `flashvsr-video` | 首次夹具误用 480p，已清退。720p 复验在 L40S 完成部署、CPU 健康检查、发布和视频放大，139.3 秒完成推理与核对。下载 787,488 字节白标 MP4，扣费 200,000 微单位，预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 两次本地估算 $0.093399 + $0.208460 |
| `minimax-music-3` | L40S 完成权重准备、CPU 健康检查和发布。162.3 秒完成推理和核对，下载 297,524 字节音频，扣费 200,000 微单位，预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 第二轮本地估算 $0.545522 |
| `yue2` | L4 实机完成权重准备、CPU 健康检查和发布。夹具修正为隐藏白名单和显式零价计费项后，96.2 秒完成推理与核对，下载 285,007 字节音频，单笔用量扣费为零，余额 1,000,000 微单位、预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 三次本地估算 $0.133057 + $0.029217 + $0.101137 |
| `qwen-image-layered` | H100 实机完成权重准备、CPU 健康检查和发布。119.2 秒完成推理和核对，下载 478,444 与 638,346 字节两层 PNG，单笔扣费 200,000 微单位，预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 第二轮本地估算 $0.619435 |
| `ming-image-design-layer` | H100 首次推理、托管和对账通过，30 秒停机确认返回 202 后独立清退。复用权重在 60 秒确认窗口下复验，110.2 秒完成推理与核对，下载 917,582 与 822,006 字节两层 PNG，扣费 200,000 微单位，预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 两次本地估算 $0.728945 + $0.432263 |
| `minimax-h3-lite` | 首次完成共享权重准备和发布，2 秒夹具低于蓝图下限。复用权重后用 4 秒样本在 RTX PRO 6000 完成全链路，198.4 秒完成推理与核对，下载 452,180 字节白标 MP4，扣费 200,000 微单位，预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 两次本地估算 $0.484611 + $0.645169 |
| `minimax-h3-highspeed` | 复用 H3 权重，在 RTX PRO 6000 完成 4 秒样本推理，274.5 秒完成推理与核对。下载 695,365 字节白标 MP4，扣费 200,000 微单位，预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 第二轮本地估算 $0.882153 |
| `minimax-h3` | 复用 H3 权重，在 RTX PRO 6000 完成 Pro 档 4 秒样本，168.3 秒完成推理与核对。下载 633,135 字节白标 MP4，扣费 200,000 微单位，预扣为零。同一部署停机 200 并 reconcile 为 `stopped`。 | 第二轮本地估算 $0.568998 |
| `ace-step-1-5` | 保留历史真机基线及既有共享权重，本轮离线通过。 | $0 |
| `comfyui-workflow-starter` | 保留历史 SDXL 真机基线，本轮离线通过。 | $0 |
| `vllm-serverless-llm` | 保留历史 vLLM 真 SSE 基线，本轮离线通过。 | $0 |

---

## 6. 实施顺序与放行门禁

1. **先落地离线工程批次（Batch A + B + C，云端费用 `$0.00`）**：
   - Batch A：`Dockerfile` 修复 + `runtime-compute` 可选目标 + `docker-compose.yml` 算力变量透传 + `install.sh` 安全加固 + `release.yml` 附带 Modal Runner + 收口 7 个护栏 UI 文件；
   - Batch B：纯兑换码模式（`online_checkout_enabled` + `redeem_purchase_url` + Portal 自适应隐藏 + Admin `.txt/.csv` 导出）+ Admin 全量更名为「多模态适配器 / 适配器与任务」；
   - Batch C：新增 `plugins/openai-videos` + 升级 `plugins/openai-images` v1.2.0 + 契约/单测/Playwright E2E 全绿 + 本地 `docker build` 验证；
2. **Batch D 与 E 真机验收**：逐项结果、计量边界和清理记录见第 4.1 和 5.4 节。New API 图像上游实际授权待补，真实费用与测试钱包微单位账本分开记录。
3. **发布门禁**：编译、测试和核验当前 `main`；通过门禁后创建 `v0.1.0`，再独立核对发行资产和镜像平台。

## 7. M14 交付验收记录

- **Batch A**。验证了非 root 精简镜像、环回首启、计算运行时、Runner 哈希和护栏 UI，历史定向与全量结果见第 1.1 节。
- **Batch B 与 C**。关闭在线支付后验证了纯兑换码入账、TXT/CSV 导出和受限 Key；后台公开术语统一为「多模态适配器」。图像改图、视频托管和失败退款的真机证据见第 4.1 节。
- **Batch D 与 E**。D 的上游账单尚未对账，测试钱包已逐笔对账且无尾挂预扣。E 独立 Modal CLI 收尾核验的活跃 App、容器及临时凭据资源均为零，保留既有共享卷。E 两轮结束的计量增量为 $2.18654291，本地保守累计估算为 $5.64022316，最终发票待出账。
- **Linux 部署包**。T3 `117d960` 交付一键安装器、代理模板和独立 Compose，已在 Linux 演练安装、回滚与卸载，验证 PostgreSQL 16、Updater 和计算镜像。发行包包含 LF 文件和初始化环境模板，独立部署文件和发行包均纳入校验清单与 provenance。[部署手册](../DEPLOYMENT.md)
- **T4 发布回归**。修复 WebKit 遥测跳转、路由编辑和移动筛选抽屉的焦点恢复，验证浏览器原生剪贴板、抽屉退场期间重开和默认宿主强调色复位。Chromium 与 WebKit 的桌面和移动项目共通过 184 项，Web 七项检查、双平台 `go vet`、Linux `-race`、PostgreSQL 16、Windows Go 测试与 28 个插件契约均通过。`linux/amd64` 与 `linux/arm64` 镜像均通过健康检查、文档页和隔离 Updater 探活。
- **远端门禁与发行资产**。以 [main 的 Actions 记录](https://github.com/RelayMux/relaymux/actions?query=branch%3Amain) 核对 CI、Docker 和适配器契约结果；以 [v0.1.0 发行页](https://github.com/RelayMux/relaymux/releases/tag/v0.1.0) 核对签发状态与资产。
