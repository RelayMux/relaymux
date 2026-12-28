# 模型思考能力两态开关、`-nothinking` 后缀与出站实测开发实施方案

> **状态**：已实施（`v0.5.9`，**方案 A · 极简两态设计**，零数据库迁移、零 Red Tier 改动、零模型档位字典维护）  
> **目标仓库**：`relaymux`（基线版本 `v0.5.8`）  
> **前置背景**：承接 [browser-extension-cors-reasoning-and-key-policy.md](browser-extension-cors-reasoning-and-key-policy.md)（`v0.5.7`–`v0.5.8`）沉浸式翻译现网实测结论——客户端默认仅发 `{model, messages, temperature}` 时，出厂默认开启深度思考的上游（如 `deepseek-v4.1-flash`）每段译文会额外产生 150～580 个隐藏思考 Token，将耗时拖慢至 `4–8s`、输出成本放大 `4–5×`。

---

## 1. 核心思想与架构选型（方案 A · 极简两态）

### 1.1 三句话定调

1. **只管「两态开关」，绝不维护全网模型档位字典**：模型思考策略仅收敛为 **`passthrough`（透传，默认）** 与 **`disabled`（强制关闭思考）** 两态。各厂商思考强度枚举完全不统一（`minimal`/`xhigh`/`max`、`budget_tokens` vs `output_config.effort`、纯二元开关等），商业按量计费场景下客户开启高思考本就按实际 `reasoning_tokens` 自费并受既有预算/RPM/并发封顶保护；**透传模式直接原样转发客户端意图，RelayMux 永远无需替厂商维护档位字典**。
2. **「关闭思考 ≠ 不传参」，提供标准别名 + `-nothinking` 双路径**：原思考模型（如 `deepseek-v4.1-flash`）保持默认透传不动，专业工具（Cursor / Claude Code / Cherry Studio）照常识别标准名与思考按钮；面向沉浸式翻译等零配置工具时，同时提供两条零查字典路径——**① 一键派生标准非思考模型**（如 `deepseek-chat` 设为强制关闭）；**② 可选 `-nothinking` 虚拟后缀**（直接请求 `deepseek-v4.1-flash-nothinking`，鉴权与账本严格绑定基础模型）。
3. **四层机制兜死出站关闭参数正确性**：标准协议固定映射 + 仅 5 种 `openai_chat` 方言预设 → 注入前先清掉客户端旧思考字段（同步补齐同协议直通盲区） → 上线前 Admin **「一键实测关闭思考」** 探针实锤 `reasoning_tokens == 0` → 上线后复用 `usage_records.reasoning_tokens` 持续可观测。

### 1.2 为什么不直接照搬 New API 的做法？

严守 [ARCHITECTURE.md](../ARCHITECTURE.md) 的 **Model-First 统一目录**、**无 `switch (vendor)`**、**`L0–L5` 单向 DAG** 与 [code-standards.md](../code-standards.md) **Clean-Room 版权红线**：

| 维度 | New API 做法 | 直接照搬的缺陷 | RelayMux 方案 A 改法 |
|---|---|---|---|
| **关闭思考控制** | 在渠道上手填原始 JSON `param_override` | RelayMux 单个公开模型可挂载多条异构协议主备路由（Failover），渠道手写死 JSON 在切换协议时会失效或报 `400` | **模型声明「关不关」（`reasoning_policy.mode`）× 供应商声明「怎么关」（`reasoning_dialect`）** 两层解耦，主备跨协议无缝生效 |
| **同协议直通盲区** | 发送前直接改写渠道 JSON | RelayMux 同协议转发（`proto == SourceProtocol`）走 [outbound.go](../../internal/protocol/outbound.go) `prepareSameProtocolBody` 原样透传，会绕过模型策略 | 仅当命中 `ForceDisableReasoning` 时在同协议路径先清理冲突旧字段再写入关闭指令；**默认透传模式仍保持 100% 原样零改动** |
| **模型名后缀** | 硬编码 `-low`/`-medium`/`-high`/`-thinking` 后缀，不兼容靠站长加黑名单 | 不同模型合法字符完全不统一，容易发错字段触发上游 `400`，且后缀易被用于绕过 Key 白名单 | **仅支持 `-nothinking`（及 `-no-thinking`）关闭后缀**；精确模型匹配绝对优先，回退命中基础模型后权限/限流/账本全绑定 `baseModel.ID` |
| **参数正确性验证** | 改完配置靠手工发请求盲测 | 极易踩「上游报 `400`」或「返回 `200` 但静默忽略参数、后台照样狂想」两大坑 | Admin 内置 **「一键实测关闭思考」** 极短真实探针（`max_tokens: 16`），实测输出 HTTP 状态、`reasoning_tokens == 0` 与正文是否正常 |

