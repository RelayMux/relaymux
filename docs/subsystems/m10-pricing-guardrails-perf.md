# M10 · 定价毛利可视化、内容护栏重构与高并发传输优化实施规格

**状态：已批准并实施 · 基线：`main@2e0dc90` · 本地验收：2026-12-21**

本规格记录 M10 对采购定价、内容护栏和传输热路径的改动。各模块的实施前问题以 `2e0dc90` 为基线。所有改动严格遵循 [ARCHITECTURE.md](../ARCHITECTURE.md) 10 模块单向 DAG、`<= 600 LOC` 棘轮、[code-standards.md](../code-standards.md) Clean-Room 版权红线、Arco Design Pro 视觉宪法与双轨协议规范，且 **全程无需新增 SQLite / PostgreSQL DDL 迁移（Zero-Migration）**、**云端实测费用 `$0.00`**。

---

## 0. 目标与非目标

### 核心目标
1. **定价与毛利运营体验重构**：消除路由采购配置“手写微单位 JSON”的反直觉体验，并在「模型与路由」主列表直接一眼看清每个模型的采购成本、预计毛利率与盈利/预警/亏本状态。
2. **内容护栏安全与性能重构**：移除极易误伤的裸正则入口，改为「内存关键词词表 + 多后端模型防护 API（支持 OpenAI 图文审核 / 自建 Qwen3Guard / Prompt Guard 2 / Jev 类协议）」双模式，并根治现有护栏每 token 查库与流式 256 字节同步阻塞 HTTP 的性能瓶颈。
3. **LLM 与多模态传输热路径提速**：补齐高并发下对比 New API / Sub2API 的 4 项传输短板（热配置内存缓存、同协议 SSE 单次解析、多模态 Poller 并发池与渠道并发槽、白标媒体 `Range` 分片拖动）。

### 明确非目标
- 不新增 SQL 表或破坏性 DDL 迁移（`cost_spec_json`、`settings`、`guardrail_rules` 现有表结构完全兼容）；
- 不引入 Redis 作为强依赖（单机/单实例通过进程内原子缓存即可达成目标，多副本分布式缓存留待水平扩展阶段）；
- 不把 `Qwen3Guard` / `Prompt Guard 2` 推理权重打包进 RelayMux 静态二进制（保持网关纯 Go、零运行时大模型强依赖，自建护栏通过外部 HTTP 端点或既有 `internal/compute` 独立托管部署）；
- 不改动 `paymux` 伴生仓库，不破坏 13 个 M8 固定制品与 M9 跨云工作负载。

---

## 1. 模块一：采购成本纯表单化与模型毛利一眼可见

