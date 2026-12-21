# M10.2 · 护栏自建分类、外部审核池化熔断与门户公告体验优化实施规格

**已在本地 `main` 实现 · 基线 `3fcbf48` · 零 DDL 迁移 · 云端实测费用 `$0.00`**

本规格书覆盖 M10 / M10.1 实测验收中收集的 3 项运营与用户端体验短板。全程严格遵循 [ARCHITECTURE.md](../ARCHITECTURE.md) 10 模块 L0–L5 单向 DAG、`<= 600 LOC` 生产文件棘轮、[code-standards.md](../code-standards.md) Clean-Room 版权红线、Arco Design Pro 视觉宪法与白标隔离规范，**无需新增任何 SQLite / PostgreSQL 表或 DDL 迁移**。

---

## 0. 目标与非目标

### 核心目标
1. **护栏规则自建分类管理（零内置硬编码类型）**：去除自由手写易乱的短板，同时**不预设任何内置分类枚举**；由管理员按自身业务自行创建、维护分类预设并在规则抽屉与批量导入中复用；顺手清理残留的 `\bregex\b` 占位文案。
2. **外部内容审核多端点池化、轻量熔断与代理出口**：消除单审核 URL 的单点故障与超时雪崩，支持多审核端点优先级故障转移、同优先级加权分流、连续失败自动熔断（30s 冷却 + 半开探测）及复用已有出口代理池（`egress_proxies`）。
3. **用户工作台（Portal）公告可关闭与小铃铛联动**：总览首屏公告支持按条关闭并持久记住（管理员更新公告内容时自动重新提醒），小铃铛始终保留全量生效公告供随时回看并实时同步未读角标。

### 明确非目标
- **绝不硬编码任何内置护栏分类**（不预填 `compliance / pii / secret_leak` 等固定列表；默认空列表，完全由管理员按需自建）；
- 不新增 SQL 表或破坏性迁移（分类预设与多审核端点均存放在 `settings` 表现有 `guardrails` JSON 中，100% 向后兼容旧单端点配置）；
- 不把审核池做成重型模型路由表（不引入独立路由管理页或数据库级健康探针轮询，保持进程内轻量原子熔断器）；
- 不改动 `paymux` 伴生仓库，不触碰 LLM / 多模态数据面协议与计费引擎。

---

## 1. 模块一：护栏规则自建分类管理与表单清理

