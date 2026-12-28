# 浏览器扩展 CORS 与 OpenAI 思考参数兼容设计方案

> **状态**：已实施（`v0.5.7`，已移除过度设计的 Key 客户端限制模块）  
> **目标仓库**：`relaymux`（基线版本 `v0.5.6`）  
> **关联背景**：沉浸式翻译（Immersive Translate）等浏览器扩展 / Web 客户端对接 WanFlux / RelayMux 现网实测排障

---

## 1. 背景与现网实测证据

2026-12-28 对现网 `https://www.wanflux.com`（RelayMux `v0.5.6`，前置 OpenResty）使用真实虚拟密钥与沉浸式翻译扩展 Origin（`chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh`）完成端到端实测，定位出 **2 个现网代码缺陷**：

### 1.1 现网实测数据摘要

| 实测场景 | 实测结果 | 根因定位 |
|---|---|---|
| `OPTIONS /v1/chat/completions`（带 `Origin: chrome-extension://...`） | `403 Forbidden`，无 `Access-Control-Allow-Origin` | 现网未配 CORS，且 [cors.go](../../internal/domain/cors.go) 拒绝非 `http`/`https` 协议——**即使配了 `*` 也会 403** |
| `POST /v1/chat/completions`（`deepseek-v4.1-flash`，带扩展默认 `thinking: {"type":"disabled"}`，`max_tokens: 64`） | `200 OK`，`finish_reason=length`，**`content=""`**，`reasoning_tokens=64` | [reasoning.go](../../internal/protocol/reasoning.go) 的 `decodeOpenAIChatReasoning` 只解析 `reasoning_effort`，静默忽略 `thinking` 与 `enable_thinking` |
| `POST /v1/chat/completions`（不传 `max_tokens`，带 `thinking: {"type":"disabled"}`） | `200 OK`，耗时 `3885ms`，`reasoning_tokens=156`，`completion_tokens=161` | 思考链未关闭，耗时翻倍、输出 Token 放大 32 倍 |
| `POST /v1/chat/completions`（带 `reasoning_effort: "none"`） | `200 OK`，耗时 `1878ms`，`content="你好，世界！"`，**`reasoning_tokens=0`**，`completion_tokens=5` | 跨协议映射正常生效 |
| `POST /v1/chat/completions`（`stream: true`） | 首包 `2415ms`，47 个 chunk 在 `1291ms` 内逐包到达，正常 `[DONE]` | 已排除 OpenResty SSE 缓冲问题 |

### 1.2 本次交付范围（零数据库迁移）

1. **Bug 修复 A（浏览器扩展 CORS 与数据面跨域兼容）**：让 `/v1/*`、`/v1beta/*`、`/v2/*` 数据面 CORS 支持浏览器扩展 Origin（`chrome-extension://`、`moz-extension://`、`safari-web-extension://` 及 Edge 地址栏别名 `extension://`），修复 `*` 通配符拒绝扩展来源的缺陷，扩展静态允许请求头白名单，并为全局 CORS 配置增加 5 秒内存热缓存防止未鉴权 `OPTIONS` 裸查数据库。
2. **Bug 修复 B（OpenAI Chat 思考参数兼容）**：在 `POST /v1/chat/completions` 解码阶段兼容解析 `thinking` 对象、`enable_thinking` 布尔值与 `chat_template_kwargs.enable_thinking`，使沉浸式翻译、OneAPI 生态及 vLLM/SGLang 客户端默认发送的思考开关参数跨协议直接生效。

### 1.3 架构决策记录与明确 Non-Goals