### 1.1 实施前的定价体验
- [RouteFormPanel.tsx](../../web/src/apps/admin/RouteFormPanel.tsx#L73-L90)：编辑已有路由时，“采购成本规格构建器”**未反向解析已有 `cost_spec_json`**，固定显示默认值 `5 / 20`，需手动点「应用到 JSON」才生效；下方直接暴露含 `×10⁶` 微单位的原始 JSON 文本框。
- [ModelsRoutesView.tsx](../../web/src/apps/admin/ModelsRoutesView.tsx#L91-L97)：后端已有 `GET /api/v1/admin/models/{id}/margin`，但主表格未展示任何采购成本或毛利状态，必须逐个点开「管理路由」抽屉。
- 主列表 3 处显示瑕疵：① 向量（`embedding`）模型误显示 `| ¥0.00 / 百万输出`；② `¥0.005 / 次` 被两位小数四舍五入为 `¥0.01 / 次`；③ 「访问模式」列仅显示 `已启用`，未展示 `公开 / 仅白名单`。

### 1.2 后端设计（`L3 pricing` + `L5 api`）
- **单次批量聚合毛利摘要（杜绝前端 N+1 请求）**：
  - 在 `GET /api/v1/admin/models`（[admin_catalog_handlers.go](../../internal/api/admin_catalog_handlers.go)）响应中，为每个模型附加可选只读字段 `margin_summary`（向后兼容旧客户端）。
  - 在 L5 的 [admin_model_margin.go](../../internal/api/admin_model_margin.go) 批量读取模型、全部路由、商务设置和可用汇率。按 `model_id` 分组，使用启用路由及代表性样本计算采购成本和毛利下限。
  - `margin_summary` 结构体：
    ```json
    {
      "status": "healthy | low_margin | lossy | cost_unknown | no_routes",
      "route_count": 2,
      "enabled_route_count": 2,
      "primary_cost_currency": "CNY",
      "primary_cost_summary": "¥11.00 / 百万输入 · ¥44.00 / 百万输出",
      "min_margin_bps": 3889,
      "max_margin_bps": 4200,
      "has_lossy_override": false
    }
    ```
  - **状态判定口径**：
    - `no_routes`：无启用且可接单的路由。
    - `lossy`：至少一条可接单路由的代表性样本亏本，或触发零毛利下限。
    - `cost_unknown`：其余模型中，至少一条可接单路由缺少有效定价数据或汇率。
    - `low_margin`：成本可判定且无亏本，至少一条可接单路由低于配置的毛利下限。
    - `healthy`：可接单路由均通过毛利检查。
  - 包月采购金额计入采购摘要。缺少分摊用量时省略该路由的预计毛利百分比。
- **实时表单测算复用**：复用已有 `POST /api/v1/admin/models/{id}/simulate`（传入当前编辑的临时 `cost` JSON + 标准样本用量）或前端本地精确换算实时回显毛利；保存时仍由后端 `ValidateRouteForPublish` 强校验。

### 1.3 前端设计（`web/src/apps/admin/`，严格 Arco Design Pro + `<= 600 LOC`）
1. **模型主列表（`ModelsRoutesView.tsx`）**：
   - 新增 **「主力采购成本」** 与 **「毛利 / 状态」** 两列：
     - `healthy` → 绿色徽标 `+38.9%`
     - `low_margin` → 黄色徽标 `预警 +4.2%`
     - `lossy` → 红色徽标 `亏本 -12.5%`（若开了 `allow_lossy_failover` 附小标 `审计放行`）
     - `cost_unknown` / `no_routes` → 灰色中性标 `成本未知` / `未配路由`
   - 工具栏增加毛利状态筛选器（`全部 / 盈利 / 低毛利预警 / 亏本 / 待配置`）。
   - 修复 3 处显示瑕疵：
     - `embedding` 模态只格式化显示输入单价（如 `¥1.20 / 百万输入`）；
     - 金额格式化器对 `< 0.10` 且非零的小额单价自动保留至多 4 位有效小数（如 `¥0.0050 / 次`）；
     - 「访问模式」列拆清 **访问范围（`公开` / `仅白名单`）** 与 **启停状态（`已启用` / `已停用`）**。
2. **路由采购成本纯表单化（`RouteFormPanel.tsx` + 独立纯函数 `costSpecForm.ts`）**：
   - **双向自动解析**：打开抽屉时，将现有 `cost_spec_json` 自动反解为表单字段（单位为人类可读的 `元` / `美元`，自动除以 `1_000_000`）。
   - **按模态自适应字段**：
     - `llm`：计费模式（按 Token / 按包月），币种（CNY / USD），输入价、输出价、可选缓存读取价、可选缓存写入价（均按每百万 Token）；
     - `embedding`：币种 + 输入价 / 百万 Token（或按次）；
     - `rerank` / `image` / `video` / `audio`：按次 / 按张 / 按秒 / 按千字符 / 包月费（映射到对应 `calls` / `images` / `output_video_ms` / `audio_ms` / `characters` 计量项）。
   - **实时同步 + 实时毛利条**：改动任意单价输入框自动更新提交负载（取消手动「应用到 JSON」按钮），表单底部实时展示 **零售价 vs 采购价（折算本位币）→ 预计毛利率与绿/黄/红预警条**。
   - **高级 JSON 默认折叠**：原始 `cost_spec_json` 收进默认折叠的「高级：阶梯 / 多维度原始 JSON」面板；仅当已有配置包含多阶梯（`tiers.length > 1`）或表单未覆盖的扩展计量项时自动标记“高级模式”并阻止简单表单误覆盖。

---

## 2. 模块二：内容护栏去正则、性能重构与多后端模型防护

### 2.1 实施前的护栏行为
1. **运营易误伤**：[GuardrailsView.tsx](../../web/src/apps/admin/GuardrailsView.tsx) 允许直接新建裸正则（`regex`），业务人员稍有不慎极易全站误杀。
2. **严重性能瓶颈**：
   - [engine.go](../../internal/guardrails/engine.go#L64-L85)：每次 `CheckText` 都现场查一次 DB (`ListGuardrailRules`) 并对每条正则现场 `regexp.Compile`；
   - [guardrails.go](../../internal/guardrails/guardrails.go#L112-L135)：SSE 流式每吐 1 个 delta 就调用 `CheckText`（1 次长回答查库几百次），且每 256 字节同步阻塞整个 SSE 流调一次外部 HTTP 审核，回复等待外部 API 后才能继续；
   - `extractRequestText` 每次把多轮历史全量拼在一起重审，且无缓存。
3. **能力短板**：
   - 调 OpenAI `/v1/moderations` 时只发了纯文本，**未把视觉图片块送审**；
   - 仅支持 OpenAI Moderation 协议（防不住复杂 Prompt 注入/越狱，也不适配自建开源模型如 `Qwen3Guard`、`Prompt Guard 2`、`Llama Guard 4` 或 `TypeSafe Jev` 类决策模型）。

### 2.2 规则模型重构（纯关键词模式）
- **API 与前端收口为纯关键词**：
  - `POST /api/v1/admin/guardrails/rules` 仅接受 `kind = "keyword"`（新建 `regex` 返回 `400 invalid_request`，明确提示“正则规则已下线，请使用关键词词表或外部模型护栏”）；
  - 历史数据库若已存在旧 `regex` 规则：**运行时自动跳过，管理员可在列表中查看、禁用或删除**，绝不因升级导致启动或读取报错；
  - 增强关键词能力：支持 **批量粘贴导入**（一行一词，自动去重与空白清洗）、大小写不敏感匹配，以及 `shadow`（影子观察）与 `enforce`（强制拦截）双动作。

### 2.3 四项强制性能优化（热路径延迟 `< 0.1 ms`）
1. **内存关键词快照（0 次热路径查库）**：
   - 在 `internal/guardrails/keyword_index.go` 内维护 `atomic.Pointer[compiledKeywordIndex]`（包含大小写规范化后的预/后置词表与高效多模式匹配结构，零外部 GPL 依赖，纯 Go 原创实现）。
   - 仅在启动或管理员增/删/改规则时触发 `InvalidateRules()` 原子重建（兜底 30s 版本同步），彻底消除 `CheckText` 中的 DB 查询，单次匹配 `< 0.1 ms`。
2. **有界 LRU SHA-256 判定缓存**：
   - 以外部审核后端、模型、阶段、配置选项、文本和图片构造 SHA-256 缓存键，缓存上限 4,096 条，TTL 可配（默认 `300s`，`0` 为关闭），修改护栏配置时自动清空。
   - 仅缓存确定性结果（`Allowed: true` 或明确命中风险分类），绝不缓存超时/网络错误。
3. **默认仅审本轮最新用户输入（`check_latest_user_only: true`）**：
   - `Pre` 阶段默认只提取最新一条 `user` 消息及其关联工具参数/图片块，避免 10 轮对话把前 9 轮历史与数千字固定 System Prompt 反复送审（可按需切换为全上下文）。
4. **彻底禁止 SSE 流式同步阻塞调外部 HTTP**：
   - `NewStreamGuard` 在流式吐字期间 **仅执行内存关键词检查（`< 0.1 ms`）**，永不发同步网络请求，彻底消灭流式卡顿；
   - 流式结束后（当外部阶段配置为 `pre_and_post_async` 或 `pre_and_post_sync`），通过**有界异步队列（容量 256、4 个工作协程，队列满时丢弃并计数）**将完整输出旁路送审，命中风险时写入结构化安全告警日志并递增审计指标。

### 2.4 多后端模型防护 API（Zero-Migration 扩展 `GuardrailsSettings`）
在 `domain.GuardrailsSettings`（存放在 `settings` 表 JSON 中，向后兼容零迁移）新增以下字段：
- `external_provider`：
  1. `openai_moderation`（默认，兼容历史配置）：调用 OpenAI `/v1/moderations`（`omni-moderation-latest`），自动识别请求中的文本 + **视觉图片块（`image_url`）** 组成多模态 `input[]` 一并送审；
  2. `openai_chat_guard`（原生对接自建 **Qwen3Guard-0.6B/4B/8B**、**Llama Guard 4**、**ShieldGemma** 等 vLLM/SGLang 兼容端点）：发送固定结构化分类请求，解析 `safe / unsafe / controversial` 与风险类目（并可设置 `controversial` 是否拦截）；
  3. `custom_classifier`（原生对接 **Prompt Guard 2**、**TypeSafe Jev** 或自研轻量 HTTP 分类器）：发送标准 JSON `{"stage","text","images","model"}`，解析 `{flagged, score, threshold, category, reason}`。
- `external_stage`：`pre_only`（默认，仅审输入） | `pre_and_post_async`（输入同步审 + 输出异步旁路审，流式零卡顿） | `pre_and_post_sync`（仅非流式输出同步审，流式仍走异步旁路）。
- `check_latest_user_only`：默认 `true`。
- `cache_ttl_sec`：默认 `300`（范围 `0–3600`）。
- **前端改造（`GuardrailsView.tsx`）**：
  - 顶部规则区移除「正则」选项，增加「批量添加关键词」弹窗与「护栏性能状态条（内存词表条数 / 缓存命中率）」；
  - 下方模型防护区升级为清晰表单：后端类型下拉（OpenAI Moderation / Qwen3Guard-LlamaGuard 自建分类 / 通用分类器 Prompt Guard 2 · Jev）、审核阶段、缓存 TTL、仅审最新输入开关，并内置「一键测试审核」按钮方便管理员现场验证效果与耗时（ms）。

> **关于自建开源护栏的配套建议（文档化落地，不耦合进主二进制）**：在 `docs/DEPLOYMENT.md` 追加一节“可选同机房自建护栏参考”，给出用 vLLM / 轻量容器部署 `Qwen3Guard-0.6B`（中文内容安全）与 `Prompt Guard 2`（防注入越狱）的接入参数与推荐配置。

---

## 3. 模块三：LLM 与多模态传输高并发提速

### 3.1 实施前的传输瓶颈
1. **LLM 热路径同步读库过多**：单次请求顺序执行约 7–9 次 DB 查询（Key/User/Limits、Model、Guardrails 配置、Routes+Providers、Proxy、Hold、PinRoute、Attempt、Settle）；在 SQLite 单连接（`SetMaxOpenConns(1)`）下并发稍高即排队，在 PostgreSQL 下也平白多出多次网络 RTT。
2. **同协议 SSE 每帧重复 JSON 编解码两遍**：[sse.go](../../internal/protocol/sse.go#L156-L202) 中 `parseUpstreamSSEFrame` 与 `restoreModelInSSEJSON` 对同一帧先后 `Unmarshal` + `Marshal` 两遍。
3. **多模态 Poller 单协程串行轮询 + 缺渠道并发槽**：[poller.go](../../internal/multimodal/poller.go#L67-L91) 每 2 秒串行处理最多 20 个任务，慢上游会拖死整轮；且多模态派发未调用已有的 `router.AcquireProviderSlot`，导致可灵/海螺/火山等按账号限并发的上游无法在满槽时自动切备用渠道。
4. **白标媒体下载不支持 HTTP `Range`**：[media_handlers.go](../../internal/api/media_handlers.go#L42-L63) 仅返回 `200` 全量流，浏览器 `<video>` 播放长视频无法拖动进度条。

### 3.2 实施方案（严格守住 L0–L5 DAG）

| 优化项 | 所属层与文件 | 具体设计 | 安全与一致性红线 |
|---|---|---|---|
| **1. 只读热配置进程内缓存** | `L0 store`（`internal/store/hot_cache.go`） | 在 `*store.Store` 内封装轻量线程安全短 TTL 缓存（默认 TTL `5s`），覆盖热路径只读数据：`GetModel`、`ListRoutesForModel`、`GetProvider`、`GetProxy`、`CommerceSettings`、`LatestFX`、`GuardrailsSettings`、`ListGuardrailRules`。所有对应写方法成功后**立即同步失效相关缓存键**（Write-Through Invalidation）。 | ① **绝不缓存余额、Hold、订阅窗口、API Key 吊销状态、用户禁用状态**（财务与封禁 100% 强一致查库）；② 缓存返回深拷贝或不可变切片，杜绝并发数据竞争（`-race` 必过）；③ 内存解密后的密文仅留服务端内存，绝不进日志/响应。 |
| **2. 同协议 SSE 单次解析** | `L4 protocol`（`internal/protocol/sse.go`） | 重构 `RelayStreamWithGuard` 同协议分支：每帧做一次 JSON 解析，复用同一对象提取事件和用量，并按需改写模型字段。模型字段均匹配时直接复用原始 `frame.Data`。 | 100% 保持既有 Golden SSE 测试字节/语义一致，绝不漏抽尾帧 Usage 或破坏多行 UTF-8 / `[DONE]`。 |
| **3. 多模态 Poller 并发池 + 渠道 `max_concurrency`** | `L4 multimodal`（`internal/multimodal/poller.go`、`service.go`） | ① 将 `processOnce` 中逐任务串行处理改为**有界并发协程池**（默认 8 并发，可配 `WithPollConcurrency`，`queued` 提交与 `in_progress` 轮询各自受控、互不阻塞）；<br>② 多模态选路派发（同步执行及异步提交）复用 `s.router.AcquireProviderSlot(cand.Provider.ID, cand.Provider.MaxConcurrency)`，满槽时自动跳过并尝试同模型下一个候选渠道/Key，全部满槽再有序重试或返回清晰 `429`。 | 严格遵守单任务租约原子认领，绝不重复提交同一任务、不重复扣费，释放槽位使用 `defer` 保证异常零泄漏。 |
| **4. 白标媒体 `Range` 分片支持** | `L0 ops`（`s3.go`）+ `L4 media` + `L5 api`（`media_handlers.go`） | 扩展 `S3Client.GetObjectRange(ctx, key, rangeHeader)` 透传合法单区间 `Range`（支持闭区间、开放结尾和后缀，严格校验数字与边界）；`writeMediaStream` 返回 `Accept-Ranges: bytes`，上游返回 `206` 时透传 `Content-Range` 与 `206 Partial Content`，越界返回 `416`。 | 继续保持短时效 HMAC 验签、归属校验、白标零上游域名泄漏与 `io.Copy` O(1) 流式传输。 |

---

## 4. 分批实施与验收门禁

三个批次按 A、B、C 的顺序提交至本地 `main`。生产文件遵循 `<= 600 LOC` 门禁。

| 批次 | 范围 | 必过验证（Falsify Before Verify） |
|---|---|---|
| **Batch A · 定价表单与模型毛利可视化** | 后端批量 `margin_summary` 聚合 + 前端 `costSpecForm.ts` / `RouteFormPanel.tsx` / `ModelsRoutesView.tsx` + EN/ZH i18n + 3 处显示修复 | Go 单测验证 5 种毛利状态（`healthy/low_margin/lossy/cost_unknown/no_routes`）与单次批量查询无 N+1；前端单测验证 `cost_spec_json` 双向解析与复杂阶梯保底；Playwright 3 视口（Desktop 亮/暗 + Mobile 390px）实测表格毛利徽标与表单实时毛利条；白标与 i18n 零错误。 |
| **Batch B · 内容护栏去正则与性能/多后端重构** | 禁新建正则 + 内存关键词快照 + 有界 LRU 哈希缓存 + 仅审最新输入 + 流式零同步外部 HTTP（改异步旁路）+ `openai_moderation` 图文 / `openai_chat_guard`（Qwen3Guard/LlamaGuard）/ `custom_classifier`（Prompt Guard 2/Jev）+ Admin UI 升级 | 先写失败用例复现旧版“流式每 delta 查库 + 256B 同步阻塞外部 HTTP”；修复后证明流式 100 次 delta **0 次查库、0 次同步外部 HTTP**；验证 3 种外部审核协议 loopback 夹具、图文送审、缓存命中、超时 `fail_open/fail_closed`、旧库含历史 regex 规则平滑兼容；`go test -race` 全绿。 |
| **Batch C · LLM & 多模态高并发传输提速** | `store` 只读热配置缓存（写时失效）+ 同协议 SSE 单次解析（附 Benchmark）+ Poller 并发池 + 多模态接入渠道 `max_concurrency` + 媒体 `Range`/`206` | Go 单测验证缓存写时立即失效（含并发 `-race`）与余额/Key 吊销零缓存强一致；`go test -bench` 对比同协议 SSE CPU/alloc 下降；单测证明慢上游轮询不阻塞并发池内其他任务、渠道 `max_concurrency=1` 满槽自动 failover 到备选渠道；单测验证合法 `Range` 返回 `206`、非法 `Range` 返回 `416`。 |

### 全局发布门禁
- `gofmt -l .` 无输出；`GOOS=linux` 与 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...` 全绿；
- `go test -count=1 ./...`（含 `internal/archtest` DAG & `<= 600 LOC`、白标防火墙、SQLite + PostgreSQL 16 双库回归、M8 13 制品 pins）；
- `go run ./cmd/adapter-cli verify ./plugins/`（27/27 插件全绿）；
- `web` 8 项门禁全绿（`typecheck`, `lint`, `test:eslint-rules`, `check:loc`, `build`, `check:whitelabel`, `check:i18n`, `test:e2e`）。

---

## 5. 已确认的实施决策

1. **历史正则规则处置。** 新建 `regex` 返回 `400 invalid_request`。已有规则可查看、禁用或删除，运行时全部跳过。
2. **流式输出审核。** SSE 发送期间只检查内存关键词快照。外部后置审核启用时，流结束后进入有界异步队列。非流式可通过 `pre_and_post_sync` 选择同步后置审核。外部审核阶段默认 `pre_only`。
3. **交付范围。** 按顺序交付 Batch A、B 和 C。本地门禁覆盖三个批次及既有回归。

## 6. 实施提交与本地验证

| 批次 | 本地 `main` 提交 | 实施范围 |
| --- | --- | --- |
| A | `2323bfd7fa109fc32a525e3ef6f0d986637e6f2e` | 路由采购成本表单、模型毛利摘要和筛选 |
| B | `90f3b43c20f13ba74942e75888bbe9bf763717be` | 关键词快照、外部审核缓存、流后异步审核和三种审核协议 |
| C | `acf662d747769f98fbbc7a1a7d40315ede552010` | 热配置缓存、SSE 单次解析、多模态并发槽和白标媒体区间下载 |

### 6.1 回归与基准

- **Batch A。** `TestM10AdminModelMargins` 以 1 个模型和 32 个模型各运行一次，均执行 6 条 `SELECT`。用例覆盖 5 种毛利状态、汇率换算和包月成本。采购成本表单的 Node 测试 4/4 通过，覆盖反解、各模态计价、复杂原始 JSON 保护、小额格式和实时毛利估算。[Go 回归](../../internal/api/m10_margin_summary_test.go) · [表单回归](../../web/scripts/test-cost-spec-form.mjs)
- **Batch B。** 100 个流式 delta 触发 0 次规则查询和 0 次同步外部 HTTP。关键词单 delta 基准为 1,773 ns/op，0 B/op，0 allocs/op。三种协议的图文、超时策略、缓存和审计行为通过 loopback 夹具验证。[护栏回归与基准](../../internal/guardrails/m10_guardrails_test.go)
- **Batch C。** 9 个既有 Golden SSE 夹具通过。SQLite 和 PostgreSQL 16 验证两类任务租约不重复认领。回归用例验证慢轮询不阻塞新提交、渠道满槽切换、同步全满返回限流、热配置写时失效，以及签名媒体和视频内容入口的 GET、HEAD、`206` 和 `416`。[SSE 回归](../../internal/protocol/protocol_test.go) · [任务并发](../../internal/multimodal/m10_concurrency_test.go) · [热缓存与租约](../../internal/store/hot_cache_test.go) · [媒体区间](../../internal/api/m10_media_range_test.go)

同协议 SSE 基准使用 Windows amd64、Go 1.27.0、Intel Core i7-12700H。32 帧夹具使用 `-cpu 1 -count 3 -benchmem`，以 Git overlay 载入 Batch C 前的 `90f3b43` 实现，其余条件一致。表内为三次运行的中位数。[基准代码](../../internal/protocol/sse_bench_test.go)

| 32 帧同协议 SSE | Batch C 前 | Batch C 后 | 降幅 |
| --- | ---: | ---: | ---: |
| ns/op | 251,810 | 108,426 | 56.9% |
| B/op | 156,293 | 93,989 | 39.9% |
| allocs/op | 2,315 | 973 | 58.0% |

同一二进制的单帧对照从 7,508 降至 2,935 ns/op，分配从 68 降至 28 次。两组数据均来自本地夹具。

### 6.2 全仓发布门禁

| 门禁 | 本地结果 |
| --- | --- |
| Go 格式 | 规范 LF 副本的 341 个已跟踪 Go 文件通过 `gofmt -l .`。在 Windows 工作区原地运行时报告 184 个既有 CRLF 文件。逐文件验证了其内容仅有换行差异。 |
| 跨平台 vet | Linux amd64 与 Windows amd64 均以 `CGO_ENABLED=0` 运行 `go vet ./...`，全部通过。 |
| SQLite 与 PostgreSQL 16.16 | `go test -count=1 ./...` 两轮均通过 25 个有测试的包。第二轮启用本地 PostgreSQL 容器，覆盖升级、关键词批量写入和任务租约等双库回归。DAG、600 行上限、白标防火墙和 13 个 M8 制品固定记录通过。 |
| Linux 竞态检测 | 在离线、一次性的本地 `golang:1.27-bookworm` 容器中，以 `CGO_ENABLED=1` 运行 `go test -race -count=1 ./...`。25 个有测试的包通过，API 包用时 256.220 秒。 |
| 插件 | `go run ./cmd/adapter-cli verify ./plugins/` 通过 27/27 个插件契约。 |
| Web | `typecheck`、`lint`、`test:eslint-rules`、`check:loc`、`build`、`check:whitelabel`、`check:i18n` 和 `test:e2e` 共 8 项通过。Playwright 54/54 通过，含 M10 桌面亮暗主题和 390px 移动端亮暗主题。初次运行缺少默认 Chromium 可执行文件，复验通过项目支持的 `PLAYWRIGHT_CHROMIUM_PATH` 使用本机已缓存的 Chromium 1243。 |

PostgreSQL 和竞态检测容器已清理。云端费用为 `$0.00`，`paymux` 工作区干净，提交留在本地 `main`。