### 1.3 明确 Non-Goals

* **零 SQL 迁移、零 Red Tier 侵入**：复用既有 `models.capabilities_json`（`0013_model_capabilities.sql`）与 `providers.outbound_profile_json`（`0011_provider_outbound_profiles.sql`），不修改 `migrations/`、`internal/store/`、`internal/auth/`、`internal/ledger/`、`internal/router/`、`internal/egress/`。
* **不做平台级思考程度钳制（`max_effort` / `fixed`）与 `-low`/`-medium`/`-high` 后缀**：彻底避免维护各厂商持续演进的合法档位字典。
* **不做通用原始 JSON `param_override` 引擎**：防止破坏跨协议 Failover、污染会话隔离头或引入安全风险。
* **不做全局 `thinking_to_content`（`<think>` 拼入正文）**：防止思考链污染译文、JSON Schema 结构化输出与 Tool Calling。

---

## 2. 数据契约（`L0 · internal/domain`）

### 2.1 模型级两态思考开关（`models.capabilities_json`）

新建 `internal/domain/reasoning_policy.go`，在 `models.capabilities_json` 中挂载轻量可选对象 `reasoning_policy`（与既有 `"reasoning": true/false` 及 `"music_transcription"` 正交共存）：

```json
{
  "reasoning": true,
  "reasoning_policy": {
    "mode": "passthrough",
    "allow_nothinking_suffix": true
  }
}
```

```go
type ReasoningPolicyMode string

const (
	ReasoningModePassthrough ReasoningPolicyMode = "passthrough" // 默认：开启思考 / 原样透传
	ReasoningModeDisabled    ReasoningPolicyMode = "disabled"    // 强制关闭思考（主动下发关闭指令）
)

type ReasoningPolicy struct {
	Mode                  ReasoningPolicyMode `json:"mode,omitempty"`
	AllowNoThinkingSuffix *bool               `json:"allow_nothinking_suffix,omitempty"`
}
```

#### 入库强校验与推导规则（接入 [internal/domain/music_transcription.go](../../internal/domain/music_transcription.go) 的 `NormalizeCapabilitiesJSON`）

1. **未知字段拒绝**：使用 `json.Decoder.DisallowUnknownFields()` 校验 `reasoning_policy`，防止拼写错误静默失效；若存在 `"reasoning"` 键则必须是布尔值，否则返回 `domain.ErrInvalidConfig`（Admin API `400`）。
2. **枚举校验**：`mode` 仅允许 `""`（自动归一为 `"passthrough"`）、`"passthrough"`、`"disabled"`；其余一律返回 `domain.ErrInvalidConfig`。
3. **后缀允许判定 `ModelAllowsNoThinkingSuffix(raw string) bool`**：
   * `mode == "disabled"` 时恒返回 `false`（模型本身已关闭思考，拒绝后缀解析）；
   * `mode == "passthrough"` 时：若显式设置了 `allow_nothinking_suffix` 则取其值；未显式设置时，仅当 `"reasoning": true` 默认返回 `true`（兼容存量思考模型零配置支持 `-nothinking`），非思考模型返回 `false`。

### 2.2 白标与公开目录能力投影（`PublicModelCapabilities`）

新增 `domain.PublicModelCapabilities(raw string) map[string]any`，统一替换 `GET /v1/models`（[dataplane.go](../../internal/api/dataplane.go)）、`GET /api/v1/public/models`（[public_portal_handlers.go](../../internal/api/public_portal_handlers.go)）与 `storefrontModels`（[discovery.go](../../internal/api/discovery.go)）中的 `ParseModelCapabilities`：

* 从公网响应中剔除内部 `reasoning_policy` 对象；
* 当 `reasoning_policy.mode == "disabled"` 时，公开能力中的 `"reasoning"` 强制投影为 `false`（确保 `deepseek-chat` 等非思考模型在商城、文档与 `/v1/models` 中准确呈现非思考身份）；
* 100% 通过 `TestWhiteLabelJSONFirewallAndAdminTOTP` 白标防火墙校验；
* Admin 接口 `/api/v1/admin/models` 保持返回完整 `capabilities_json` 供管理台表单回显。

### 2.3 供应商出站关闭思考方言（`Provider.OutboundProfile.ReasoningDialect`）

