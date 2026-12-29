# 多维套餐权益引擎（金额 / Token / 次数）、管理台本位币展示校准与外部垂直站无头接入实施方案

> **状态**：**Batch A 与 Batch B 均已完成实施并完成本地全量门禁与 Playwright 实测验收**  
> **目标仓库**：`relaymux`（基线 `main@2bc32ef`）  
> **治理分级**：**Red Tier（CODEOWNERS 必审）**——涉及 `migrations/`、`internal/store/`、`internal/ledger/`、`internal/subscription/` 与可选管理面机器令牌鉴权 `internal/api/`。  
> **交付节奏**：按 **Batch A（`0036` 双库迁移 + `L0/L3` 多维权益内核 + M18 切账兼容）** → **Batch B（`L5` 无头权益 API + 管理台/Portal 本位币与多单位 UI + 双语 i18n + E2E 验收）** 两批顺序交付与独立验收。

---

## 0. 背景、核心目标与架构红线

### 0.1 要解决的两个核心问题

1. **管理台套餐抽屉币种误导与存量实例本位币切换清晰化**：
   - 升级 M18 后，存量 `CNY` 实例按规范**不会自动静默改写账本币种**，`BillingOpsView.tsx` 从 `/api/v1/admin/settings` 读取 `settings.base_currency` 渲染套餐抽屉；同时顶部栏 `$ / ¥` 开关仅控制参考展示换算，不改变记账本位币。
   - 当前 `BillingPlanDrawer.tsx` 存在 3 处 UX 缺陷：① `5 小时额度` / `7 天额度` 标签漏标单位/币种；② 新建套餐初值硬编码 `29 / 10 / 80`（人民币习惯）；③ 未接入 `CurrencyConversionHint.tsx` 实时汇率折算提示，且页面缺少当前实例本位币状态说明。
2. **套餐仅支持「滚动金额窗口」，无法通用支撑外部垂直站售卖 Token 包 / 按次卡 / 叠加加油包**：
   - 现有 `subscription_plans` 存在 3 个硬限制：① 额度单位固定为账本金额微单位（`quota_5h_micro` / `quota_7d_micro`），不支持按 **Token** 或 **调用次数** 计量；② 只有 `5h / 7d` 滚动重置窗口，缺少 **整周期总量（`quota_total`，用完即止）**；③ `user_subscriptions` 存在部分唯一索引 `idx_active_subscription`（每用户仅允许 1 条 `active` 订阅），不支持「基础包月 + Token 加油包」或「翻译 Token 包 + 生图次卡」并行叠加。
   - 若面向多个外部独立品牌垂直站（翻译站、生图站、效率工具站），在每个外部项目重复实现并发 CAS 防超扣、流式 `usage` 兜底补算、多包过期与优先级扣减、余量查询，既重复造轮子又极易引入账务漏洞。

### 0.2 核心设计原则（财务账本与权益计量解耦）

- **底层财务账本永远保持单一本位币（`USD` 或 `CNY`）微单位不变**：
  - `users.balance_micro`、`ledger_entries`、`user_debts`、`api_keys.budget_micro / spent_micro / held_micro`、`usage_records.charge_micro / allowance_micro`、`supplier_attempts.cost_micro` 与毛利分析报表（`Margin Analytics`）**100% 保持单一本位币 `int64` 微单位**，绝不演化为多资产钱包。
  - 即使用户消耗的是 `tokens` 流量包或 `requests` 次卡，网关在结算时仍同步将当次请求的**等值零售金额记入 `usage_records.allowance_micro`**、将**真实上游采购成本记入 `supplier_attempts.cost_micro`**，运营在后台随时可核算任意套餐与模型的真实 USD 成本与盈亏。
- **仅将 `subscription` 子域升级为正交的「多维权益引擎」**：
  1. **计量单位 `quota_unit`**：`money`（默认，100% 兼容存量） | `tokens` | `requests`；
  2. **三类可组合窗口**：`quota_total`（整周期总量，不重置）+ `quota_5h_micro` + `quota_7d_micro`（任意组合，至少配置一项）；
  3. **叠加模式 `stacking_mode`**：`queue`（默认，同类型顺延排队续期） | `parallel`（即买即生效，多包并行叠加 + 确定性优先级扣减）；
  4. **模型扣量倍率**：`model_weights`（如 `translate-fast: 1, translate-pro: 3`）+ `output_token_weight`（默认 `1`，可选按倍率折算输出/思考 Token），防止低价包专刷高成本模型。

### 0.3 不可逾越红线与明确 Non-Goals

- **10 模块单向 DAG & `<= 600 LOC`**：严守 `L0(domain/store/egress/ops) ← L1(auth/brand/ratelimit) & L2(catalog/router/pricingsync) ← L3(ledger/pricing/subscription/payment) ← L4(...) ← L5(api/cmd/web)`；不新增顶层 `internal/*` 包；所有非生成生产文件严格 `<= 600 LOC`（`internal/store/ledger.go` 当前 `486 LOC`，新增单位换算逻辑拆入独立文件避免逼近上限）。
- **白标防火墙合规**：所有在 `/api/v1/public/*`、`/api/v1/portal/*`、`/v1/*` 序列化的新增 JSON 字段严禁命中 `whitelabel_firewall_test.go` 中的 `forbiddenWhiteLabelKeyRe`（尤其禁止字段名包含 `cost`、`provider`、`upstream`、`route`、`margin`、`supplier` 等词，统一使用 `quota_unit`、`quota_total`、`stacking_mode`、`model_weights`、`output_token_weight`）。
- **明确 Non-Goals**：
  - **不做**多资产钱包（不给 `users` 表加 `token_balance` / `request_balance` 列，一切非金额预付商品统一通过 `SubscriptionPlan` 表达，例如「365 天 1000 万 Token 加油包」）；
  - **不在 RelayMux 内核耦合垂直站专属业务行为风控**（如翻译站拦截 `len(messages) > 4`、禁 `tools`、单 Key 多城市 IP 待审工单与人工终审封禁，严格留在外部薄代理壳）；
  - **不修改** `paymux` 伴生仓库（`payment_orders.amount_micro` 始终按套餐 `price_micro` 本位币或 M18 锁价币种收款）。

---

## 1. 内外系统职责边界（RelayMux 通用内核 × 外部独立品牌薄壳）

当运营需要开设多个完全隐藏主站品牌（零暴露 `wanflux` / `relaymux`）的垂直业务站时，统一采用 **「内网 `127.0.0.1`/私网 RelayMux + 公网独立品牌薄壳」** 架构：