* **为什么不新增 Key 级客户端限制字段（移除原草案模块三 `allowed_origins` / `allowed_endpoints` / `disallow_tools`）**：
  1. **跨端兼容性硬伤**：真实翻译业务涵盖 Chrome/Edge 商店扩展、开发者模式离线解压扩展（随机本地扩展 ID）、iOS/macOS Safari 与 Firefox（每设备动态随机 UUID）、官方网页端 PDF/文档翻译（`https://app.immersivetranslate.com`）以及多款第三方翻译插件。在 Key 上绑死扩展 `Origin` 会导致非 Chrome 商店场景大面积误杀与售后报错；且静态 HTTP `Origin` 在非浏览器脚本中可被抓包伪造。
  2. **既有风控与资损隔离能力已完备**：RelayMux 现有 `api_keys` 已原生具备 **`allowed_models`（锁平价翻译模型，物理隔离高价模型）+ `budget_micro`（总额度封顶）+ `expires_at`（有效期控制）+ `rpm_limit` / `max_concurrency`（单人阅读频率与实时并发锁）+ `allowed_ips`**，足以在不引入数据库迁移与跨端误杀的前提下封顶财务风险（与主流行业网关实践一致）。
* **安全红线与其余 Non-Goals**：
  * 不放宽 `/api/v1/*`（Cookie 鉴权的 Admin / Portal 控制面）的跨站 CORS 禁用红线，永不输出 `Access-Control-Allow-Credentials: true`；
  * 不直接反射客户端 `Access-Control-Request-Headers`（严守白标防火墙，杜绝反射或暴露私有会话头）；
  * 不为无 `/v1` 前缀的 `/chat/completions` 新增数据面路由别名（保持单一规范路径 `/v1/chat/completions`）。

---

## 2. 模块一：浏览器扩展 CORS 与数据面跨域兼容

### 2.1 问题根因

1. [internal/domain/cors.go](../../internal/domain/cors.go) 中 `NormalizeCORSOrigin` 硬性限制 `scheme != "http" && scheme != "https"`，导致所有浏览器扩展来源被判非法。
2. [internal/api/cors.go](../../internal/api/cors.go) 中 `matchCORSOrigin` 在判断是否命中 `*` 之前先调用 `NormalizeCORSOrigin(requestOrigin)`，导致**即便管理员配置了 `cors_allowed_origins = ["*"]`，所有浏览器扩展的 `OPTIONS` 预检依然返回 `403 Forbidden`**。
3. Microsoft Edge 地址栏 UI 将扩展地址展示为 `extension://<id>`，但底层 Chromium 网络栈实际发出的 HTTP 请求头为 `Origin: chrome-extension://<id>`；若原样保留 `extension://` 会导致管理员从 Edge 复制白名单后无法匹配真实请求。
4. `applyDataPlaneCORS` 仅匹配 `/v1/` 前缀，未覆盖 `/v1beta/`（Gemini）与 `/v2/`（Usage/Ledger）。
5. `Access-Control-Allow-Headers` 静态白名单偏窄，缺少 `Accept`、`X-API-Key`、`anthropic-version`、`x-goog-api-key`、`HTTP-Referer`、`X-Title`、`X-Requested-With` 等主流 AI 客户端与浏览器常用头。
6. `effectiveCORSOrigins` 每次处理带 `Origin` 请求（含未鉴权 `OPTIONS` 预检）均直接调用 `s.fullStore.ConsoleConfig(ctx)` 裸查 `settings` 表并反序列化校验，缺少内存热缓存保护。

### 2.2 Origin 规范化规则（`internal/domain/cors.go`）

扩展 `NormalizeCORSOrigin(raw string) (string, error)`：

| Scheme 类型 | 输入允许的 Scheme | Host 校验规则 | Port 规则 | 规范化输出示例 |
|---|---|---|---|---|
| Web 来源 | `http`、`https` | 保持既有域名/IP 校验（小写、禁止 path/query/fragment/userinfo） | 去掉默认端口 `80`/`443` | `https://app.immersivetranslate.com` |
| 浏览器扩展来源 | `chrome-extension`、`moz-extension`、`safari-web-extension` | 非空、长度 `1..128`、仅允许 `[a-z0-9._-]`（转小写）；禁止 path（除空或 `/`）、query、fragment、userinfo | **禁止携带端口**（`u.Port() != ""` 报错） | `chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh` |
| Edge 地址栏扩展别名 | `extension` | 同浏览器扩展来源校验规则 | **禁止携带端口** | **统一折叠为 `chrome-extension://<host>`**（对齐 Chromium 真实报文头） |
| 通配符 | `*` | — | — | `*` |
| 明确拒绝 | `null`、`file`、`javascript`、`data`、`ws`、`wss` 等 | 一律返回 `ErrInvalidConfig` | — | 拒绝 |