在 [internal/domain/outbound_profile.go](../../internal/domain/outbound_profile.go) 为 `OutboundProfile` 新增可选枚举 `ReasoningDialect`（仅用于解决 `openai_chat` 生态方言分裂与纯非思考上游保护，收敛为 5 个清晰值）：

```go
type ReasoningDialect string

const (
	ReasoningDialectAuto           ReasoningDialect = ""                // 默认：标准协议（Chat 发 reasoning_effort="none"；Responses/Anthropic/Gemini 按官方标准）
	ReasoningDialectThinkingObject ReasoningDialect = "thinking_object" // 火山方舟 Ark / 智谱 GLM：{"thinking": {"type": "disabled"}}
	ReasoningDialectEnableThinking ReasoningDialect = "enable_thinking" // 阿里百炼 DashScope / 硅基流动：{"enable_thinking": false}
	ReasoningDialectChatTemplate   ReasoningDialect = "chat_template"   // 自托管 vLLM / SGLang：{"chat_template_kwargs": {"enable_thinking": false}}
	ReasoningDialectOmit           ReasoningDialect = "omit"            // 纯非思考上游保护：仅清理客户端思考字段，不额外注入任何关闭参数（防 400 Unknown field）
)
```

`OutboundProfile.Validate()` 新增对 `ReasoningDialect` 的白名单枚举校验，非法值返回 `ErrInvalidConfig`。

---

## 3. 四层参数正确性保证与协议数据面引擎（`L4 · protocol` & `L5 · api`）

### 3.1 第一层（源头防错）：标准协议固定映射 + 仅 5 种 `openai_chat` 方言

在「强制关闭思考」模式下，网关按最终命中的南向协议与 `Provider.OutboundProfile.ReasoningDialect` 输出无歧义关闭指令：

| 南向协议（`ReplyProtocol(p)`） | `ReasoningDialect` | 最终出站关闭指令 | 典型适用上游 |
|---|---|---|---|
| `openai_responses` | 任意非 `omit` | `{"reasoning": {"effort": "none"}}` | OpenAI / Command Code / Azure Responses |
| `anthropic`（含 Vertex Anthropic / Bedrock `invoke`） | 任意非 `omit` | `{"thinking": {"type": "disabled"}}` | Anthropic / 兼容 Messages API 上游 |
| `gemini`（含 Vertex Gemini） | 任意非 `omit` | `{"generationConfig": {"thinkingConfig": {"thinkingBudget": 0}}}` | Google Gemini / Vertex AI |
| `bedrock_converse` | 任意 | 不注入推理开启字段（Converse 默认关闭推理） | AWS Bedrock Converse |
| `openai_chat` | `""`（默认标准） | `{"reasoning_effort": "none"}` | OpenAI / OpenRouter / Command Code / Groq |
| `openai_chat` | `"thinking_object"` | `{"thinking": {"type": "disabled"}}` | 火山方舟（Ark）/ 智谱 GLM |
| `openai_chat` | `"enable_thinking"` | `{"enable_thinking": false}` | 阿里百炼（DashScope）/ 硅基流动 |
| `openai_chat` | `"chat_template"` | `{"chat_template_kwargs": {"enable_thinking": false}}`（保留同对象内其他键） | 自托管 vLLM / SGLang |
| **任意协议** | `"omit"` | **仅剥离客户端旧思考字段，不注入任何关闭参数** | 纯非思考上游（严格校验未知字段防 `400`） |

**纯非思考模型天然隔离**：同一供应商下本身不带思考的模型（如 `gpt-4o-mini`、`claude-haiku`）在 RelayMux 中保持默认 `passthrough` 模式，网关压根不会向其注入任何思考字段。

### 3.2 第二层（报文防冲突 + 消除同协议直通盲区）：先清理后注入

在 `CanonicalRequest`（[internal/protocol/ir.go](../../internal/protocol/ir.go)）中新增 `ForceDisableReasoning bool` 标记，由 `protocol.ApplyModelReasoningPolicy(&canonReq, model.CapabilitiesJSON, forceNoThinking)` 在模型鉴权通过后设置：

1. **透传模式（`!req.ForceDisableReasoning`）**：
   * **同协议路径（`proto == request.SourceProtocol`）**：`prepareSameProtocolBody` **保持 100% 原样透传**（不触碰客户端发送的 `minimal` / `xhigh` / `max` / `budget_tokens` / `thinking` / `enable_thinking`，确保既有 `TestOpenAIChatThinkingAndEnableThinkingCompatibility` 零回归）。
   * **跨协议路径（`proto != request.SourceProtocol`）**：沿用既有 `EncodeRequest` 逻辑，同时在 [internal/protocol/reasoning.go](../../internal/protocol/reasoning.go) 的 `decodeOpenAIChatReasoning` 与 `decodeOpenAIResponsesReasoning` 中补齐 OpenRouter/Cline/LobeChat 的 `reasoning` 对象解码（`enabled: false` / `effort: "none"` / `max_tokens`），使这类客户端跨协议关思考也能正确生效。