```mermaid
flowchart LR
  subgraph Public["公网：外部独立品牌垂直站（翻译站 / 生图站 / 工具站）"]
    UI["品牌官网 · 收银/发卡激活 · 自助查余量页"]
    ThinProxy["极薄 API 入口（~200 LOC）<br/>1. 外部 Key (sk-fy-*) ↔ 内网 sk-rm-* 映射<br/>2. 剥离 X-RelayMux-* 头 & 改写 owned_by<br/>3. 行业行为风控（单次拦截 + 人工终审工单）"]
  end

  subgraph Private["内网 127.0.0.1 / WireGuard：RelayMux 通用内核"]
    AdminAPI["无头管理 API (/api/v1/admin/*)<br/>建号 · 幂等授包 · 签发/轮换/禁用 Key"]
    DataPlane["数据面 (/v1/* + GET /v1/entitlements)<br/>多维权益 CAS Hold/Settle/Release<br/>强制关思考 · 多上游容灾 · USD 成本毛利账本"]
  end

  UI -->|"下单/激活/人工终审裁决"| AdminAPI
  UI -->|"粘贴 Key 查剩余 Token/次数/到期"| ThinProxy
  ThinProxy -->|"GET /v1/entitlements"| DataPlane
  ThinProxy -->|"POST /v1/chat/completions · /v1/images/*"| DataPlane
```

| 维度 | 外部垂直项目（仅保留品牌与行业差异，零计费表） | RelayMux 通用内核（一次实现，全项目复用） |
|---|---|---|
| **商品与额度** | 仅存商品 SKU ID ↔ RelayMux `plan_id` 映射与外部订单 | **金额 / Token / 次数** 预扣、流式补算结算、失败退回、5h/7d/总量组合、多包叠加与先到期优先扣减 |
| **账号与密钥** | 对外展示自有前缀 `sk-fy-...`（内存/小表映射至 `sk-rm-...`）；换 Key 时调 Admin API 吊销旧 Key 发新 Key，**底层剩余权益无缝保留在 `user_id` 名下** | `users`、`api_keys`、`user_subscriptions`、`subscription_window_usage` 强一致存储 |
| **余量查询** | 前端「查额度」页直调薄壳，薄壳转发 `GET /v1/entitlements` | 原生返回所有生效中/排队中权益包的单位、总量、已用、预占、剩余、重置时间与到期时间 |
| **风控分工** | 单次不合规请求拦截（如多轮/Tools/UA）+ 异常 IP 待审工单 + **管理员手动确认封禁/降速/换 Key** | 数学财务底线兜底（`model_scope` + `model_weights` + `quota_total/5h/7d` 硬上限，绝不被刷穿） |
| **品牌隔离** | 独立域名/独立证书/独立 IP；仅反代白名单 `/v1/*`，剥离 `X-RelayMux-*` 头 | 内网监听 `127.0.0.1`（日常通过 SSH 本地端口转发或 WireGuard 访问 `/admin` 看真实采购成本与毛利） |

---

## 2. 双库增量迁移契约（`0036_multi_unit_entitlements.sql`）

### 2.1 现有 Schema 审计发现的 4 个硬约束（迁移必须精确处理）