### 2.3 数据面 CORS 中间件与热缓存改造（`internal/api/cors.go`）

> **文件行数红线注意**：[internal/api/server.go](../../internal/api/server.go) 当前已 `578` 行（上限 `600` 行）。新增的 CORS 缓存结构与方法全部内聚在 [internal/api/cors.go](../../internal/api/cors.go)（当前仅 `104` 行），`Server` 结构体仅持有单个轻量指针/值字段。

1. **路径覆盖范围**：
   ```go
   func isDataPlaneCORSPath(p string) bool {
       return strings.HasPrefix(p, "/v1/") ||
           strings.HasPrefix(p, "/v1beta/") ||
           strings.HasPrefix(p, "/v2/")
   }
   ```
   仍严格排除 `/api/v1/*`、`/health`、`/mcp` 与 SPA 前端路径。

2. **5 秒内存热缓存 + 后台改配置主动失效**：
   * 在 `internal/api/cors.go` 中实现并发安全的 `corsOriginsCache`（`TTL = 5 * time.Second`）：
     * 缓存未过期时直接返回已加载的 `[]string`，避免高频未鉴权 `OPTIONS` 预检产生数据库查询与 JSON 解析开销；
     * 若 `ConsoleConfig` 读取返回空列表，则回退至启动参数 `s.corsAllowedOrigins`（`RELAYMUX_CORS_ALLOWED_ORIGINS`）；
     * 在 [internal/api/admin_settings_m5.go](../../internal/api/admin_settings_m5.go) 处理 `PUT /api/v1/admin/settings` 保存成功后调用 `s.invalidateCORSCache()`，确保管理员修改白名单后立即生效（测试中零等待）。

3. **精确白名单与通配符 `*` 匹配规则**：
   * `matchCORSOrigin(requestOrigin, allowed)` 调用更新后的 `domain.NormalizeCORSOrigin(requestOrigin)`：
     * 非法 Origin（如 `null`、`file://`）或裸 `"*"` 请求头 → 直接返回 `false`（`OPTIONS` 返回 `403`）；
     * 命中精确白名单项（`entry == normReq`）→ 返回规范化或原始合法 `requestOrigin`（当请求头为真实浏览器 `chrome-extension://...` 而管理员录入的是 `extension://...` 时，因入库已折叠为 `chrome-extension://...`，直接精确命中）；
     * 命中 `*` → 返回 `"*"`。

4. **静态 `Access-Control-Allow-Headers` 白名单扩展（严守白标防火墙）**：
   * **禁止**直接反射客户端的 `Access-Control-Request-Headers`（防止泄露或放行内部私有会话头，如 `TestM17SessionFirewall` 验证的 `CommandCode-Session-Id`）。
   * 非 `/v1/media/` 数据面预检静态白名单更新为：
     ```text
     Authorization, Content-Type, Accept, X-API-Key, anthropic-version, x-goog-api-key, HTTP-Referer, X-Title, X-Requested-With, Idempotency-Key, X-RelayMux-Zone, Session-Id, X-Session-Id, X-Session-Affinity, X-Conversation-Id
     ```
   * 同步更新 [internal/api/whitelabel_firewall_test.go](../../internal/api/whitelabel_firewall_test.go) 中的期望头字符串，同时保留「`CommandCode-Session-Id` 绝对不可出现在响应头中」的断言。