### 1.1 现状问题
- [RuleFormDrawer.tsx](../../web/src/apps/admin/RuleFormDrawer.tsx#L140-L146)：`category` 目前为自由文本输入框，多人运营时容易拼写不一致导致日志分类分散。
- 同文件 `#rule-pattern` 占位符 `rulePatternPlaceholder` 仍残留 `关键词或 \bregex\b` 文案（正则已于 M10 下线）。
- 批量导入弹窗（[RuleBatchModal.tsx](../../web/src/apps/admin/RuleBatchModal.tsx)）与规则列表筛选项缺少统一分类复用。

### 1.2 后端设计（`L0 domain/store` + `L5 api`，Zero-Migration）
- 在 `domain.GuardrailsSettings`（[internal/domain/payment.go](../../internal/domain/payment.go#L27-L42)）与 `domain.GuardrailsSettingsPatch`（[internal/domain/m5_console.go](../../internal/domain/m5_console.go#L52-L66)）中新增可选字段：
  ```go
  RuleCategories []string `json:"rule_categories,omitempty"`
  ```
- **归一化与校验规则**：
  - 默认空切片 `nil` / `[]`（**零硬编码预设**）；
  - 保存时去首尾空白、去空串，再按大小写敏感的精确匹配去重。最多 64 个分类，每个分类最多 64 个字符且不含控制字符；
  - 管理员删除某个自建分类时，**仅从预设下拉列表中移除**，不级联修改或删除历史已保存的护栏规则；
  - 规则本身的 `category` 仍允许留空（兼容旧数据回退 `policy` 或由管理员选定自建分类），不因预设为空阻塞规则创建。

### 1.3 前端设计（`web/src/apps/admin/`，Arco Design Pro）
- **自建分类管理区（[GuardrailsRulesPanel.tsx](../../web/src/apps/admin/GuardrailsRulesPanel.tsx)）**：
  - 规则列表上方提供紧凑的「规则分类管理」抽屉或行内管理条（Tag 列表 + 输入框 + 添加按钮 + 删除图标），支持直接保存至 `PUT /api/v1/admin/settings` 的 `guardrails.rule_categories`。
  - 规则列表工具栏增加「分类」筛选下拉（选项来源 = `rule_categories ∪ 当前已有规则中出现过的 category`）。
- **规则抽屉与批量导入（[RuleFormDrawer.tsx](../../web/src/apps/admin/RuleFormDrawer.tsx) & [RuleBatchModal.tsx](../../web/src/apps/admin/RuleBatchModal.tsx)）**：
  - 分类控件采用 **「已自建分类下拉 + 随手新建」**：
    - 当 `rule_categories` 非空时，提供下拉选择已自建分类，底部附带「新建分类」入口（创建时一键追加到 `rule_categories`）；
    - 当 `rule_categories` 为空时，展示友好的空态提示与直接创建分类输入（不展示任何写死的预设项）。
  - [en-ops.ts](../../web/src/apps/admin/i18n/en-ops.ts) 与 [zh-ops.ts](../../web/src/apps/admin/i18n/zh-ops.ts) 中的 `rulePatternPlaceholder` 使用纯关键词示例。

---

## 2. 模块二：外部内容审核多端点池化、熔断与代理出口

### 2.1 现状问题
- [internal/guardrails/external.go](../../internal/guardrails/external.go#L61-L85) 仅支持单个 `ExternalURL`，且写死 `egress.RequestOptions{Mode: domain.EgressDirect}`，存在三处生产隐患：
  1. **单点故障**：唯一审核上游宕机时，`fail_open` 失去模型防护，`fail_closed` 直接导致全站服务中断；
  2. **超时雪崩**：无熔断机制，端点不可达时每个请求硬等 `2000ms` 超时，全站 TTFT 暴涨；
  3. **网络受限**：写死直连，网关部署在无法直连 OpenAI 的区域时无法复用现有代理池（`egress_proxies`）。

### 2.2 数据结构与向后兼容（`L0 domain/store`，Zero-Migration）
在 `domain.GuardrailsSettings` 新增 `ExternalEndpoints []GuardrailsExternalEndpoint`：
```go
type GuardrailsExternalEndpoint struct {
    ID                 string            `json:"id"`
    Name               string            `json:"name"`
    Provider           string            `json:"provider"`                      // openai_moderation | openai_chat_guard | custom_classifier
    URL                string            `json:"url"`
    Model              string            `json:"model,omitempty"`
    APIKey             string            `json:"-"`                             // 永不明文回显
    HasAPIKey          bool              `json:"has_api_key,omitempty"`
    TimeoutMs          int               `json:"timeout_ms,omitempty"`          // 默认 2000，范围 200–15000
    EgressMode         domain.EgressMode `json:"egress_mode,omitempty"`         // direct | proxy_required（默认 direct）
    ProxyID            string            `json:"proxy_id,omitempty"`            // 复用现有 egress_proxies.id
    Priority           int               `json:"priority"`                      // 越小越优先，默认 10
    Weight             int               `json:"weight"`                        // 同优先级轮询权重，默认 100
    BlockControversial bool              `json:"block_controversial,omitempty"` // 仅 openai_chat_guard 生效
    Enabled            bool              `json:"enabled"`
}
```
- **密钥加密与保留语义（[internal/store/m3_settings.go](../../internal/store/m3_settings.go)）**：
  - 落库结构体 `storedGuardrailsEndpoint` 使用 `api_key_enc` 调用 `Store.encryptSecret` 加密存储，绝不明文落库；
  - 更新配置时若某端点 `api_key` 为空且 `id` 匹配已存端点，自动保留既有加密密钥；显式传 `clear_api_key: true` 时清空。
- **100% 向后兼容旧单端点配置**：
  - `EffectiveExternalEndpoints()` 方法：若 `len(ExternalEndpoints) > 0`，按 `Priority` 升序返回启用的端点列表（最多 16 个）；若 `ExternalEndpoints` 为空且旧字段 `ExternalURL != ""`，自动构造 1 个等效默认端点（`id="legacy-default"`，继承旧 `ExternalProvider / ExternalModel / ExternalAPIKey / ExternalTimeoutMs / BlockControversial`），旧 API 与既有测试零破坏。

### 2.3 运行时调度、熔断与代理集成（`L4 guardrails`）
严格满足 L4 仅依赖 `L0(domain/store/egress)` 的 DAG 约束：
1. **优先级分组 + 同级轮询**：
  - 将启用端点按 `Priority` 升序分桶，同优先级桶使用确定性的平滑加权轮询。
2. **进程内轻量熔断器（新增 `internal/guardrails/pool.go`）**：
   - 每个 `endpoint.ID` 维护独立状态：`consecutiveFailures`、`openUntil`、`probeInFlight`、`lastError`、`lastStatusCode`、`totalCalls`、`totalFailures`。
   - **触发条件**：
     - 超时 / 网络错误 / HTTP `429` / `5xx` / 响应体解析失败：连续达到 **3 次** → 熔断 **30 秒**；
     - HTTP `401` / `403`（确定性鉴权错误）：**1 次即熔断 60 秒**（并记录告警日志，避免持续刷废请求）。
   - **半开恢复**：超过 `openUntil` 后放行 **最多 1 个** 探测请求（`probeInFlight` CAS 互斥）；成功则立即清零恢复 `healthy`，失败则重新开启冷却窗口。
   - **配置变更重置**：调用 `Engine.InvalidateSettings()` 时，同步清理被修改或删除端点的熔断状态。
3. **单次请求总预算与故障转移**：
   - 单次审核调用最多尝试 `min(len(candidates), 3)` 个端点，总耗时受全局预算保护（避免串行 3 次各等 2 秒拖垮延迟；若某端点已熔断则跳过，不计入网络尝试）；
   - 遇到可重试失败（网络/超时/429/5xx/401/403）自动切换到下一个健康端点；
   - 仅当**全部健康端点耗尽或均失败**时，才向上返回错误，由 `Evaluator.apply` 按全局 `failure_policy`（`fail_open` / `fail_closed`）兜底（同时内存关键词防护始终有效）。
4. **代理池复用（SSRF & Fail-Closed 安全不降级）**：
   - 当端点 `EgressMode == proxy_required` 时，通过 `Store.GetProxy(ctx, ep.ProxyID, true)` 加载代理记录并传入 `egress.Do`，同时禁用重定向；
   - 代理缺失、禁用或凭证不可解密时遵循既有 Fail-Closed 规则，视作该端点本次失败并触发主备切换，绝不静默降级直连。
5. **缓存键一致性（[internal/guardrails/cache.go](../../internal/guardrails/cache.go)）**：
   - 判定缓存键不再绑定单一 `ExternalURL`，改为绑定 `stage + text/images SHA-256 + 生效策略指纹（provider 协议与 block_controversial 组合或配置 epoch）`，使同池内主备切换或同级多 Key 轮询**共享判定缓存**，避免切换瞬间缓存雪崩；配置变更时通过既有 `cache.epoch` 原子失效。

### 2.4 可观测性与 Admin UI（`L5 api` + `web/src/apps/admin/`）
- **状态接口扩展**：`GET /api/v1/admin/guardrails/stats` 增加 `endpoints[]` 健康数组（`id / name / status(healthy|circuit_open) / consecutive_failures / retry_after_sec / last_error`），且脱敏所有 URL/密钥。
- **测试接口扩展**：`POST /api/v1/admin/guardrails/test` 支持可选 `endpoint_id`（不传则走完整主备池链路并回显实际命中的 `endpoint_name`；传入则定向探测单个端点）。
- **管理页改造（[GuardrailsView.tsx](../../web/src/apps/admin/GuardrailsView.tsx) + 新拆子组件 `GuardrailsEndpointsPanel.tsx` 控制单文件 `<= 600 LOC`）**：
  - 上半区保留全局护栏策略（护栏模式 / 失败策略 / 审核阶段 / 缓存 TTL / 仅审最新轮 / 豁免层级与模型）；
  - 下半区升级为 **「外部审核端点池」** 列表 + 新增/编辑抽屉：支持排序优先级、权重、后端协议、URL、模型、API Key（只写不回显）、超时、出口模式/代理选择、启停开关、以及实时健康徽标（绿色正常 / 红色熔断倒计时）。
  - 旧单端点可导入池中。已有密钥时，管理员须重新输入密钥，导入会在同一次保存中清理旧配置。

---

## 3. 模块三：用户工作台（Portal）公告可关闭与小铃铛联动

### 3.1 现状问题
- [PortalAnnouncementsBanner.tsx](../../web/src/apps/portal/PortalAnnouncementsBanner.tsx) 无关闭按钮，生效公告永久占据总览首屏大片空间；
- 同页面内 `PortalAnnouncementsBanner` 与 [PortalTopbarBell.tsx](../../web/src/apps/portal/PortalTopbarBell.tsx) 各自独立拉取 `/api/v1/public/announcements` 且角标永远显示全部条数，关闭后无法联动。

### 3.2 纯前端实现方案（零后端迁移、严格白标隔离）
- **新增轻量状态工具 `web/src/apps/portal/announcementDismiss.ts`**：
  - `localStorage` 使用 `relaymux:portal:dismissed_announcements:v1` 保存公告 ID 到版本指纹的映射 `Record<string, string>`。指纹优先取 `updated_at`，缺失时使用 `created_at`、标题和正文。持久化最多保留最近关闭的 200 条。SSR 和存储不可用时安全降级；
  - 导出函数：
    - `isAnnouncementDismissed(item, map)`：仅当 `map[item.id] === versionFingerprint(item)` 时判定已关闭（管理员编辑更新公告后指纹变化，自动重新展示提醒）；
    - `dismissAnnouncement(item)`：写入 `localStorage` 并派发同页自定义事件 `portal:announcements-dismissed`，同步监听 `window` `storage` 事件实现多标签页一致；
    - `countUnreadAnnouncements(items, map)`：返回未关闭条数。
- **总览横幅改造（[PortalAnnouncementsBanner.tsx](../../web/src/apps/portal/PortalAnnouncementsBanner.tsx)）**：
  - 仅渲染未关闭的公告；全部关闭后组件直接返回 `null`（不留空白容器）；
  - 每条公告右上角在日期旁增加 Arco `Button`（`size="icon" variant="ghost"` + `X` 图标，`aria-label={t("portal.dismissAnnouncement")}`，`data-testid="dismiss-announcement"`）；点击立即关闭并持久化。
- **右上角小铃铛联动（[PortalTopbarBell.tsx](../../web/src/apps/portal/PortalTopbarBell.tsx)）**：
  - 弹层内**始终展示全部生效公告**（用户关掉首屏横幅后随时可在小铃铛回看，已关闭项可保留轻度已读视觉区分）；
  - 铃铛角标改为显示**未关闭条数**（`unreadCount > 0` 高亮主色，`unreadCount === 0` 灰显 `0`），总条数仍在弹层标题旁展示；
  - 弹层顶部在 `unreadCount > 0` 时提供「全部标为已读」，一键关闭当前页所有横幅。超过持久化上限的条目在当前页生效。
- **i18n 与 E2E 兼容检查**：
  - 在 `web/src/i18n/en.ts` 与 `zh-CN.ts` 补齐对应关闭/全部已读文案（100% 键对齐）；
  - 校验既有 `web/e2e/smoke.spec.ts` 对 `portal-notification-count` 与 `portal-announcements` 的断言（初始干净浏览器态无 `localStorage`，未关闭数等于公告总数，100% 兼容既有 E2E）。

---

## 4. 验收测试计划与放行门禁

### 4.1 后端单元测试（`internal/guardrails/` + `internal/store/` + `internal/api/`）
1. **自建分类校验**：空列表默认合法；去重/去空白/超长/超 64 条拦截；删除分类不影响既有规则；旧规则正常读取与匹配。
2. **审核池调度与故障转移**：
   - 主端点 500/超时自动切备端点并成功返回判定；
   - 主端点连续失败 3 次进入 30s 熔断，后续请求 **0ms 跳过主端点直接命中备端点**（通过 mock 请求计数器断言主端点冷却期内收到 0 次请求）；
   - 冷却期后半开探测成功即恢复主端点；
   - `401/403` 1 次即熔断；
   - 同优先级多端点轮询负载均衡；
   - 全部端点均失败时按 `fail_open` 放行 / `fail_closed` 拦截；
   - `proxy_required` 绑定代理正常经代理出站，代理禁用时 fail-closed 切备端点不直连；
   - 旧单端点配置（仅填 `external_url`）零改动 100% 兼容；
   - 端点 API Key 加密落库、接口不回显明文、留空保留原密钥。
3. **静态与跨平台门禁**：`GOOS=linux`/`windows CGO_ENABLED=0 go vet ./...`、全量 `go test -count=1 ./...`（含 `internal/archtest` DAG 与 `<= 600 LOC` 棘轮）。

### 4.2 前端门禁与 Playwright E2E（桌面 + 移动，明暗双主题）
1. 7 项前端门禁全绿：`typecheck`、`lint`（含 Arco 棘轮）、`test:eslint-rules`、`check:i18n`、`check:loc`、`build`、`check:whitelabel`。
2. 新增 `M10.2` Playwright E2E 用例：
   - **护栏自建分类**：确认初始无硬编码预设 → 管理员新建自定义分类（如 `业务风控`）→ 在新增规则抽屉下拉选中并保存（且占位符无 `\bregex\b`）→ 列表按该分类筛选命中；
   - **审核池配置与故障转移实测**：配置主（故障端点）+ 备（健康 mock 端点）两条审核端点 → 点击「测试审核」成功走备端点返回判定 → 健康面板显示主端点状态；
   - **Portal 公告关闭与铃铛联动**：访问 `/portal` 看到横幅公告与铃铛未读数 → 点击单条关闭按钮 → 刷新页面后横幅仍保持隐藏、铃铛角标减 1、点开铃铛仍可完整查看该公告历史内容。

---

## 5. 实施批次

1. **Batch A（后端护栏分类 + 审核池/熔断/代理）**：`domain` / `store` / `guardrails` / `api` + 全量 Go 单测。
2. **Batch B（Admin 护栏前端 + Portal 公告关闭）**：`GuardrailsRulesPanel` / `RuleFormDrawer` / `RuleBatchModal` / `GuardrailsView` / `GuardrailsEndpointsPanel` + `announcementDismiss` / `PortalAnnouncementsBanner` / `PortalTopbarBell` + i18n + E2E。
3. **收口**：全量门禁 + 刷新本地体验环境 `http://127.0.0.1:8080` + 等你确认后与 M10 / M10.1 统一推送 GitHub。

## 6. 本地验收记录

- Playwright 全量复跑通过 68 项，`chromium-desktop` 和 `chromium-mobile` 各 34 项。M10.2 的 12 项覆盖桌面和移动的明暗双主题，校验分类管理、审核池主备切换和熔断、公告关闭和重提醒，零浏览器控制台错误、零页面异常、零横向溢出。
- 审核故障转移使用 `127.0.0.1` mock，验证主端点三次返回 HTTP 500 后熔断，第四次只访问备端点。Playwright 的环回白名单仅作用于测试服务。M10/M10.1 用例结束后清理模型和供应商，避免影响后续目录 smoke 断言。
- 后端通过 Linux 和 Windows 的 `CGO_ENABLED=0 go vet ./...`，以及全量 `go test -count=1 ./...`。Go 复跑前有既有结算用例偶发读到前一条用量记录，`TestP0AProviderGoldenMatrix` 在基线 `3fcbf48` 的隔离副本中也已复现。
- Windows 工作树的原样 `gofmt -l internal cmd` 报告了 180 个既有 CRLF 文件。保留仓库换行设置，并在隔离 LF 副本中验证全部 344 个 Go 文件通过格式检查。
- 前端七项门禁均通过，中英文键对齐、白标扫描零泄漏。Vite 保留基线已有的 vendor 和图表分包体积提示。数据库迁移目录与 `paymux` 均无变更。
- 公告以服务端 `updated_at` 识别新版本。两次编辑处于同一服务端时钟刻度且时间戳相同的情况下，前端会视为同一版本。
