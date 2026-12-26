# Issue #34 · 轻量化全厂商基准价格库、带熔断护栏自动同步与后台 UI 极简化

**状态**：波次 1 设计落地（仅本仓 `relaymux`，严禁改动 `paymux`）  
**依赖基线**：M18 账本切账闭环（#35）与 Wave 2 合并之后；不破坏既有 M18 官方核验、排期发布与路由毛利底线保护。

---

## 1. 数据源合并优先级（Unified Reference Catalog）

| 优先级 | 数据源 ID | `official` | 可绑定/自动生效 | 来源标签 | 说明 |
| :---: | :--- | :---: | :---: | :--- | :--- |
| 1 | `openai-standard` | `true` | 是 | `官方` / `Official` | 一手官方标准档，同名基准型号永远覆盖 LiteLLM 与本地兜底快照。保留既有 `/versions/{id}/verify` 人工核验与公开目录 `official_reference` 防火墙语义。 |
| 2 | `litellm-discovery` | `false` | 是 | `LiteLLM` | 开放 `model_prices_and_context_window.json` 覆盖 OpenAI / Anthropic / Google / DeepSeek 等主流厂商；解析 `cache_creation_input_token_cost` 并保留负价原始串供熔断检测；同型号优先直连规范厂商（`openai` / `anthropic` / `gemini` / `deepseek` / `xai` / `mistral`）高于云转售封装（`openrouter` / `bedrock` / `vertex_ai` / `azure`）。 |
| 3 | `builtin-fallback` | `false` | 兜底 | `兜底` / `Fallback` | 内嵌主流厂商精确微美元参考价（输入/输出/缓存读/写），仅在冷启动/断网且无远端 `active_version_id` 时参与解析；一旦存在远端生效版本，拉取失败/超时/解析错误一律保留上次生效版本，绝不清零。 |

---

## 2. 三层价格生效优先级（精确 `int64` 微单位 + `math/big.Rat`）

1. **Layer 1（最高）· 管理员手工固定/自定义模型价**  
   `model_reference_pricing.pricing_mode = 'fixed'`（或无绑定记录）。永不被自动同步或熔断人工放行覆盖；`ApplyFollowedModelPrices` 在 SQL `WHERE` 子句中强校验 `pricing_mode = 'follow_reference'`，对 `fixed` 模型原子拒绝并回滚。
2. **Layer 2 · 跟随基准价 × 倍率**  
   `pricing_mode = 'follow_reference'`，记录 `reference_model`（支持按站内模型 ID/别名自动推荐）、`reference_source`（空串表示按合并优先级自动解析）与 `multiplier_ppm`（`BIGINT > 0`，`1000000 = 1.0×`）。保存及基准价更新生效时使用 `math/big.Rat` 精确计算四项每百万 Token 售价（USD 账本直乘倍率；CNY 账本按已验证汇率折算后乘倍率），原子写入 `models` 表、递增 `retail_revision` 并失效 `hotModel` 缓存。公共/客户接口仅投影 `models` 最终售价，零供应商/倍率/LiteLLM/熔断字段泄露。
3. **Layer 3 · 本地兜底快照与上次生效版本保留**  
   远端异常或断网时保持既有 `active_version_id` 与模型当前售价不动；首次离线冷启动可命中 `builtin-fallback`。

---

## 3. 熔断阈值与人工放行状态机

在 `price_reference_sources` 新增 `active_version_id`、`pending_version_id`、`breaker_status`（`normal` | `tripped`）、`breaker_reason`、`breaker_alerts_json`（双库逐字节一致迁移 `0034_reference_auto_sync.sql`）。

### 3.1 无变更跳过
周期同步携带 `If-None-Match`（ETag）与 `If-Modified-Since` 并计算标准化条目 SHA-256 `Digest`。HTTP 304（`len(check.Prices) == 0`）仅刷新 `last_success`/ETag/`last_modified`，**不修改** `active_version_id`、`pending_version_id` 或 `breaker_status`，防止在熔断未处置时被 304 静默解除。

### 3.2 三类熔断护栏（对比 `active_version_id` 与新候选）
| 告警类型 `kind` | 判定条件 | 说明 |
| :--- | :--- | :--- |
| `price_spike` | `2 * |new - old| > old`（单次涨跌 `> ±50%`） | 针对匹配的正价计费维度，防止源表错位或倍率单位变更。 |
| `non_positive_price` | `< 0` 负价、原正价跌至 `<= 0`、或已绑定/跟随模型 `input_tokens` / `output_tokens` `<= 0` | 兼容 LiteLLM 既有 `:free` / `ollama/*` 条目，避免日常误报。 |
| `coverage_drop` | `nextValid * 100 < prevValid * 75`（有效条目骤降 `> 25%`） | 防止上游格式变更导致大规模丢行或错解析。 |