5. **Admin 控制台 CORS 提示文案更新**：
   * 更新 [web/src/apps/admin/i18n/zh-ops.ts](../../web/src/apps/admin/i18n/zh-ops.ts) 与 [web/src/apps/admin/i18n/en-ops.ts](../../web/src/apps/admin/i18n/en-ops.ts) 中的 `corsAllowedOriginsLabel`、`corsAllowedOriginsPlaceholder`、`corsAllowedOriginsHint`：
     * 标注覆盖 `/v1/*`、`/v1beta/*`、`/v2/*` 数据面接口（`/api/v1/*` 永远禁止跨站 CORS）；
     * 示例中补充 `chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh` 与 `*` 说明（若需同时兼容网页客户端及 Safari/Firefox 等多浏览器插件，可直接填 `*`）。

---

## 3. 模块二：OpenAI Chat 思考参数兼容（`thinking` / `enable_thinking`）

### 3.1 问题根因

当前 [internal/protocol/reasoning.go](../../internal/protocol/reasoning.go) 中：
* `decodeOpenAIChatReasoning(m)` 仅读取 `m["reasoning_effort"]`；
* 沉浸式翻译、OneAPI 生态、火山方舟（Ark）、DeepSeek、Qwen/DashScope、vLLM/SGLang 及 Cherry Studio 等客户端在请求 `/v1/chat/completions` 时常发送以下非 OpenAI 标准字段控制思考开关：
  * `{"thinking": {"type": "disabled"}}`（或 `enabled` / `adaptive` + `budget_tokens`）
  * `{"enable_thinking": false}`（或 `true`，可选 `thinking_budget`）
  * `{"chat_template_kwargs": {"enable_thinking": false}}`（vLLM / SGLang 模板参数）
* 当该模型在 RelayMux 后端路由到跨协议上游（OpenAI Responses / Anthropic / Gemini）时，`req.Reasoning` 为 `nil`，导致关闭思考指令被完全丢弃。

### 3.2 解码优先级与映射规则

在 [internal/protocol/reasoning.go](../../internal/protocol/reasoning.go) 中抽离共享的 `decodeThinkingObject(raw any) *ReasoningConfig`（同时供 `decodeAnthropicReasoning` 和 `decodeOpenAIChatReasoning` 复用），更新 `decodeOpenAIChatReasoning(m map[string]any) *ReasoningConfig` 按以下优先级解析：

1. **优先级 1：`reasoning_effort`（标准 OpenAI 字段，100% 向后兼容）**
   * `none` / `off` / `disabled` → `{Mode: "disabled"}`
   * `minimal` / `low` → `{Mode: "enabled", Effort: "low"}`
   * `medium` / `med` / `default` → `{Mode: "enabled", Effort: "medium"}`
   * `high` / `xhigh` / `max` → `{Mode: "enabled", Effort: "high"}`
2. **优先级 2：`thinking` 对象（Anthropic / Ark / DeepSeek / 沉浸式翻译格式）**
   * `{"type": "disabled"}` → `{Mode: "disabled"}`
   * `{"type": "adaptive"}` → `{Mode: "adaptive"}`
   * `{"type": "enabled", "budget_tokens": N}`：
     * 若显式提供 `budget_tokens <= 0` → `{Mode: "disabled"}`
     * 否则 → `{Mode: "enabled", BudgetTokens: N}`（`N > 0` 时保留预算）
   * 仅提供 `budget_tokens` 无 `type`：同现有 Anthropic 逻辑（`<= 0` 为 `disabled`，`> 0` 为 `enabled`）。
3. **优先级 3：顶层 `enable_thinking` 布尔值（Qwen / DashScope / SiliconFlow 格式）**
   * 仅当 `m["enable_thinking"]` 明确为 `bool` 类型时生效（避免缺失字段被零值误判）：
     * `false` → `{Mode: "disabled"}`
     * `true` → `{Mode: "enabled", BudgetTokens: firstPosInt64(m["thinking_budget"])}`