2. **强制关闭模式（`req.ForceDisableReasoning == true`，来自模型 `mode == "disabled"` 或 `-nothinking` 后缀）**：
   * 同步设置 `req.Reasoning = &ReasoningConfig{Mode: "disabled"}` 且 `req.ModelSupportsReasoning = false`（彻底阻断跨协议长 `max_tokens >= 16384` 时自动收敛为 `adaptive/medium` 的规则）；
   * 在 [internal/protocol/outbound.go](../../internal/protocol/outbound.go) 的 `PrepareInferenceUpstream` 中，无论同协议还是跨协议，统一调用新建的 `internal/protocol/reasoning_outbound.go` 执行两步原子改写：
     1. **先彻底清理所有冲突旧思考字段**（防止阿里百炼/火山方舟因 `reasoning_effort` 与 `enable_thinking`/`thinking` 并存直接 `400`）：
        * `openai_chat`：删除 `reasoning_effort`、`reasoning`、`thinking`、`enable_thinking`、`thinking_budget`，并从 `chat_template_kwargs` 移除 `enable_thinking` 与 `thinking_budget`（若该对象变空则一并删除）；
        * `openai_responses`：删除 `reasoning`；
        * `anthropic`：删除 `thinking`，并从 `output_config` 移除 `effort`（若变空则删除）；
        * `gemini`：从 `generationConfig` 移除 `thinkingConfig`。
     2. **再按上表写入唯一对应的关闭指令**（当 `dialect == "omit"` 时仅完成步骤 1，不写入任何字段）。

### 3.3 可选 `-nothinking` 虚拟后缀解析与安全/账本不变量（`internal/api/dataplane_reasoning.go`）

> **LOC 红线保护**：[internal/api/dataplane.go](../../internal/api/dataplane.go) 当前 `528` 行（上限 `600` 行）。将两阶段模型查找与策略绑定抽入独立文件 `internal/api/dataplane_reasoning.go`（约 `65` 行），`dataplane.go` 仅改动约 `8` 行。

1. **后缀解析（`protocol.ParseNoThinkingSuffix`）**：仅识别尾缀 `-nothinking` 与兼容别名 `-no-thinking`（大小写不敏感匹配尾缀，保留 `baseID` 原始大小写且 `baseID != ""`）。**不解析任何强度或数字后缀**，绝不误伤 `gpt-4o-2024-11-20` 或 `qwen2.5-72b`。
2. **两阶段模型查找（精确优先 → 受控回退）**：
   * 保留客户端原始模型名 `requestedModel := canonReq.Model`；
   * **阶段一**：先精确查询 `s.fullStore.GetModel(ctx, requestedModel)`：
     * 命中记录时：若 `!model.Enabled` → **直接返回 `404 model_not_found`**（管理员显式禁用的同名模型绝不回退拆后缀！）；模态匹配即命中，`forceNoThinking = false`。
   * **阶段二**：仅当精确查找返回 `domain.ErrNotFound` 且 `op == ""`（LLM 推理，排除 embedding）时，解析 `baseID, ok := protocol.ParseNoThinkingSuffix(requestedModel)`；
     * 回查 `baseModel`：仅当 `baseModel.Enabled && baseModel.Modality == domain.ModalityLLM && domain.ModelAllowsNoThinkingSuffix(baseModel.CapabilitiesJSON)` 时命中 `baseModel`，设置 `canonReq.Model = baseModel.ID` 与 `forceNoThinking = true`；否则返回 `404`。
3. **权限、风控与账本不变量**：
   * `auth.CheckModelAccess`（`AccessTier ∩ APIKey.AllowedModels`）、3 层限流、护栏、动态预扣、`HoldRequest.ModelID`、`UsageRecord.ModelID`、路由选择与毛利校验 **100% 绑定真实 `baseModel.ID`**（无权限逃逸，无孤儿账本 ID）；
   * `relayAndSettle`（流式 & 非流式）与 `sanitizeUpstreamError` 接收 `requestedModel`，确保响应中的 `model` 字段回显客户端请求的 `xxx-nothinking`，兼容严格校验 `response.model == request.model` 的 SDK。

### 3.4 第三层（上线前实锤）：Admin「一键实测关闭思考」探针