### 3.3 状态流转与审计动作
- `normal` + 拉取/解析失败 → 保留原 `active_version_id` / `latest_id` / `etag` / `last_modified`，仅写 `last_error` 与 `last_check`。
- `normal` + 校验通过 → 推进 `active_version_id = newID`、`latest_id = newID`，清空 `pending_version_id`；若 `newID != priorActive`，记审计 `price_reference.auto_sync_applied` 并自动重算全部 `follow_reference` 模型（写 `model.reference_price_recalculated`）。
- 任意状态 + 触发熔断 → 保留原 `active_version_id`，置 `latest_id = newID`、`pending_version_id = newID`、`breaker_status = 'tripped'`、`breaker_reason` 与 `breaker_alerts_json`，不改写任何模型价格，记审计 `price_reference.breaker_tripped`。
- `tripped` + `POST .../sources/{id}/release`（强校验 `version_id == pending_version_id` 且 `reason` 非空）→ 推进 `active_version_id = version_id`、`latest_id = version_id`，清空 `pending_version_id` 恢复 `normal`，记审计 `price_reference.breaker_released`，触发重算 `follow_reference` 模型。
- `tripped` + `POST .../sources/{id}/dismiss`（强校验 `version_id == pending_version_id` 且 `reason` 非空）→ 保留原 `active_version_id`，清空 `pending_version_id` 恢复 `normal`，记审计 `price_reference.breaker_dismissed`。
- 路由层毛利底线保护：`store.CheckReferenceDispatch` 与 `router` 实时 `MarginEvaluator` 完整保留，不被绕过。

---

## 4. Admin HTTP / JSON 契约

- `GET /api/v1/admin/price-reference/catalog?scope=active|all&q=&source=`  
  返回 1 模型 1 行聚合目录（`active` 默认仅返回站内已上架模型，含自动匹配建议、来源标签、四项参考价、当前售价/倍率与状态）、各源状态及熔断横幅信息。
- `POST /api/v1/admin/price-reference/sync`  
  立即并发/顺序同步 `openai-standard` 与 `litellm-discovery`，返回每源同步结果、是否触发熔断及已重算模型数。
- `PUT /api/v1/admin/price-reference/auto-sync`  
  请求体 `{ "enabled": true }`，原子切换全部基准源定时自动同步开关（审计 `price_reference.configure_all`）。
- `GET /api/v1/admin/price-reference/match?model_id=<id>`  
  按站内模型 ID/别名返回推荐匹配的 `UnifiedReferenceModel` 与候选列表。
- `POST /api/v1/admin/price-reference/sources/{id}/release`  
  请求体 `{ "version_id": "prv_...", "reason": "..." }`，人工复核放行待审候选版本并触发 `follow_reference` 模型重算。
- `POST /api/v1/admin/price-reference/sources/{id}/dismiss`  
  请求体 `{ "version_id": "prv_...", "reason": "..." }`，忽略待审候选版本并保留原 `active_version_id`。
- `/api/v1/admin/models`（GET / POST / PUT）  
  扩展可选对象 `reference_pricing`:
  ```json
  {
    "pricing_mode": "follow_reference",
    "reference_model": "gpt-4o",
    "reference_source": "litellm-discovery",
    "multiplier_ppm": 1000000,
    "resolved_source": "openai-standard",
    "resolved_version_id": "prv_...",
    "last_synced_at": 1735200000,
    "updated_at": 1735200000
  }
  ```

---

## 5. 模块化文件拆分计划（全部生产文件 <= 600 LOC，零重叠）

| 波次 | 子任务 | 负责分层与核心文件 |
| :---: | :--- | :--- |
| Wave 1 | `t1-l0-domain-store-migration` | **L0**：本设计文档、`migrations/{sqlite,postgres}/0034_reference_auto_sync.sql`、`migrations/migrations_test.go`、`internal/domain/price_reference.go`、`internal/store/price_reference.go`、`internal/store/reference_model_pricing.go`(+test) |
| Wave 2 | `t2-l2-pricingsync-core` | **L2**：不改 513 LOC 的 `service.go`；新增 `fallback_snapshot.go`、`reference_guard.go`、`reference_catalog.go` 及单测 |
| Wave 2 | `t3-fe-refactor-and-fx-hints` | **Web**：拆分 `ModelsRoutesView.tsx` → `ModelRoutesInspectorDrawer.tsx` + `useModelsCatalog.ts`；拆分 `ModelFormPanel.tsx` → `ModelUnitPricingSection.tsx` + `ModelReferencePricingSection.tsx` + `CurrencyConversionHint.tsx`；独立 `en-reference-sync.ts` / `zh-reference-sync.ts` |
| Wave 3 | `t4-l3-l5-sync-reconcile-api` | **L3/L5**：新增 `internal/pricing/reference_sync_apply.go`、`internal/api/admin_price_reference_catalog.go` 及集成单测 |
| Wave 3 | `t5-fe-reference-ui-and-model-form` | **Web**：重构 `PriceReferenceDrawer.tsx` → `PriceReferenceTable.tsx` + `PriceReferenceBreakerBanner.tsx` + `PriceReferenceAuditTab.tsx`；接入一步到位固定/跟随倍率预览与汇率参考 |
| Wave 4 | `t6-e2e-and-full-verification` | **E2E**：Playwright 3 视口（桌面亮/暗、移动端）验收与全量 Go/Web/单二进制门禁实跑 |