4. **优先级 4：`chat_template_kwargs.enable_thinking` 布尔值（vLLM / SGLang 自托管格式）**
   * 当 `m["chat_template_kwargs"]` 为 `map[string]any` 且其中 `enable_thinking` 明确为 `bool` 类型时：
     * `false` → `{Mode: "disabled"}`
     * `true` → `{Mode: "enabled", BudgetTokens: firstPosInt64(m["thinking_budget"])}`

### 3.3 跨协议 vs 同协议处理边界

* **跨协议转发（`proto != request.SourceProtocol`）**：
  * 自动通过 `EncodeRequest` → `applyOpenAIResponsesReasoning` / `applyAnthropicReasoning` / `applyGeminiReasoning` 转换为目标协议原生格式：
    * OpenAI Responses：`{"reasoning": {"effort": "none"}}`
    * Anthropic：`{"thinking": {"type": "disabled"}}`
    * Gemini：`{"generationConfig": {"thinkingConfig": {"thinkingBudget": 0}}}`
* **同协议透传（`OpenAI Chat → OpenAI Chat`）**：
  * `prepareSameProtocolBody` 保持**原样透传**客户端原始字段，不强行删改 `thinking` 或盲目注入 `reasoning_effort`——避免对火山方舟 / DeepSeek 官方等要求保留原字段、或对严格校验未知字段的上游触发 `400 Bad Request`。
  * 若后续遇到某些同协议 OpenAI Chat 上游仅认 `reasoning_effort`、不认 `thinking`，可再通过 `Provider.OutboundProfile` 显式开关做定向改写，不在本次做隐式全局改写。

---

## 4. 实施清单与分层架构检查

严格遵守 RelayMux `L0 → L5` 单向依赖 DAG 与单文件 `<= 600 LOC` 门禁，**零数据库迁移、零 Red Tier（`store` / `auth` / `ledger`）侵入**：

| 层级 | 文件 | 当前行数 | 变更类型 | 说明 |
|---|---|---:|---|---|
| **L0 Domain** | `internal/domain/cors.go` | 112 | 修改 | 扩展 `NormalizeCORSOrigin` 支持浏览器扩展 scheme，并将 `extension://` 折叠为 `chrome-extension://` |
| **L0 Domain** | `internal/domain/cors_test.go` | — | 新增 | 覆盖扩展 Origin、`extension://` 折叠、端口/路径/非法 scheme 拒绝单测 |
| **L4 Protocol** | `internal/protocol/reasoning.go` | 291 | 修改 | 抽离 `decodeThinkingObject`；`decodeOpenAIChatReasoning` 按 4 级优先级兼容 `thinking`、`enable_thinking`、`chat_template_kwargs.enable_thinking` |
| **L4 Protocol** | `internal/protocol/reasoning_test.go` | — | 修改 | 覆盖 4 级优先级跨协议编码与同协议原样透传回归测试 |
| **L5 API** | `internal/api/cors.go` | 104 | 修改 | 扩展 `/v1beta/`、`/v2/` 路径覆盖、静态允许头扩展、兼容扩展 Origin 与 `*`、增加 5 秒内存热缓存 |
| **L5 API** | `internal/api/server.go` | 578 | 微调 | `Server` 结构体增加 1 行 `corsCache` 字段（不新增多余逻辑，严守 `<= 600` 行红线） |
| **L5 API** | `internal/api/admin_settings_m5.go` | — | 微调 | `PUT /api/v1/admin/settings` 成功后主动调用 `s.invalidateCORSCache()` |
| **L5 API** | `internal/api/whitelabel_firewall_test.go` | 578 | 修改 | 同步静态 `Access-Control-Allow-Headers` 断言并新增扩展 Origin / `*` / `/v1beta/` / `/api/v1/*` CORS 回归用例（或拆分至独立 `cors_test.go` 保持单测清晰） |
| **L5 Web** | `web/src/apps/admin/i18n/{zh,en}-ops.ts` | ~450 | 修改 | 更新全局 CORS 配置项标题、Placeholder 与说明文案 |