为在配置上线前 100% 实锤「上游接受参数且未静默忽略」，在新建文件 `internal/api/admin_reasoning_probe.go`（约 `185` 行）提供人工触发的极短真实探针接口，[internal/api/server.go](../../internal/api/server.go)（当前 `579` 行）仅增加 **1 行** 路由注册以严守 `<= 600 LOC` 红线：

* **端点**：`POST /api/v1/admin/models/{id}/probe-reasoning-disable`（`s.requireAdmin`，受 Admin Session + CSRF 保护）
* **请求体**（严格 JSON，可选）：`{"route_id": "..."}`（指定单条路由；留空则并发探测该模型下全部已启用路由，复用 `s.probeSem` 并发上限 `4`、单路由超时 `10s`）
* **探针执行原则**：
  1. 构造极短 `CanonicalRequest`：`Messages = [user: "Reply OK"]`，`MaxTokens = 16`（同时满足 OpenAI Responses 最低 `max_output_tokens >= 16` 门槛与单次 `< $0.0001` 极低开销），`Stream = false`，**强制 `ForceDisableReasoning = true` + `Reasoning = {Mode: "disabled"}`**；
  2. 直接复用 `protocol.PrepareInferenceUpstream` 走与生产数据面**完全一致**的关闭编码与方言链路，再经 `s.catalog.ResolveProxy` + `s.egress.DoProvider` 发送（严守 Fail-Closed 代理、SSRF 防护、云认证与 `egress.ScrubCredentials` 凭证脱敏）；
  3. **绝不产生客户账单、不写 `usage_records`**，仅记录结构化 `slog.Info` 管理员操作审计日志（零 Red Tier 改动）。
* **实测返回字段与四态判定（`verdict`）**：
  * 返回 `route_id`、`provider_id`、`provider_name`、`upstream_model`、`protocol`、`dialect`、`status_code`、`latency_ms`、`reasoning_tokens`、`output_tokens`、`has_thinking_block`、`content_ok`、`content_preview`（截断 `<= 64` 字符）、`verdict`、`error`（脱敏）。
  * **`verdict` 判定规则（覆盖全部两类真实线上坑）**：
    1. **`ok`（通过）**：HTTP `2xx`，且 `reasoning_tokens == 0`，且 `!has_thinking_block`，且 `content_ok == true`；
    2. **`ignored`（警告 · 上游静默忽略关闭参数）**：HTTP `2xx`，但满足任一异常信号——① `reasoning_tokens > 0`；② 响应含非空 `thinking` 块；③ `content == ""` 且 `stop_reason == "length"`（精准捕获 `v0.5.6` 上游把 `max_tokens` 全烧在隐藏思维链导致空正文的静默失效！）；
    3. **`rejected`（失败 · 参数被上游拒收）**：HTTP `4xx`（典型 `400`），返回脱敏错误摘要，提示检查供应商方言或该模型本身禁止关闭思考（如 `o3`、`gemini-2.5-pro`）；
    4. **`error`（失败 · 网络/代理/超时/5xx）**：未能完成推理探测。

### 3.5 第四层（上线后兜底）：复用既有 `usage_records.reasoning_tokens` 可观测性