审计 [0003_m2_commerce.sql](../../migrations/sqlite/0003_m2_commerce.sql) 与 [0020_m18_ledger_maintenance.sql](../../migrations/sqlite/0020_m18_ledger_maintenance.sql) 确认：
1. `subscription_plans` 存在表级 `CHECK (quota_5h_micro IS NOT NULL OR quota_7d_micro IS NOT NULL)`——仅配 `quota_total` 时必须放宽为三选一非空；
2. `subscription_window_usage` 存在列级 `CHECK (window_kind IN ('5h','7d'))`——必须扩展为 `('total','5h','7d')`；
3. `user_subscriptions` 存在唯一索引 `CREATE UNIQUE INDEX idx_active_subscription ON user_subscriptions(user_id) WHERE status = 'active'`——必须移除并替换为普通复合查询索引，否则 `parallel` 并行权益包插入第 2 条 `active` 记录会报唯一约束冲突；
4. SQLite 连接默认开启 `PRAGMA foreign_keys = ON`（[store.go:363](../../internal/store/store.go#L363)），且 `user_subscriptions`、`redeem_batches`、`payment_orders` 外键引用 `subscription_plans`，`holds` 外键引用 `subscription_window_usage`，同时 `0020` 在这两张表上挂载了 `ledger_gate_*` 维护触发器。

### 2.2 SQLite 安全重建机制（`internal/store/migrate.go` + `migrations/sqlite/0036_multi_unit_entitlements.sql`）

- **禁止**在 SQLite 中使用 `ALTER TABLE subscription_plans RENAME TO old_subscription_plans`（SQLite 3.26+ 会自动把子表外键改写为 `REFERENCES "old_subscription_plans"`，随后 `DROP TABLE` 会破坏子表外键）。
- 采用 SQLite 官方推荐的标准重建步骤：
  1. 在 [internal/store/migrate.go](../../internal/store/migrate.go) 中识别迁移文件头部指令 `-- relaymux:sqlite_fk_off`（仅对声明该指令的 SQLite 迁移生效）：在 `BeginTx` **之前**执行 `PRAGMA foreign_keys = OFF;`（SQLite 单连接池 `maxOpen = 1`，保证同连接生效），在 `tx.Commit()` **之前**执行 `PRAGMA foreign_key_check;`（若存在任何外键违规立即回滚报错），并在 `defer` 中恢复 `PRAGMA foreign_keys = ON;`。
  2. SQLite `0036_multi_unit_entitlements.sql` 按 **`CREATE TABLE new_X` → `INSERT INTO new_X SELECT ... FROM X` → `DROP TABLE X` → `ALTER TABLE new_X RENAME TO X` → 重建 `0020` 维护触发器** 执行，子表外键定义保持 `REFERENCES subscription_plans(id, revision)` 与 `REFERENCES subscription_window_usage(id)` 纹丝不动：

```sql
-- relaymux:sqlite_fk_off
-- 1. Rebuild subscription_plans with multi-unit, quota_total, stacking_mode, model_weights_json, output_token_weight
CREATE TABLE new_subscription_plans (
    id TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    name TEXT NOT NULL,
    price_micro INTEGER NOT NULL CHECK (price_micro >= 0),
    duration_days INTEGER NOT NULL CHECK (duration_days > 0),
    quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests')),
    quota_total INTEGER CHECK (quota_total > 0),
    quota_5h_micro INTEGER CHECK (quota_5h_micro > 0),
    quota_7d_micro INTEGER CHECK (quota_7d_micro > 0),
    stacking_mode TEXT NOT NULL DEFAULT 'queue' CHECK (stacking_mode IN ('queue','parallel')),
    model_scope_json TEXT NOT NULL,
    model_weights_json TEXT NOT NULL DEFAULT '{}',
    output_token_weight INTEGER NOT NULL DEFAULT 1 CHECK (output_token_weight >= 1 AND output_token_weight <= 100),
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0,1)),
    sort_order INTEGER NOT NULL DEFAULT 100,
    PRIMARY KEY (id, revision),
    CHECK (quota_total IS NOT NULL OR quota_5h_micro IS NOT NULL OR quota_7d_micro IS NOT NULL)
);
INSERT INTO new_subscription_plans (
    id, revision, name, price_micro, duration_days, quota_unit, quota_total,
    quota_5h_micro, quota_7d_micro, stacking_mode, model_scope_json,
    model_weights_json, output_token_weight, enabled, sort_order
)
SELECT id, revision, name, price_micro, duration_days, 'money', NULL,
       quota_5h_micro, quota_7d_micro, 'queue', model_scope_json,
       '{}', 1, enabled, sort_order
FROM subscription_plans;
DROP TABLE subscription_plans;
ALTER TABLE new_subscription_plans RENAME TO subscription_plans;

CREATE TRIGGER ledger_gate_subscription_plans_insert BEFORE INSERT ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_plans_update BEFORE UPDATE ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_plans_delete BEFORE DELETE ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;

-- 2. Rebuild subscription_window_usage to allow window_kind = 'total'
CREATE TABLE new_subscription_window_usage (
    id TEXT PRIMARY KEY,
    user_subscription_id TEXT NOT NULL REFERENCES user_subscriptions(id),
    window_kind TEXT NOT NULL CHECK (window_kind IN ('total','5h','7d')),
    window_start TEXT NOT NULL,
    used_micro INTEGER NOT NULL DEFAULT 0 CHECK (used_micro >= 0),
    held_micro INTEGER NOT NULL DEFAULT 0 CHECK (held_micro >= 0),
    UNIQUE (user_subscription_id, window_kind, window_start)
);
INSERT INTO new_subscription_window_usage (id, user_subscription_id, window_kind, window_start, used_micro, held_micro)
SELECT id, user_subscription_id, window_kind, window_start, used_micro, held_micro
FROM subscription_window_usage;
DROP TABLE subscription_window_usage;
ALTER TABLE new_subscription_window_usage RENAME TO subscription_window_usage;

CREATE TRIGGER ledger_gate_subscription_window_usage_insert BEFORE INSERT ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_window_usage_update BEFORE UPDATE ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_window_usage_delete BEFORE DELETE ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;

-- 3. Enforce single active queue subscription while allowing unlimited active parallel packs
ALTER TABLE user_subscriptions ADD COLUMN stacking_mode TEXT NOT NULL DEFAULT 'queue' CHECK (stacking_mode IN ('queue','parallel'));
DROP INDEX IF EXISTS idx_active_subscription;
CREATE UNIQUE INDEX idx_active_queue_subscription ON user_subscriptions(user_id) WHERE status = 'active' AND stacking_mode = 'queue';
CREATE INDEX IF NOT EXISTS idx_user_subs_active_lookup ON user_subscriptions(user_id, status, expires_at);

-- 4. Track subscription quota unit, held/settled quota units, and total window pin on holds
ALTER TABLE holds ADD COLUMN window_total_id TEXT REFERENCES subscription_window_usage(id);
ALTER TABLE holds ADD COLUMN quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests'));
ALTER TABLE holds ADD COLUMN hold_units INTEGER NOT NULL DEFAULT 0 CHECK (hold_units >= 0);
ALTER TABLE holds ADD COLUMN settled_units INTEGER NOT NULL DEFAULT 0 CHECK (settled_units >= 0);
UPDATE holds SET hold_units = hold_micro, settled_units = settled_micro
 WHERE funding_source = 'subscription' AND hold_units = 0 AND (hold_micro > 0 OR settled_micro > 0);
```

### 2.3 PostgreSQL 镜像迁移（`migrations/postgres/0036_multi_unit_entitlements.sql`）

PostgreSQL 无需重建表（全部既有外键与 `0020` 触发器原位保留），在单事务内通过 `ALTER TABLE` + `pg_constraint` 动态定位旧匿名 `CHECK` 并替换为新约束：

```sql
ALTER TABLE subscription_plans
    ADD COLUMN quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests')),
    ADD COLUMN quota_total BIGINT CHECK (quota_total > 0),
    ADD COLUMN stacking_mode TEXT NOT NULL DEFAULT 'queue' CHECK (stacking_mode IN ('queue','parallel')),
    ADD COLUMN model_weights_json TEXT NOT NULL DEFAULT '{}',
    ADD COLUMN output_token_weight BIGINT NOT NULL DEFAULT 1 CHECK (output_token_weight >= 1 AND output_token_weight <= 100);

DO $$
DECLARE
    c RECORD;
BEGIN
    FOR c IN
        SELECT conname FROM pg_constraint
        WHERE conrelid = 'subscription_plans'::regclass AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%quota_5h_micro%'
          AND pg_get_constraintdef(oid) LIKE '%quota_7d_micro%'
          AND pg_get_constraintdef(oid) NOT LIKE '%quota_total%'
    LOOP
        EXECUTE format('ALTER TABLE subscription_plans DROP CONSTRAINT %I', c.conname);
    END LOOP;

    FOR c IN
        SELECT conname FROM pg_constraint
        WHERE conrelid = 'subscription_window_usage'::regclass AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%window_kind%'
    LOOP
        EXECUTE format('ALTER TABLE subscription_window_usage DROP CONSTRAINT %I', c.conname);
    END LOOP;
END $$;

ALTER TABLE subscription_plans
    ADD CONSTRAINT subscription_plans_quota_nonempty_check
    CHECK (quota_total IS NOT NULL OR quota_5h_micro IS NOT NULL OR quota_7d_micro IS NOT NULL);

ALTER TABLE subscription_window_usage
    ADD CONSTRAINT subscription_window_usage_window_kind_check
    CHECK (window_kind IN ('total','5h','7d'));

DROP INDEX IF EXISTS idx_active_subscription;
CREATE INDEX IF NOT EXISTS idx_user_subs_active_lookup ON user_subscriptions(user_id, status, expires_at);

ALTER TABLE holds
    ADD COLUMN window_total_id TEXT REFERENCES subscription_window_usage(id),
    ADD COLUMN quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests')),
    ADD COLUMN hold_units BIGINT NOT NULL DEFAULT 0 CHECK (hold_units >= 0),
    ADD COLUMN settled_units BIGINT NOT NULL DEFAULT 0 CHECK (settled_units >= 0);

UPDATE holds SET hold_units = hold_micro, settled_units = settled_micro
 WHERE funding_source = 'subscription' AND hold_units = 0 AND (hold_micro > 0 OR settled_micro > 0);
```

---

## 3. 多维权益内核规格（`L0 · domain/store` & `L3 · ledger/subscription`）

### 3.1 领域模型与数值比例契约（`internal/domain/subscription.go`）

为保证 **100% 向后兼容**既有 API、数据库列名与测试用例，保留 `Quota5hMicro` / `Quota7dMicro` 与 `WindowUsage` 的 `*_micro` JSON 键名，新增 `QuotaUnit`、`QuotaTotal`、`StackingMode`、`ModelWeights`、`OutputTokenWeight` 与 `WindowTotal`：

```go
const (
	QuotaUnitMoney    = "money"    // 默认：账本本位币微单位（1.00 = 1,000,000）
	QuotaUnitTokens   = "tokens"   // 物理整数 Token（1 = 1 Token，不乘 10^6）
	QuotaUnitRequests = "requests" // 物理整数请求/生成单位（1 = 1 次，不乘 10^6）

	StackingModeQueue    = "queue"    // 默认：同类型套餐顺延排队续期
	StackingModeParallel = "parallel" // 并行叠加：立即激活，与既有套餐按优先级并存

	WindowKindTotal = "total" // 整周期总量窗口：[starts_at, expires_at) 内永不重置
	WindowKind5h    = "5h"
	WindowKind7d    = "7d"
)

type SubscriptionPlan struct {
	ID                string           `json:"id"`
	Revision          int64            `json:"revision"`
	Name              string           `json:"name"`
	PriceMicro        int64            `json:"price_micro"`                   // 永远以站点 base_currency 微单位计价
	DurationDays      int64            `json:"duration_days"`
	QuotaUnit         string           `json:"quota_unit"`                    // "money" | "tokens" | "requests"
	QuotaTotal        *int64           `json:"quota_total,omitempty"`         // 整周期总额度（按 quota_unit 计量）
	Quota5hMicro      *int64           `json:"quota_5h_micro"`                // 5h 窗口上限（按 quota_unit 计量）
	Quota7dMicro      *int64           `json:"quota_7d_micro"`                // 7d 窗口上限（按 quota_unit 计量）
	StackingMode      string           `json:"stacking_mode"`                 // "queue" | "parallel"
	ModelScope        []string         `json:"model_scope"`
	ModelWeights      map[string]int64 `json:"model_weights,omitempty"`       // 可选按模型扣量倍率（正整数 1..10000，默认 1）
	OutputTokenWeight int64            `json:"output_token_weight,omitempty"` // 仅 tokens 模式有效（1..100，默认 1）
	Enabled           bool             `json:"enabled"`
	SortOrder         int              `json:"sort_order"`
}
```

#### `SubscriptionPlan.Validate()` 强校验规则
1. `QuotaUnit == ""` 自动归一为 `"money"`；仅允许 `"money"` | `"tokens"` | `"requests"`。
2. `StackingMode == ""` 自动归一为 `"queue"`；仅允许 `"queue"` | `"parallel"`。
3. `OutputTokenWeight == 0` 自动归一为 `1`；当 `QuotaUnit != "tokens"` 时强制必须为 `1`（防止误配）；当 `QuotaUnit == "tokens"` 时要求 `1 <= OutputTokenWeight <= 100`。
4. `QuotaTotal`、`Quota5hMicro`、`Quota7dMicro` **至少有一项非 `nil`**，且所有非 `nil` 项必须 `> 0`。
5. `ModelWeights` 中每个键必须非空、权重 `1 <= w <= 10_000`；若 `ModelScope` 不含 `"*"`，则 `ModelWeights` 的键（除可选通配默认键 `"*"` 外）必须是 `ModelScope` 的子集，防止配置幽灵模型。
6. **模态防薅穿校验**（在 `CreatePlan` / `UpdatePlan` 入库事务内校验）：当 `QuotaUnit == "tokens"` 且 `ModelScope` 显式指定了具体模型 ID 时，若目标模型在 `models` 表中存在且 `billing_mode != 'per_token'`（如按次/按秒计费的纯生图、视频模型），直接返回 `400 ErrInvalidConfig`，杜绝「0 Token 白嫖多模态模型」。

### 3.2 三种 `quota_unit` 的精确预扣（Hold）与结算（Settle）公式

新建 `internal/store/entitlement_units.go`（约 140 LOC），将计量单位换算与 `ledger.go` 解耦：

1. **给 `store.HoldRequest` 补充轻量物理估算入参**（均由既有热路径现成变量传入，**零额外分词或 JSON 解析开销**）：
   - `ModelBillingMode domain.BillingMode`（例如 `model.BillingMode`；测试未传 `""` 时默认兼容）
   - `EstInputTokens int64`（`dataplane.go` 已算好的 `estInputTokens`）
   - `EstOutputTokens int64`（`ledger.EstimateHoldOutputTokens(model, canonReq.RawBodyMap, holdCfg)`，抽离自 [estimator.go:196](../../internal/ledger/estimator.go#L196)）
   - `RequestedUnits int64`（请求携带的 `n` 参数，默认 `1`；例如 `/v1/images/generations` 或 `/v1/chat/completions` 传 `n: 4` 时为 `4`，封顶防溢出）
2. **预扣与结算精确对照表**（设 `W_m = plan.WeightForModel(modelID)`，默认 `1`；`W_out = max(1, plan.OutputTokenWeight)`）：

| `quota_unit` | 模态准入条件 | 预扣量 `hold_units` | 结算实扣量 `settled_units` | 上游 5xx / 取消任务（Release） | Key 预算 & `usage_records.allowance_micro` |
|---|---|---|---|---|---|
| **`money`**（默认） | 全部模态通用 | `req.HoldMicro` | `actualMicro`（`quote.Total`） | 全额退回 `hold_units` | 按 `HoldMicro` / `actualMicro`（本位币微单位） |
| **`tokens`** | **仅限 Token 计费请求**（`ModelBillingMode == per_token` 或估算/实测 Token `> 0`；非 Token 多模态模型自动跳过该包） | `max(1, estIn + estOut * W_out) * W_m` | **`((Input + CachedInput + CacheWrite) + (Output + Reasoning) * W_out) * W_m`** | 全额退回 `hold_units`（实扣 `0`） | **仍按 `HoldMicro` / `actualMicro` 记录本位币影子金额**，毛利报表零失真 |
| **`requests`** | 全部模态通用（含 LLM、生图、视频、音频、Rerank） | `max(1, RequestedUnits) * W_m` | 若 `ReplayUsage` 含实际产出 `images > 0` 则取 `images * W_m`；否则取 `max(1, RequestedUnits) * W_m`（直调 `SettleHold` 无 `pending` 时退化为 `hold_units`） | 全额退回 `hold_units`（实扣 `0`） | **仍按 `HoldMicro` / `actualMicro` 记录本位币影子金额**，毛利报表零失真 |

> **关键防漏细节（Disjoint Token 口径）**：如 [internal/protocol/usage.go:11-106](../../internal/protocol/usage.go#L11-L106) 与 [dataplane_dispatch.go:108](../../internal/api/dataplane_dispatch.go#L108) 所示，RelayMux 的 `UsageRecord` 将 `InputTokens`（未命中缓存的新输入）、`CachedInputTokens`、`CacheWriteTokens`、`OutputTokens`（不含已拆分推理）与 `ReasoningTokens` 存储为**互不重叠（Disjoint）**的分项。因此输入侧总 Token 必须取 `InputTokens + CachedInputTokens + CacheWriteTokens`，输出侧总 Token 必须取 `OutputTokens + ReasoningTokens`——彻底堵死开启 Prompt Cache 或深度思考白嫖 Token 包的漏洞。

### 3.3 多包并行叠加、确定性扣减优先级与无死锁加锁（`internal/store/funding.go` & `entitlements.go`）

#### 1. 授包/续费规则（`fulfilPlanTx`）
- **`plan.StackingMode == "parallel"`**：
  - 不检查也不阻塞任何既有订阅，直接以 `starts_at = now`、`expires_at = now + duration_days`、`status = 'active'` 插入 `user_subscriptions`。
- **`plan.StackingMode == "queue"`（默认）**：
  - 仅查询该用户名下同样属于 `p.stacking_mode = 'queue'` 且 `status IN ('active','scheduled') AND expires_at > now` 的记录（**绝不被 `parallel` 加油包干扰或推迟生效时间**）；
  - 若存在未到期 `queue` 订阅：`queue == false` 时返回 `domain.ErrConflict`（100% 保持既有 `grantPlanTx` 单元测试语义）；`queue == true` 时以 `starts_at = MAX(expires_at)`、`status = 'scheduled'` 顺延排队。
- **后台状态流转（`ExpireSubscriptions`）**：
  - 每 60s 在 `ledger_maintenance.mode == 'normal'` 下：① 将 `status IN ('active','scheduled') AND expires_at <= now` 归档为 `'expired'`；② 将已到生效点 `status = 'scheduled' AND starts_at <= now AND expires_at > now` 晋升为 `'active'`。

#### 2. 单次请求命中多个生效权益包时的确定性选包顺序（`tryHoldSubscriptionTx`）
查询该用户所有满足 `us.status IN ('active','scheduled') AND us.starts_at <= now AND us.expires_at > now` 且覆盖当前模型与模态的候选订阅，在 Go 层按以下**全局唯一确定性顺序**排序并逐个尝试预扣：
1. **专用范围优先于全站通配**：`model_scope` 显式列出模型 ID（不含 `"*"`）的垂直专用包，优先于含 `"*"` 的通用包；
2. **先到期优先（`us.expires_at ASC`）**：同范围层级下优先消耗即将过期的权益包，避免临期流量包浪费；
3. **定量消耗包优先于纯滚动包**：配置了 `quota_total IS NOT NULL` 的定量包优先于无 `quota_total` 的纯窗口包；
4. **稳定决胜（`us.starts_at ASC, us.id ASC`）**。

#### 3. 跨包自动溢出、无死锁锁序与结构化 `429`
- **无死锁锁序**：所有并发请求对同一用户的候选订阅严格按上述确定性顺序遍历；在单个订阅内部，严格按 **`total` → `5h` → `7d`** 固定顺序执行 `lockOrInitWindowTx`（其中 `total` 窗口以 `window_start = us.starts_at` 锚定，`window_end = us.expires_at`，整个订阅周期仅初始化一行、永不自动重置）。
- **跨包溢出**：若第 1 个候选包余量不足（例如基础月卡的 `5h` 窗口已满，或 1 号加油包仅剩 `50` Token 不够本次预扣 `600` Token），**不回滚整个事务，直接跳过该包尝试第 2 个活跃候选包**（如自动切入用户的 `parallel` 加油包扣减）。
- **全部候选包均不足时的兜底策略**：
  - 若任一覆盖当前模型的活跃订阅开启了 `wallet_opt_in == true`，整笔请求按既有机制无缝回退至 `wallet` 钱包扣费，并返回 `X-RelayMux-Billing-Notice: subscription_overage_wallet`；
  - 否则返回扩展后的 `*domain.QuotaExceededError`（包含 `QuotaUnit`、`LimitingWindow`、`ResetsAt`、`RemainingMicro`、`RequiredMicro`）。
  - 在 [internal/api/errors.go](../../internal/api/errors.go#L173) 中输出完整机器可读响应头：
    - `X-RelayMux-Limiting-Window`: `total` | `5h` | `7d`
    - `X-RelayMux-Quota-Unit`: `money` | `tokens` | `requests`
    - `X-RelayMux-Quota-Remaining`: 剩余额度整数字符串
    - `X-RelayMux-Window-Reset`: `RFC3339` 时间（`5h/7d` 为窗口重置时间，`total` 为该包 `expires_at`；**仅当 `LimitingWindow` 为 `5h` 或 `7d` 时下发 `Retry-After` 头**，避免 `total` 耗尽时吐出长达数十天的 `Retry-After` 卡死客户端 SDK）。

### 3.4 M18 `CNY → USD` 切账工具无缝兼容（`internal/store/ledger_plans.go` & `ledger_manifest.go`）

1. **`convertPlans`（[ledger_plans.go:25-83](../../internal/store/ledger_plans.go#L25-L83)）**：
   - `PriceMicro`（套餐售价）始终是本位币金额，对所有套餐统一执行 `nearestLedgerMicro(p.PriceMicro, epoch.RatePPM)` 折算为 USD 微单位；
   - **当 `p.QuotaUnit == "money"` 时**：将 `QuotaTotal`、`Quota5hMicro`、`Quota7dMicro` 全部按 `convertLedgerMicro(*limit, epoch.RatePPM, true)` 向上取整折算为 USD 微单位；
   - **当 `p.QuotaUnit` 为 `"tokens"` 或 `"requests"` 时**：**严禁乘除汇率**，`QuotaTotal`、`Quota5hMicro`、`Quota7dMicro`、`ModelWeights`、`OutputTokenWeight` 原样无损复制到新 `revision`！
2. **`convertAllowances`（[ledger_plans.go:85-159](../../internal/store/ledger_plans.go#L85-L159)）**：
   - 查询 `subscription_window_usage` 时新增过滤条件 `AND p.quota_unit = 'money'`（物理 `tokens`/`requests` 窗口的已用量与币种无关，切账无需改动）；
   - 对 `p.quota_unit = 'money'` 的窗口补充 `w.window_kind = 'total'` 分支（有效期判定为 `u.expires_at > now`，上限取 `p.quota_total`），与 `5h` / `7d` 一并按 `convertLedgerAllowance` 折算并记录 `ledger_allowance_versions`。
3. **`ledgerManifestQueries`（[ledger_manifest.go:20](../../internal/store/ledger_manifest.go#L20)）**：
   - 将 `subscription_plans` 快照查询扩展为 `SELECT id,revision,price_micro,duration_days,quota_unit,quota_total,quota_5h_micro,quota_7d_micro,stacking_mode,model_scope_json,model_weights_json,output_token_weight,enabled FROM subscription_plans ORDER BY id,revision`，并把 `holds` 的 `quota_unit,hold_units,settled_units` 纳入摘要校验。

---

## 4. 无头外部接入与 API 契约（`L5 · internal/api`）

### 4.1 可选内网管理面机器令牌（`RELAYMUX_ADMIN_API_TOKEN`）

审计 [auth_handlers.go:230-260](../../internal/api/auth_handlers.go#L230-L260) 发现，当前 `/api/v1/admin/*` 仅接受浏览器 `HttpOnly` Cookie + `X-CSRF-Token`，一旦管理员开启 TOTP 2FA，外部垂直站后端无法自动续期管理会话。

- 在 `Server` 配置中新增可选环境变量 **`RELAYMUX_ADMIN_API_TOKEN`**（未配置时默认完全关闭，零额外攻击面；配置时启动强制校验长度 `>= 32` 字节，低于 32 字节拒绝启动）：
  - 在 `requireAdmin` 中，当请求未携带会话 Cookie 但携带 `Authorization: Bearer <token>` 时，使用 `subtle.ConstantTimeCompare` 比对 `RELAYMUX_ADMIN_API_TOKEN`；
  - 验证通过后注入合成管理员上下文 `Actor{UserID: "system:admin_token", IP: s.clientIP(r)}`（所有授包、建号、发 Key 操作照常落入 `admin_audit_logs`），且因不使用浏览器环境 Cookie 天然免除 CSRF 头校验。

### 4.2 数据面单 Key 自助查权益接口（`GET /v1/entitlements`）

新建 `internal/api/entitlements_handlers.go`（约 140 LOC），使用与 `/v1/models`、`/v1/usage` 完全一致的虚拟 Key 鉴权（`Authorization: Bearer sk-rm-...` / `x-api-key` 等 4 种提取器），供外部垂直站的「粘贴 Key 查询剩余额度与到期时间」页面及客户端插件一键直调：

```json
{
  "base_currency": "USD",
  "wallet": {
    "balance_micro": 0,
    "held_micro": 0,
    "debt_micro": 0
  },
  "key": {
    "id": "key_01J...",
    "name": "tr-order-9812",
    "key_prefix": "sk-rm-a8f2",
    "budget_micro": null,
    "spent_micro": 142000,
    "held_micro": 0,
    "allowed_models": ["translate-fast", "translate-pro"],
    "expires_at": null
  },
  "active_entitlements": [
    {
      "subscription": {
        "id": "sub_01J...",
        "plan_id": "pln_tr_pack_5m",
        "plan_revision": 1,
        "status": "active",
        "starts_at": "2026-12-29T03:00:00Z",
        "expires_at": "2027-01-28T03:00:00Z",
        "wallet_opt_in": false
      },
      "plan": {
        "id": "pln_tr_pack_5m",
        "revision": 1,
        "name": "翻译 500 万 Token 月包",
        "price_micro": 1990000,
        "duration_days": 30,
        "quota_unit": "tokens",
        "quota_total": 5000000,
        "quota_5h_micro": 600000,
        "quota_7d_micro": null,
        "stacking_mode": "parallel",
        "model_scope": ["translate-fast", "translate-pro"],
        "model_weights": {"translate-fast": 1, "translate-pro": 3},
        "output_token_weight": 1
      },
      "window_total": {
        "quota_unit": "tokens",
        "window_kind": "total",
        "window_start": "2026-12-29T03:00:00Z",
        "window_end": "2027-01-28T03:00:00Z",
        "limit_micro": 5000000,
        "used_micro": 128400,
        "held_micro": 0,
        "remaining_micro": 4871600
      },
      "window_5h": {
        "quota_unit": "tokens",
        "window_kind": "5h",
        "window_start": "2026-12-29T03:00:00Z",
        "window_end": "2026-12-29T08:00:00Z",
        "limit_micro": 600000,
        "used_micro": 128400,
        "held_micro": 0,
        "remaining_micro": 471600
      }
    }
  ],
  "scheduled_entitlements": []
}
```

- 同步将该端点注册至 `/openapi.json`、`/llms.txt` 与 `whitelabel_firewall_test.go` 全路径扫描列表（确保零供应商/路由/成本泄露）。

### 4.3 幂等授包与 Portal 多包兼容契约

1. **`POST /api/v1/admin/users/{id}/subscriptions` 幂等与排队增强**：
   - 请求体向后兼容扩展为：`{"plan_id": "...", "queue": false, "source_ref": "..."}`（`queue` 与 `source_ref` 均为可选字段）：
     - 若传入非空 `source_ref`（例如外部订单号 `"order:tb_20261229_001"`）：利用 `user_subscriptions` 既有的 `UNIQUE (source, source_ref)` 约束实现**严格幂等**——相同 `(user_id, plan_id, source_ref)` 重试直接返回已创建的 `UserSubscription`（`200 OK`），不同 `user_id` 或 `plan_id` 复用同一 `source_ref` 返回 `409 Conflict`；
     - 若 `queue: true`：当目标套餐为 `stacking_mode == "queue"` 且用户已有未到期 `queue` 订阅时，自动顺延创建 `scheduled` 订阅（无需外部项目自行计算到期衔接时间）。
2. **Portal 接口 100% 向后兼容升级**：
   - `GET /api/v1/portal/overview` 与 `GET /api/v1/portal/subscriptions?summary=active`：
     - **保留**既有单对象字段 `active_subscription`（取扣减优先级第 1 的主生效权益，确保所有既有测试与旧逻辑零改动通过，并补上 `window_total`）；
     - **新增**数组字段 `active_subscriptions`（返回按扣减优先级排序的全部生效中权益包）与 `scheduled_subscriptions`（待生效续期包）。

### 4.4 外部垂直站 4 步极简对接手册（零计费代码）

外部翻译站/生图站后端仅需通过 `127.0.0.1` 调用以下 4 个现成接口即可完成全商业闭环：
1. **首次发卡/下单建号**：`POST /api/v1/admin/users`（建内部映射用户，`balance_micro: 0`）+ `POST /api/v1/admin/keys`（签发绑定模型范围的 `sk-rm-...` Key，外层映射为 `sk-fy-...`）；
2. **购买/续费/叠加油包**：`POST /api/v1/admin/users/{id}/subscriptions` 传 `{"plan_id": "<对应Token包/次卡/包月ID>", "queue": true, "source_ref": "<外部订单号>"}`；
3. **用户自助查余量与到期**：外层薄代理拿映射的 `sk-rm-...` 调 `GET /v1/entitlements`，原样渲染剩余 Token/次数与到期时间；
4. **人工风控换 Key / 封禁**：泄漏换 Key 调 `DELETE /api/v1/admin/keys/{old_id}` + `POST /api/v1/admin/keys`（`user_id` 名下剩余套餐进度 100% 无损保留）；确认封禁调 `PUT /api/v1/admin/keys/{id}/status`（`disabled`）。

---

## 5. 前端改造与存量实例切 USD 操作规范（`L5 · web/`）

### 5.1 管理台套餐抽屉与账单运营视图（`web/src/apps/admin/`）

1. **账本本位币显式提示（消除「为何显示 RMB/CNY」困惑）**：
   - 在 [BillingOpsView.tsx](../../web/src/apps/admin/BillingOpsView.tsx) 套餐面板头部右侧及 [BillingPlanDrawer.tsx](../../web/src/apps/admin/BillingPlanDrawer.tsx) 副标题展示显式徽标：`账本本位币：{currency}`（如 `USD` 或 `CNY`），并附精炼说明：*“套餐售价与金额型额度均以当前账本本位币记账；顶部 $/¥ 仅切换参考折算显示。”*
2. **`BillingPlanDrawer.tsx` 多单位动态表单与汇率提示**：
   - 新增 **「额度计量单位（`quota_unit`）」** 选择器：`金额（{cur}）` | `Token 数` | `调用次数`；
   - 新增 **「叠加模式（`stacking_mode`）」** 选择器：`顺延排队（续期月卡/年卡）` | `并行叠加（流量包/加油包/次卡）`；
   - **价格输入框**：固定标注 `价格（{cur}）`，输入框下方接入既有 [CurrencyConversionHint.tsx](../../web/src/apps/admin/CurrencyConversionHint.tsx)（当顶部显示币种与 `base_currency` 不同时实时展示 `≈ $4.03` / `≈ ¥71.28`）；新建套餐默认初值按本位币自适应（`USD` 默认 `9.9`、`5h=2`、`7d=15`；`CNY` 默认 `29`、`5h=10`、`7d=80`）；
   - **三窗口额度输入（`整期总额度` / `5 小时限额` / `7 天限额`，提示至少填一项）**：
     - `quota_unit === "money"`：标题全部显式带币种 `（{cur}）`（如 `5 小时额度（USD）`），提交时 `× 1,000,000` 转为微单位，并逐项挂载 `<CurrencyConversionHint />`；
     - `quota_unit === "tokens"`：标题切换为 `整期总 Token` / `5 小时 Token 上限` / `7 天 Token 上限`，输入正整数（**不乘 `1,000,000`**，不展示汇率提示，下方展示紧凑千分位/百万单位预览如 `5,000,000 Tokens`），并展开可选的 `输出 Token 折算倍率（默认 1×）`；
     - `quota_unit === "requests"`：标题切换为 `整期总次数` / `5 小时次数上限` / `7 天次数上限`，输入正整数（**不乘 `1,000,000`**）。
   - **高级折叠区「模型扣量倍率（可选）」**：支持添加 `模型 ID → 扣量整数倍率` 键值对（例如 `translate-pro → 3`），留空默认全部 `1×`。
3. **统一多单位格式化工具（`formatQuotaValue(value, quotaUnit, currency, referenceMoney, locale)`）**：
   - 统一替换管理台套餐列表（`BillingOpsView.tsx`）、订阅管理窗口进度条（`BillingSubsOrdersPanel.tsx` `WindowMini`）、Portal 总览与账单页（`PortalWindowBar.tsx`、`PortalOverviewSection.tsx`、`PortalBillingSection.tsx`、`PortalSubscriptionHistory.tsx`）：
     - `money` → 走 `referenceMoney(value, currency)`；
     - `tokens` → 格式化为精确整数 `${value.toLocaleString()} Tokens`（绝不走货币符号与汇率换算）；
     - `requests` → 格式化为精确整数 `${value.toLocaleString()} 次`（英文 `${value.toLocaleString()} reqs`）；
   - `PortalOverviewSection.tsx` 与 `PortalBillingSection.tsx` 遍历渲染 `active_subscriptions` 数组，当用户同时持有「包月套餐 + Token 加油包」时并列展示每张卡的 `TOTAL / 5H / 7D` 进度条与到期日。

### 5.2 存量 `CNY` 实例切换至 `USD` 账本的标准判定与操作路径

> [!IMPORTANT]
> 代码合入不会（也不应）未经审计自动修改生产数据库的 `base_currency`。任何实例从 `CNY` 切到 `USD` 按以下二选一路径执行：

1. **路径 1 · 零流水新实例 / 测试环境（后台 10 秒直切）**：
   - 条件：`ledger_entries` 为空、所有用户 `balance_micro = 0` 且 `held_micro = 0`、`payment_orders` 为空；
   - 操作：进入管理台 **「系统设置 → 商业与支付」**（[CommerceSettingsPanel.tsx](../../web/src/apps/admin/CommerceSettingsPanel.tsx#L129-L137)），将「基准币种」改为 `USD` 保存，套餐抽屉立即变为 `USD`。
2. **路径 2 · 已有流水/余额/订单的存量实例（M18 受控 CLI 切账）**：
   - 条件：已触发 `ledger denomination is locked` 本位币锁；
   - 操作：按 [cmd/server/ledger_cutover.go](../../cmd/server/ledger_cutover.go) 标准五步执行：`ledger-maintenance`（`draining` → `frozen`）→ `ledger-manifest` → 数据库物理备份 → `ledger-cutover`（按批准汇率 `R₀` 折算余额、模型价、套餐 `price_micro` 及 `money` 型窗口，同时**保持 `tokens` / `requests` 套餐物理额度不变**）→ `ledger-verify --release`。

---

## 6. 改动文件清单、LOC 预算与验收门禁

### 6.1 改动文件与 `<= 600 LOC` 预算核验

| 层级 | 文件路径 | 当前 LOC | 预计改动后 LOC | 职责说明 |
|---|---|---:|---:|---|
| `L0` Migration | `migrations/sqlite/0036_multi_unit_entitlements.sql` | 新建 | ~95 | SQLite 表重建、触发器恢复、去唯一活跃索引、`holds` 扩展 |
| `L0` Migration | `migrations/postgres/0036_multi_unit_entitlements.sql` | 新建 | ~65 | PG 增量列、动态替换旧 `CHECK`、去唯一活跃索引、`holds` 扩展 |
| `L0` Store | `internal/store/migrate.go` | 77 | ~105 | 支持 `-- relaymux:sqlite_fk_off` + 提交前 `PRAGMA foreign_key_check` |
| `L0` Domain | `internal/domain/subscription.go` | 125 | ~240 | `QuotaUnit`、`QuotaTotal`、`StackingMode`、`ModelWeights` 及强校验 |
| `L0` Store | `internal/store/entitlement_units.go` | 新建 | ~140 | `money`/`tokens`/`requests` 预扣与结算计量公式、模态准入与倍率计算 |
| `L0` Store | `internal/store/funding.go` | 289 | ~410 | 多候选包优先级选包、`total/5h/7d` 锁序、跨包溢出、窗口结算/释放 |
| `L0` Store | `internal/store/entitlements.go` | 72 | ~145 | `parallel` 并行激活 vs `queue` 排队续期 + `source_ref` 幂等授包 |
| `L0` Store | `internal/store/subscriptions.go` | 326 | ~450 | 新字段 CRUD、`ListActiveSubscriptions`、`ListScheduledSubscriptions` |
| `L0` Store | `internal/store/ledger.go` | 486 | ~515 | `HoldRequest` 物理估算字段透传、`holds` 新列读写（控制在 520 LOC 内） |
| `L0` Store | `internal/store/m5_billing.go` | 289 | ~325 | 管理台订阅列表含 `WindowTotal`、`ResetSubscriptionQuota` 覆盖 `total` |
| `L0` Store | `internal/store/ledger_plans.go` & `ledger_manifest.go` | 155 / 88 | ~195 / ~95 | M18 切账仅换算 `money` 额度、保留 `tokens`/`requests` 物理量 |
| `L3` Ledger/Sub | `internal/ledger/estimator.go` & `internal/subscription/service.go` | 247 / 149 | ~265 / ~175 | 导出 `EstimateHoldOutputTokens`；暴露多包查询与幂等授包 |
| `L5` API | `internal/api/entitlements_handlers.go` | 新建 | ~145 | `GET /v1/entitlements` 数据面查余量 + OpenAPI / `llms.txt` 描述 |
| `L5` API | `internal/api/auth_handlers.go` & `admin_subscriptions.go` & `errors.go` | 283 / 209 / 275 | ~320 / ~265 / ~290 | `RELAYMUX_ADMIN_API_TOKEN` 机器鉴权、套餐新字段、结构化 `429` 响应头 |
| `L5` API | `internal/api/dataplane.go` & `portal_console.go` & `public_portal_handlers.go` | 313 / 366 / 328 | ~330 / ~395 / ~350 | 传入 `EstInput/OutputTokens` 与 `RequestedUnits`；Portal 返回 `active_subscriptions` |
| `L5` Web | `web/src/apps/admin/BillingPlanDrawer.tsx` & `BillingOpsView.tsx` & `BillingSubsOrdersPanel.tsx` | 208 / 339 / 316 | ~370 / ~385 / ~345 | 币种徽标、实时汇率提示、多单位表单与倍率编辑、多窗口展示 |
| `L5` Web | `web/src/apps/portal/PortalWindowBar.tsx` & `PortalOverviewSection.tsx` & `PortalBillingSection.tsx` & `PortalSubscriptionHistory.tsx` + `i18n` | 42–373 | 全部 `<= 420` | 多单位格式化（拒绝把 Token/次数当金额换算）、多并行权益卡展示、中英双语对齐 |

### 6.2 实证验收矩阵（Pass Gates）

1. **双库迁移与外键完整性测试（SQLite + PostgreSQL 16）**：
   - 存量含 `subscription_plans`、`user_subscriptions`、`subscription_window_usage`、`redeem_batches`、`payment_orders`、`holds` 数据的旧库升级 `0036` 后，`PRAGMA foreign_key_check` 零告警，且 `0020` `ledger_maintenance` 冻结触发器在 `frozen`/`verifying` 模式下依然 100% 拦截对 `subscription_plans` 与 `subscription_window_usage` 的写入。
2. **多单位并发 CAS 与防薅穿回归测试**：
   - **50 并发竞态**：`quota_unit = "tokens"`（`quota_total = 10,000`）与 `quota_unit = "requests"`（`quota_total = 10`）在 50 协程并发 `HoldBalance` 下零超卖、钱包余额零误扣；
   - **Disjoint Token 与倍率结算**：带 `cached_input_tokens` + `reasoning_tokens` 的流式请求，按 `(in + cached + write + (out + reasoning) * output_token_weight) * model_weight` 精确扣减 `subscription_window_usage`，同时 `usage_records.allowance_micro` 精确记录 USD 零售等值金额；
   - **多模态防薅穿**：`tokens` 套餐（即使 `model_scope = ["*"]`）请求 `per_call` 生图模型时自动跳过该 `tokens` 包；`requests` 套餐请求 `n: 4` 生图预扣 `4 × weight` 并在上游仅返回 `2` 张或 `502` 失败时精确退回差额/全额；
   - **多包并行与跨包溢出**：同一用户同时持有 `["translate-fast"]` 临期 Token 包（剩余 `300` Token）+ `["*"]` 月卡，请求需 `500` Token 时自动跳过不足的 1 号包落入 2 号包，耗尽后按 `wallet_opt_in` 回退钱包或返回含 `X-RelayMux-Quota-Unit` 的 `429`。
3. **M18 `CNY → USD` 切账兼容性测试**：
   - 同时存在 `money`、`tokens`、`requests` 三类套餐与活跃 `total/5h/7d` 窗口时执行完整 `ledger-cutover` → `ledger-verify --release`：验证三类套餐的 `price_micro` 均折算为 USD，`money` 额度折算为 USD，而 `tokens` 与 `requests` 套餐的 `quota_total/5h/7d` 及已用额度 **100% 保持原物理整数不变**。
4. **无头接入、白标防火墙与全套前端/E2E 门禁**：
   - `RELAYMUX_ADMIN_API_TOKEN` 鉴权测试（含开启 Admin TOTP 场景、弱 Token 拒绝启动、审计日志落盘）与 `POST /api/v1/admin/users/{id}/subscriptions` 的 `source_ref` 幂等重放测试；
   - `whitelabel_firewall_test.go` 覆盖 `GET /v1/entitlements`、`/api/v1/public/plans`、`/api/v1/portal/overview`、`/api/v1/portal/subscriptions` 零敏感字段泄露；
   - 全套铁门禁全绿：`gofmt -l .`、Linux/Windows `CGO_ENABLED=0 go vet ./...`、`go test -race ./...`、`pnpm run typecheck`、`lint`、`test:eslint-rules`、`check:loc`、`build`、`check:whitelabel`、`check:i18n` 及 Playwright 桌面明暗 + 390px 移动端 E2E（验证创建 USD/Token/次数套餐抽屉标签切换与 `CurrencyConversionHint` 实时提示）。