---

## 5. 测试与验收清单

### 5.1 自动化测试（Go + 前端）

1. **CORS 单元与集成测试**：
   * `NormalizeCORSOrigin` 接受 `http`/`https`/`chrome-extension`/`moz-extension`/`safari-web-extension`，将 `extension://amkbmndfnliijdhojkpoglbnaaahippg` 规范化为 `chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg`，拒绝 `null`、`file://`、带端口/路径/查询串的扩展 Origin 及非法字符；
   * `cors_allowed_origins = ["*"]` 时：`OPTIONS /v1/chat/completions`、`OPTIONS /v1beta/models/gemini:generateContent`、`OPTIONS /v2/usage` 带 `Origin: chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh` 或 `safari-web-extension://1234-5678` 返回 `204` 且带 `Access-Control-Allow-Origin: *`；带 `Origin: null` 仍返回 `403`；
   * 精确配置 `extension://amkbmndfnliijdhojkpoglbnaaahippg` 时，收到 `Origin: chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg` 正常命中返回该 Origin；
   * 后台 `PUT /api/v1/admin/settings` 修改 `cors_allowed_origins` 后立即生效（缓存主动失效）；
   * `/api/v1/*` 依然永不返回任何 CORS 响应头；
   * `TestM17SessionFirewall` 通过（`CommandCode-Session-Id` 等私有会话头仍绝不出现在 `Access-Control-Allow-Headers` 中）。
2. **思考参数兼容测试**（`internal/protocol/reasoning_test.go`）：
   * OpenAI Chat 输入 `thinking: {"type":"disabled"}` → 跨协议转 Responses (`reasoning.effort="none"`)、Anthropic (`thinking.type="disabled"`)、Gemini (`thinkingBudget=0`)；
   * OpenAI Chat 输入 `thinking: {"type":"enabled", "budget_tokens": 4096}` → 跨协议保留预算/对应 `effort`；
   * OpenAI Chat 输入 `enable_thinking: false` 及 `chat_template_kwargs: {"enable_thinking": false}` → 跨协议均关闭思考；
   * 优先级校验：`reasoning_effort` > `thinking` > `enable_thinking` > `chat_template_kwargs.enable_thinking`；
   * 同协议 `OpenAI Chat → OpenAI Chat` 仍保留原样透传不破坏既有测试。
3. **架构与前端门禁**：
   * `gofmt -l .`、`go vet ./...`、`go test ./...`（含 `internal/archtest` DAG 与 600 LOC 门禁）全部通过；
   * `web` 目录 `pnpm run typecheck`、`pnpm run lint`、`pnpm run check:loc`、`pnpm run build`、`pnpm run check:whitelabel`、`pnpm run check:i18n` 全部通过。

### 5.2 现网沉浸式翻译实测验收（上线后）

1. 在 Admin → 设置 → CORS 白名单中配置 `*`（同时兼容 Chrome/Edge/Safari/Firefox 扩展及 `https://app.immersivetranslate.com` 网页版 PDF/文档翻译）；
2. 按需创建翻译用虚拟 API Key（使用现有 `allowed_models = ["deepseek-v4.1-flash"]`、`budget_micro`、`rpm_limit`、`max_concurrency`、`expires_at` 控制成本与并发）；
3. 在沉浸式翻译「OpenAI / 自定义 API 接口地址」中填入完整路径 **`https://www.wanflux.com/v1/chat/completions`**，保持扩展默认请求体（含 `{"thinking": {"type": "disabled"}}`）：
   * 点击「测试服务」、网页双语翻译与流式翻译均正常返回译文；
   * 后台用量明细确认 `reasoning_tokens == 0`，无空内容截断或思考 Token 膨胀。