RelayMux 结算链路（[dataplane_relay.go:200](../../internal/api/dataplane_relay.go#L200)）已对每笔请求记录真实 `reasoning_tokens`，并已在 Admin 请求明细抽屉（[RequestDetailDrawer.tsx:159](../../web/src/apps/admin/RequestDetailDrawer.tsx#L159)）与 Portal 用量明细抽屉（[PortalUsageDrawer.tsx:90](../../web/src/apps/portal/PortalUsageDrawer.tsx#L90)）完整展示。若上游日后悄悄调整协议导致某个「强制关闭思考」的模型重新出现 `reasoning_tokens > 0`，运维可直接在日志抽屉定位并复跑一键探针核查。

---

## 4. 零查字典体验与管理台交互设计（`L5 · web/src/apps/admin`）

1. **模型表单：「思考能力开关」极简分区（新建 `ModelReasoningSection.tsx`，约 120 行）**
   * 仅 `modality === "llm"` 时挂载于 [ModelFormPanel.tsx](../../web/src/apps/admin/ModelFormPanel.tsx)，并补齐 `AdminModel.capabilities_json` 类型与提交链路（编辑时无损保留 `capabilities_json` 中其他非思考键）：
     * **思考模式（两态选择）**：`透传模式（默认）` / `强制关闭思考（翻译与极速场景）`；
     * **透传模式展开 2 项**：`标记具备思考能力（reasoning）`、`允许 -nothinking 后缀快捷关闭`（仅具备思考能力时可用，默认勾选）；
     * **新建自动识别提示（不用查字典）**：新建模型输入 `model_id` 时，轻量匹配常见已知思考模型族（`o1`/`o3`/`o4`、`gpt-5`、`deepseek-r1`/`deepseek-reasoner`/`deepseek-v4`、`claude-3-7`/`claude-4`/`claude-sonnet-4`/`claude-opus-4`/`claude-5`、`gemini-2.5`/`gemini-3`/`gemini-4`、`qwen3`/`qwq`、`glm-z1`/`glm-4.5`、`kimi-k2-thinking` 等），自动预勾选 `reasoning` 并展示温和提示「检测到常见思考模型」（**仅作前端表单初值提示，管理员可随时覆盖，绝不进入后端运行时字典**）。
2. **一键「派生非思考版」（新建 `DeriveNonThinkingModal.tsx`，约 115 行）**
   * 在 [ModelRoutesInspectorDrawer.tsx](../../web/src/apps/admin/ModelRoutesInspectorDrawer.tsx) 对 `llm` 且非 `disabled` 模型提供 **「派生非思考版」** 按钮：
     * 弹窗仅需确认新模型 ID（默认 `{id}-fast`，可直接改为行业标准名如 `deepseek-chat`）与展示名；
     * 确认后直接调用既有 Admin 接口复制原模型定价/参考价绑定/策略，自动写入 `{"reasoning":false,"reasoning_policy":{"mode":"disabled"}}` 并复制全部已启用上游路由，完成后自动切到新模型路由抽屉方便立刻实测——**无需新增后端批量接口、零 Red Tier 改动**。
3. **路由抽屉：「一键实测关闭思考」（新建 `ReasoningDisableProbePanel.tsx`，约 110 行）**
   * 在 [ModelRoutesInspectorDrawer.tsx](../../web/src/apps/admin/ModelRoutesInspectorDrawer.tsx) 底部工具栏（`modality === "llm"` 且已挂路由时）新增 **「实测关闭思考」** 按钮；
   * 展示每条路由的实测结果卡片：`通过（reasoning=0）` / `警告（上游忽略关闭参数）` / `400 被拒`、耗时与正文预览。
4. **供应商出站配置：5 选 1「关闭思考方言」（[ProviderProfileFields.tsx](../../web/src/apps/admin/ProviderProfileFields.tsx) & [providerProfiles.ts](../../web/src/apps/admin/providerProfiles.ts)）**
   * 在非云标准出站面板新增 `Select`：**关闭思考方言（`reasoning_dialect`）**（默认标准协议 / 火山方舟与智谱 / 阿里百炼与硅基 / vLLM 与 SGLang / 纯非思考上游 `omit`）；
   * 在 `PROVIDER_PRESETS` 中为 `ark`、`zhipu` 自动带出 `"thinking_object"`，为 `dashscope` 自动带出 `"enable_thinking"`，为 `self-hosted` 自动带出 `"chat_template"`，其余保持默认 `""`。

---

## 5. 改动文件清单与架构红线核查（DAG & `<= 600 LOC`）

全部改动位于 **Yellow Tier**（`L0 domain`、`L4 protocol`、`L5 api/web`），**零数据库迁移、零 Red Tier（`store`/`auth`/`ledger`/`router`/`egress`）侵入**；下表「当前行数」均为与 `internal/archtest/ratchet_test.go` 及 `web/scripts/check-loc.mjs` 口径一致的物理行数：

| 层级 | 文件路径 | 当前行数 | 预计变更后行数 | 变更说明 |
|---|---|---:|---:|---|
| **L0 Domain** | `internal/domain/reasoning_policy.go` | —（新增） | ~110 | 定义两态 `ReasoningPolicy`、校验规则、`ModelAllowsNoThinkingSuffix` 与 `PublicModelCapabilities` 白标投影 |
| **L0 Domain** | `internal/domain/music_transcription.go` | 209 | ~228 | `NormalizeCapabilitiesJSON` 接入 `reasoning` / `reasoning_policy` 强校验 |
| **L0 Domain** | `internal/domain/outbound_profile.go` | 311 | ~330 | `OutboundProfile` 新增 5 选 1 `ReasoningDialect` 枚举与 `Validate()` 校验 |
| **L0 Domain** | `internal/domain/reasoning_policy_test.go` | —（新增） | —（单测） | 校验合法/非法策略、默认后缀推导、公开白标能力投影 |
| **L4 Protocol** | `internal/protocol/ir.go` | 107 | ~110 | `CanonicalRequest` 新增 `ForceDisableReasoning bool` |
| **L4 Protocol** | `internal/protocol/reasoning.go` | 319 | ~370 | 补齐 OpenRouter `reasoning` 对象解码、新增 `ParseNoThinkingSuffix` 与 `ApplyModelReasoningPolicy` |
| **L4 Protocol** | `internal/protocol/reasoning_outbound.go` | —（新增） | ~130 | 封装冲突旧思考字段清理 + 4 协议 × 5 方言关闭指令编码（保护 `request_encode.go` 不逼近 600 行） |
| **L4 Protocol** | `internal/protocol/outbound.go` | 208 | ~222 | `PrepareInferenceUpstream` 贯通 `ForceDisableReasoning` 与 `ReasoningDialect` 至同协议和跨协议路径 |
| **L4 Protocol** | `internal/protocol/request_encode.go` | 554 | ~562 | `prepareSameProtocolBody` 与 `EncodeRequest` 接入 `reasoning_outbound.go`（严守 `<= 600` 行） |
| **L4 Protocol** | `internal/protocol/reasoning_policy_test.go` | —（新增） | —（单测） | 覆盖透传零回归、强制关闭冲突字段清理、`-nothinking` 解析、4 协议 × 5 方言矩阵 |
| **L5 API** | `internal/api/dataplane_reasoning.go` | —（新增） | ~65 | 封装精确优先 → `-nothinking` 受控回退模型解析与策略绑定（保护 `dataplane.go` 不逼近 600 行） |
| **L5 API** | `internal/api/admin_reasoning_probe.go` | —（新增） | ~185 | 实现 `POST /api/v1/admin/models/{id}/probe-reasoning-disable` 一键实测探针与四态 `verdict` |
| **L5 API** | `internal/api/server.go` | 579 | 580 | 仅增 1 行探针路由注册（严守 `<= 600` 行） |
| **L5 API** | `internal/api/dataplane.go` | 528 | ~536 | `GET /v1/models` 切换 `PublicModelCapabilities`；接入 `resolveInferenceModelAndReasoning` |
| **L5 API** | `internal/api/dataplane_relay.go` | 305 | ~312 | 客户端响应回显 `requestedModel`，账本 `UsageRecord.ModelID` 严守真实 `model.ID` |
| **L5 API** | `internal/api/public_portal_handlers.go` | 328 | 328 | `/api/v1/public/models` 切换 `PublicModelCapabilities` |
| **L5 API** | `internal/api/discovery.go` | 474 | 474 | `storefrontModels` 切换 `PublicModelCapabilities` |
| **L5 API** | `internal/api/reasoning_policy_e2e_test.go` | —（新增） | —（单测） | 端到端 HTTP 回归：无参关闭、`-nothinking` 回退与防越权、禁用同名模型防回退、白标防火墙、一键实测探针四态验证 |
| **L5 Web** | `web/src/apps/admin/modelReasoningForm.ts` | —（新增） | ~70 | 思考能力表单纯函数（解析/无损合并 `capabilities_json`、已知思考模型族启发式识别） |
| **L5 Web** | `web/src/apps/admin/ModelReasoningSection.tsx` | —（新增） | ~70 | 两态思考开关、`-nothinking` 复选框与新建模型自动识别提示组件 |
| **L5 Web** | `web/src/apps/admin/ReasoningDisableProbePanel.tsx` | —（新增） | ~110 | 路由抽屉内嵌的一键实测关闭思考结果面板 |
| **L5 Web** | `web/src/apps/admin/DeriveNonThinkingModal.tsx` | —（新增） | ~115 | 一键派生非思考版模型（自动复制定价与启用路由）确认弹窗 |
| **L5 Web** | `web/src/apps/admin/ModelFormPanel.tsx` | 408 | ~435 | 接入 `ModelReasoningSection` 并无损合并提交 `capabilities_json` |
| **L5 Web** | `web/src/apps/admin/ModelRoutesInspectorDrawer.tsx` | 169 | ~205 | 增加「实测关闭思考」与「派生非思考版」入口 |
| **L5 Web** | `web/src/apps/admin/ProviderProfileFields.tsx` | 239 | ~256 | 新增 5 选 1 `reasoning_dialect` 下拉框 |
| **L5 Web** | `web/src/apps/admin/providerProfiles.ts` | 67 | ~74 | 为火山方舟、智谱、阿里百炼、vLLM 预设填入对应 `reasoning_dialect` |
| **L5 Web** | `web/src/apps/admin/types.ts` & `i18n/{en,zh}-*.ts` | 219 | ~240 | 补齐 `AdminModel.capabilities_json`、`reasoning_dialect`、探针结果类型与 100% 中英文词条 |

---

## 6. 测试与验收门禁清单

### 6.1 后端单元与端到端回归测试

1. **领域校验与白标投影（`internal/domain`）**：
   * 合法 `passthrough` / `disabled` 配置归一化通过；未知键名、非法 `mode`、非布尔 `reasoning` 均返回 `ErrInvalidConfig`；
   * `PublicModelCapabilities` 剔除 `reasoning_policy` 且对 `mode == "disabled"` 投影 `"reasoning": false`。
2. **两态协议与方言矩阵（`internal/protocol`）**：
   * **透传零回归**：默认 `passthrough` 下，同协议 `Chat → Chat` / `Responses → Responses` / `Anthropic → Anthropic` / `Gemini → Gemini` 100% 原样保留客户端 `minimal`/`xhigh`/`max`/`budget_tokens`/`thinking`/`enable_thinking`，`TestOpenAIChatThinkingAndEnableThinkingCompatibility` 全绿；
   * **强制关闭 + 冲突清理**：`mode == "disabled"` 或 `-nothinking` 下，无论客户端未传参（沉浸式翻译默认 `{model, messages, temperature}`）还是显式传入 `reasoning_effort: "high"` + `thinking: {"type":"enabled","budget_tokens":32000}` + `enable_thinking: true`，同协议与跨协议均先清掉全部旧思考字段，再按 4 协议 × 5 方言（含 `omit` 仅清理不注入）输出唯一关闭指令，且长 `max_tokens >= 16384` 不再误触发跨协议默认思考收敛；
   * **OpenRouter 对象兼容**：跨协议正确解码 `{"reasoning": {"enabled": false}}` 与 `{"reasoning": {"effort": "none"}}`。
3. **`-nothinking` 安全边界与一键实测探针（`internal/api`）**：
   * `deepseek-v4.1-flash-nothinking` 自动命中 `deepseek-v4.1-flash`，响应 `model` 回显 `deepseek-v4.1-flash-nothinking`，账本 `usage_records.model_id` 与扣费严格记录 `deepseek-v4.1-flash`；
   * 目录中已存在独立模型 `deepseek-v4.1-flash-nothinking` 且被禁用（`enabled=false`）时，直接返回 `404`，绝不回退到基础模型；
   * Key 仅授权 `["deepseek-chat"]` 而未授权 `deepseek-v4.1-flash` 时，调 `deepseek-v4.1-flash-nothinking` 返回 `403 model_not_allowed`；调 `deepseek-chat-nothinking`（已关闭模型）或 `gpt-4o-mini-nothinking`（非思考模型）返回 `404`；
   * `POST /api/v1/admin/models/{id}/probe-reasoning-disable` 完整覆盖 `ok`（`200` 且 `reasoning_tokens=0` 且 `content="OK"`）、`ignored`（`200` 但 `reasoning_tokens>0` / 含 `thinking` 块 / `content=""` 且 `stop_reason="length"`）、`rejected`（`400` 且密钥已脱敏）、`error`（代理阻塞/超时）四态，且确认探针 **0 条新增 `usage_records`**；
   * `TestWhiteLabelJSONFirewallAndAdminTOTP` 全绿。

### 6.2 全量工程门禁与上线操作指引

```bash
# 1. 后端格式、双平台静态检查、DAG/600-LOC 门禁与全量测试
gofmt -l .
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
go test ./...

# 2. 前端类型、Lint、ESLint 规则、LOC、构建、白标泄露扫描与中英文 100% 对齐
cd web
pnpm run typecheck && pnpm run lint && pnpm run test:eslint-rules && pnpm run check:loc && pnpm run build && pnpm run check:whitelabel && pnpm run check:i18n
```

**上线后 30 秒落地沉浸式翻译操作流程**：
1. 打开现有 `deepseek-v4.1-flash` 路由抽屉，点击 **「派生非思考版」**，将对外模型 ID 设为标准名 **`deepseek-chat`**（原 `deepseek-v4.1-flash` 保持默认透传不动）；
2. 在新生成的 `deepseek-chat` 路由抽屉点击 **「实测关闭思考」**，确认上游返回绿色 **`通过 · reasoning_tokens = 0`**；
3. 沉浸式翻译用户只需填 `deepseek-chat`（或继续用 `deepseek-v4.1-flash-nothinking`），无需修改任何高级 JSON 参数即可 `1–2s` 秒出译文。
