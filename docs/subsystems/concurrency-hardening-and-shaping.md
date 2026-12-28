# 并发热路径加固、细粒度流控与有界削峰（P0 + P1）实施规格

> **状态**：**Batch A（P0，commit `85c67a8`）与 Batch B（P1）均已完成并验收通过**  
> **目标仓库**：`relaymux`（基线 `main@5ecb2dd`）  
> **治理分级**：**Red Tier（CODEOWNERS 必审）**——涉及 `internal/store/`、`internal/auth/`、`internal/egress/`、`internal/router/` 与双库增量迁移 `migrations/{sqlite,postgres}/0035_concurrency_shaping.sql`。  
> **交付节奏**：按 **Batch A（P0 · Zero-Migration 热路径去读去锁扩池）** → **Batch B（P1 · `0035` 迁移 + 模型级限流 + 有界排队 + 上游整形 + 重试）** 两批顺序交付与独立验收。

---

## 0. 目标、红线与明确非目标

### 核心目标
1. **Batch A（P0 · 单机并发热路径提速，Zero-Migration，零账本写路径改动）**：
   - 将热缓存命中态下、核心 3 账本/对账事务（`HoldBalance`、`StartAttempt`、`FinalizePurchase`）之外的独立热路径 `SELECT` 从当前实测 **9–11 次压降至 `0`**，非托管路由 `PinRouteCall` 空转事务降至 **`0`**，热路径 `TouchAPIKeyLastUsed` 同步写降至 **`0`**；
   - 彻底消除非财务热点写放大与缓存雪崩（`TouchAPIKeyLastUsed` 60s 内存去抖批刷、移除 `tryHoldSubscriptionTx` 盲写 `UPDATE user_subscriptions`、修复 Gemini 双重鉴权、`RecordProviderHealth` 精准失效防全站路由缓存踩踏 + 重复熔断防抖）；
   - 开放 PostgreSQL 连接池与 Egress 传输池环境变量配置，消除内存限流器与路由器的全局单锁争用及切片内存慢泄漏。
2. **Batch B（P1 · 脉冲削峰、细粒度流控与退避重试，增量迁移 `0035`）**：
   - 支持 **Model-First 模型级（及可选模型 × Tier 覆盖）** 独立并发 / RPM / TPM 限流，采用**三桶无毒化模型**（特例模型独立桶 + 默认模型 Tier 桶 + Tier 稳定总天花板）并**在 Key 未设限流（`nil`）时跳过 Key 桶**，彻底消除隐式 `60 RPM / 10 并发` 截断与跨模型误杀，统一覆盖全部 4 个数据面入口；
   - 在**用户并发槽**与**上游 Provider 并发槽**支持可控的**短时有界排队（Bounded Wait Queue，默认 `0` 保持 Fail-Fast，单次请求统一总等待预算 `<= 10s`）**，削平沉浸式翻译 / IDE 补全等 1–3 秒脉冲流量；
   - 支持**上游 Provider 主动 RPM / TPM 整形**（接近限额先切备路而非撞 `429` 熔断，与多模态并发槽统一）及**首字节前单调 `attemptSeq` 瞬态退避重试（`retry_times`，绝不重试排队超时）**。

### 不可逾越红线
- **10 模块单向 DAG**：严守 `L0(domain/store/egress/ops) ← L1(auth/brand/ratelimit) & L2(catalog/router/pricingsync) ← L3(ledger/pricing/subscription/payment) ← L4(protocol/multimodal/media/pluginrt/guardrails/compute) ← L5(api/cmd/web)`，不新增顶层 `internal/*` 包。
- **财务与安全强一致**：绝不效仿有损异步额度批扣；钱包余额、`Hold/Settle/Release`、`api_keys` 预算与 `spent_micro`、订阅 5h/7d 窗口、`user_debts`、M18 维护模式冻结/割接、`FinalizePurchase`/`RecoverUsage` 崩溃恢复、Key 吊销与账号禁用维持 **100% 强一致零超卖**。
- **单静态二进制 & Clean-Room**：不引入 Redis 强依赖，不复制任何 GPL/AGPL 代码，非生成生产文件严守 `<= 600 LOC`，白标公开与 Portal 响应严禁泄露内部流控/供应商参数。

### 明确 Non-Goals（含评审裁剪项）
- **不包含** `skippedKeyHold` / 异步 `api_keys.spent_micro`（同 Key 仍锁同一 `users` / 订阅行，且会破坏 M18 割接与重启精确性）；
- **不包含** SQLite 独立 `readDB` 多连接池（`modernc/sqlite` 多连接存在 `busy_timeout` 与备份恢复风险，高并发生产走 PG）；
- **不包含** `FinalizePurchase` 单事务快路径改动（Batch A 保持 `recovery.go` 零改动求极稳，后续仅当 PG 实测 `holds` 双写成为 IOPS 瓶颈再独立评估）；
- **不包含** `auto_probe_recovery` 后台 `GET /v1/models` 解除熔断（上游 402/429 时该端点仍返 200 会导致 15s 熔断震荡）；
- **不包含** 单 Provider 多 Key 凭证池（留待 P2）与 Redis 分布式限流（留待 P3）；不修改 `paymux` 伴生仓库。

---

## 1. Batch A（P0 · Zero-Migration）：热路径去读、去锁、扩池与并发内核加固

### 1.1 补齐热路径只读配置缓存 & 鉴权静态投影（`L0 store` + `L1 auth` + `L5 api`）

在既有 [internal/store/hot_cache.go](../../internal/store/hot_cache.go)（5s TTL + Write-Through 失效 + 并发代际防回填）中新增 9 个只读分区，并确保对应**全部**写入口同步失效：

| 新增缓存分区 | 消除的热路径查库 | 完整写失效入口（含首次初始化与割接） | 强一致红线 |
|---|---|---|---|
| `hotBrand` | `ServeHTTP`（[server.go:323-326](../../internal/api/server.go#L323-L326)）每次 `/v1/*` POST 查 `brand_configs`（1–2 SELECT） | `UpsertBrand`、`CompleteSetup`（`m11_setup.go`） | 仅缓存站点 Host 与品牌只读配置 |
| `hotLedgerCurrency` | `LoadPriceContext`（[policy.go:60](../../internal/pricing/policy.go#L60)）每次 4 表 JOIN 查 `LedgerCurrency` | `SaveCommerceSettings`、`SaveSettingsAtomic`、`SetLedgerMaintenance`、`ApplyLedgerCutover`、`ReleaseVerifiedLedger`、`CompleteSetup` | 初始化、维护冻结、核验放行与币种割接时立即失效 |
| `hotRefPlan` | USD 下每次查 `ActiveReferencePricePlan` | `reference_rollout.go` 发布/激活入口、`RevertReferenceRollout`（`reference_reconciliation.go`） | 仅缓存只读生效方案与 revision |
| `hotProcurementRefs` | 选路逐候选路由 `CheckReferenceDispatch` 查 `active_price_references` | `reference_prices.go` / `reference_rollout.go` / `reference_reconciliation.go` 中变更 `active_price_references` 的全部写入口 | **不缓存带 `effective_at` 时间判定的放行结论，也绝不绕过 `StartAttempt` 事务 `FOR SHARE` 栅栏**；仅缓存是否存在活跃 `procurement` 绑定，对未跟随官方参考价的普通路由在选路预检直接短路 |
| `hotAccessTier` / `hotUserTierOverride` | `ResolveEffectiveUserLimits`（[auth.go:302-347](../../internal/store/auth.go#L302-L347)）每次 2 SELECT | `CreateAccessTier`、`UpdateAccessTier`、`UpsertUserTierOverride`、`CompleteSetup` | 深拷贝 `AllowedModels` 切片防调用方篡改 |
| `hotComputeRouteSet` | `PinRouteCall`（[m9_admission.go:15-40](../../internal/store/m9_admission.go#L15-L40)）每次尝试白开 `BEGIN + FOR UPDATE + ROLLBACK` 事务 | `CreateComputeDeployment`、`UpdateComputeDeployment`、`DeleteComputeDeployment`、`m9_publish.go` 发布/替换入口、`UpsertModelRoute`（`routes.go` 在 `Commit()` 之后） | 缓存全量 `published_route_id` 及 `drain_state != 'active'` 路由集合；普通活跃路由直接跳过 DB 事务返回 `(false, nil)` |
| `hotAuthKey` / `hotAuthUser` | `AuthenticateAPIKey`（[auth/service.go:331-363](../../internal/auth/service.go#L331-L363)）每次查 `api_keys` + `users` | `CreateAPIKey`/`UpdateAPIKey`/`AdminUpdateAPIKey`/`RevokeAPIKey`/`transitionAPIKeyStatus`/`ApplyLedgerCutover`；`CreateUser`/`SetUserStatus`/`CompleteSetup` | **新增专用只读投影方法 `GetAuthAPIKeyByHash` 与 `GetAuthUserByID`**：严格**不含 `balance_micro`、`held_micro`、`spent_micro`**；既有 `GetUserByID` 保持 0 缓存直查库，确保 [hot_cache_test.go](../../internal/store/hot_cache_test.go) 中 `TestM10SensitivityAndConcurrentInvalidation` 100% 零回归 |

**顺手修复的双重鉴权缺陷**：
- [dataplane.go:139-179](../../internal/api/dataplane.go#L139-L179) 中 `handleGeminiModels` 先调一次 `AuthenticateAPIKey`，随后进入 `handleInferenceOperation` 又调了一遍；改为抽离 `handleInferenceWithAuth(w, r, ac, ...)`，消除 Gemini 路径重复鉴权。

### 1.2 消除 3 处高频非财务无效写锁与缓存雪崩（`L0 store` + `L2 router` + `L5 api`）

新建 `internal/store/key_stats_buffer.go`（约 120 行）：

1. **`TouchAPIKeyLastUsed` 内存 60s 去抖批刷（覆盖全部 12 个鉴权入口，无 `store.Open` 隐式协程）**：
   - 保留 `AuthenticateAPIKey` 中的 `s.store.TouchAPIKeyLastUsed(ctx, key.ID)` 调用点，确保 `/v1/chat/completions`、`/v1/models`、`/v1/usage`、`/v1/rerank`、多模态等全部鉴权入口行为一致；
   - `Store.TouchAPIKeyLastUsed` 改为非阻塞写入内存去抖表（同 Key 60s 内只记录 1 次，超阈值 `4096` 自动驱逐旧项防内存膨胀）；
   - 由 `RunCommerceWorkers`（[admin_commerce.go:70](../../internal/api/admin_commerce.go#L70)）每 `30s` 周期调用 `Store.FlushKeyLastUsed(ctx)`，并在 `Store.Close()` 与 `SetLedgerMaintenance(..., "frozen")` 之前同步 flush；
   - **PG 维护触发器兼容**：`FlushKeyLastUsed` 写盘前先确认当前 `ledger_maintenance.mode == "normal"`，非 `normal` 时跳过写库并丢弃维护期间记录，避开 PostgreSQL `BEFORE UPDATE FOR EACH STATEMENT` 冻结触发器报错，确保 [ledger_maintenance_test.go:69](../../internal/store/ledger_maintenance_test.go#L69) 与 [m18_cutover_test.go:206](../../internal/api/m18_cutover_test.go#L206) 零回归。
2. **移除 `tryHoldSubscriptionTx` 每次 Hold 的无条件写锁**：
   - 将 [funding.go:95](../../internal/store/funding.go#L95) 中每次 Hold 必跑的 `UPDATE user_subscriptions SET status='expired'` 移出热路径（热路径紧随其后的 `SELECT` 本就带 `expires_at > ?` 条件，语义 100% 一致），改为在 `RunCommerceWorkers` 中每 `60s` 执行一次全局低频过期归档（仅在 `ledger_maintenance.mode == 'normal'` 下运行）。
3. **止血 `RecordProviderHealth` 全站路由缓存雪崩**：
   - [catalog.go:204-212](../../internal/store/catalog.go#L204-L212) 中 `RecordProviderHealth` 改为按 `providerID` **精准失效** `hotProvider(providerID)` 及仅包含该 `providerID` 的 `hotRoutes` 缓存条目，同时**必须递增 `hotRoutes.generation++`**（保留并发读写防回填不变量，避免并发旧读把过期路由插回缓存）；
   - [router.go:412-444](../../internal/router/router.go#L412-L444) 中 `RecordFailure` 当内存 `cooldowns[providerID]` 已处于有效熔断且本次状态未升级（例如普通 429 重复撞墙、未升级为 401/403 认证熔断且新 `until` 延长 `< 5s`）时，仅更新内存态、跳过重复写 DB，杜绝 429 风暴下的写放大。

### 1.3 连接池配置化与内存并发内核重构（`L0 store/egress` + `L1 ratelimit` + `L2 router` + `L5 cmd/server`）

1. **数据库与出口传输池环境变量**（新建 `cmd/server/pool_config.go` 解析校验，保持 `cmd/server/main.go` 远低于 600 行，并修复 `WithEgressOptions` 仅在配置了 `RELAYMUX_EGRESS_ALLOW_CIDRS` 时才传入的隐藏问题）：

| 环境变量 | 默认值 | 合法范围 | 说明 |
|---|---|---|---|
| `RELAYMUX_DB_MAX_OPEN_CONNS` | PG `50`（SQLite 固定 `1`） | `5–500` | PostgreSQL 最大打开连接数（原硬编码 `25`） |
| `RELAYMUX_DB_MAX_IDLE_CONNS` | PG `15` | `1–max_open` | PostgreSQL 最大空闲连接数（原硬编码 `5`） |
| `RELAYMUX_DB_CONN_MAX_LIFETIME_SEC` | `1800` | `60–86400` | PostgreSQL 连接最大存活秒数 |
| `RELAYMUX_EGRESS_MAX_IDLE_PER_HOST` | `128` | `16–1024` | 直连与代理 `http.Transport.MaxIdleConnsPerHost`（原硬编码 `32`） |
| `RELAYMUX_EGRESS_MAX_IDLE_CONNS` | `256` | `32–2048` | `http.Transport.MaxIdleConns`（原硬编码 `128`） |
| `RELAYMUX_EGRESS_MAX_POOLED_PROXIES` | `256` | `16–2048` | 独立隔离代理传输池 LRU 上限（原硬编码 `64`） |

2. **`ratelimit.Enforcer` 64 分片锁 + 过期清理**（[internal/ratelimit/limiter.go](../../internal/ratelimit/limiter.go)）：
   - 将全局单 `sync.Mutex` 替换为 `[64]limitShard`（按 FNV-1a 哈希 `userID`/`keyID` 路由；需要同时锁定两个分片时，严格按**分片索引升序加锁**杜绝死锁）；
   - 新增分片惰性过期清理（按操作步长自动清除超过 2 分钟无活动的空 `windows` 键），根治长期运行的内存单调增长。
3. **`router.Router` 并发槽与熔断/粘性拆锁**（[internal/router/router.go](../../internal/router/router.go)）：
   - 将 `inFlight` 拆为独立 `slotMu`，与 `stateMu`（管 `cooldowns`/`sticky`）彻底解耦，确保 `RecordFailure` 清理某 Provider 的 `sticky` 条目时绝不阻塞其他所有请求的并发槽 `Acquire/Release`。

---

## 2. Batch B（P1 · 增量迁移 `0035`）：模型级三桶流控、短时有界排队、上游整形与退避重试

### 2.1 双库增量迁移 `0035_concurrency_shaping.sql`

严格保持 `migrations/sqlite/0035_concurrency_shaping.sql` 与 `migrations/postgres/0035_concurrency_shaping.sql` 语义镜像（全量 `ADD COLUMN ... NOT NULL DEFAULT`，旧数据零停机兼容，默认全部关闭新排队/整形）：

```sql
-- migrations/{sqlite,postgres}/0035_concurrency_shaping.sql
ALTER TABLE models ADD COLUMN traffic_policy_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE providers ADD COLUMN rpm_limit INTEGER NOT NULL DEFAULT 0 CHECK (rpm_limit >= 0);
ALTER TABLE providers ADD COLUMN tpm_limit INTEGER NOT NULL DEFAULT 0 CHECK (tpm_limit >= 0);
ALTER TABLE providers ADD COLUMN max_queue_wait_ms INTEGER NOT NULL DEFAULT 0 CHECK (max_queue_wait_ms >= 0);
ALTER TABLE providers ADD COLUMN max_queue_depth INTEGER NOT NULL DEFAULT 0 CHECK (max_queue_depth >= 0);
```

### 2.2 领域契约与白标隔离（`L0 · internal/domain/traffic_policy.go`）

新建 `internal/domain/traffic_policy.go`（约 150 行），为 `domain.Model` 新增 `TrafficPolicyJSON string`，为 `domain.Provider` 新增 `RPMLimit`、`TPMLimit`、`MaxQueueWaitMs`、`MaxQueueDepth`：

```go
type ModelTierTrafficLimit struct {
	UserMaxConcurrency int `json:"user_max_concurrency,omitempty"` // 0 = 继承模型默认或 Tier 默认
	UserRPMLimit       int `json:"user_rpm_limit,omitempty"`       // 0 = 继承
	UserTPMLimit       int `json:"user_tpm_limit,omitempty"`       // 0 = 不限 TPM
	UserQueueWaitMs    int `json:"user_queue_wait_ms,omitempty"`   // 0 = Fail-Fast，上限 10000ms
}

type ModelTrafficPolicy struct {
	UserMaxConcurrency int                              `json:"user_max_concurrency,omitempty"`
	UserRPMLimit       int                              `json:"user_rpm_limit,omitempty"`
	UserTPMLimit       int                              `json:"user_tpm_limit,omitempty"`
	UserQueueWaitMs    int                              `json:"user_queue_wait_ms,omitempty"`
	RetryTimes         int                              `json:"retry_times,omitempty"`      // 0..3，默认 0
	RetryBackoffMs     int                              `json:"retry_backoff_ms,omitempty"` // 50..2000，默认 250
	TierOverrides      map[string]ModelTierTrafficLimit `json:"tier_overrides,omitempty"`   // key 为小写 tier_slug，最多 32 项
}
```

- **入库强校验**：使用 `json.Decoder.DisallowUnknownFields()`；`UserQueueWaitMs` / `Provider.MaxQueueWaitMs` 限制 `0..10000`；`RetryTimes` 限制 `0..3`；`RetryBackoffMs` 限制 `0` 或 `50..2000`；`Provider.MaxQueueDepth` 限制 `0..2000`；负值或未知键名一律返回 `domain.ErrInvalidConfig`（HTTP `400`）。
- **白标防火墙**：`traffic_policy_json` 及 Provider 流控字段**仅存在于 Admin 接口与内部热缓存**，严禁出现在 `/v1/models`、`/api/v1/public/*`、`/api/v1/portal/*`（注意不全局封杀 `/api/v1/portal/keys` 合法返回的 `rpm_limit`，而是精确封禁 `traffic_policy`、`tpm_limit`、`max_queue_wait_ms`、`max_queue_depth`），并在 `whitelabel_firewall_test.go` 加入断言回归。

### 2.3 模型级三桶无毒化流控 + 跳过空 Key 桶 + 用户槽有界排队（`L1 · internal/ratelimit`）

新建 `internal/ratelimit/policy.go`（约 240 行），统一接入全部 4 个数据面入口（[dataplane.go](../../internal/api/dataplane.go)、[rerank_handlers.go](../../internal/api/rerank_handlers.go)、[multimodal_handlers.go](../../internal/api/multimodal_handlers.go)、[music_transcription_handlers.go](../../internal/api/music_transcription_handlers.go)）：

1. **三桶无毒化流控规则**：
   - `limits.BypassRateLimits == true`：直接放行。
   - **特例模型桶 `user-model:{uid}:{modelID}`**：若模型 `traffic_policy`（优先 `TierOverrides[tierSlug]`，其次顶层默认）配置了 `> 0` 的并发 / RPM / TPM，则按模型策略校验该桶。
   - **默认模型桶 `user-default:{uid}`**：模型未配置对应维度策略时，按用户 `EffectiveUserLimits`（`Tier` + `UserTierOverride`）校验默认桶（100% 兼容存量模型，不被高并发特例模型“带涨”）。
   - **用户稳定总天花板 `user-total:{uid}`**：所有模型共同计入，但阈值取**该用户所属 Tier 下的稳定常数**（在 `hotModels` 刷新时 `O(M)` 预计算、热路径 `O(1)` 零查库）：
     - `userTotalCap = max(effectiveUserLimit, maxConfiguredModelLimitForTier)`；
     - 彻底杜绝跨模型桶毒化（跑 6 个 `qwen-flash` 时发 `claude-opus` 不误杀），又严防多模型扇出绕过，且 Free/Pro 按各自 Tier 严格隔离。
   - **API Key 桶（杜绝跨模型 Key 毒化）**：仅当 `key.MaxConcurrency != nil && *key.MaxConcurrency > 0` 或 `key.RPMLimit != nil && *key.RPMLimit > 0` 时独立校验 Key 桶；留空（`nil`）时直接跳过 Key 桶检查。
2. **TPM 滑动窗口（预扣 + 释放后安全校准）**：
   - 60 秒级环形数组 `[60]int64`；入站按 `estInputTokens` 预扣，结算后调用 `lease.RecordActualTokens(actualTotalTokens)` 补差（保证在流式 `lease.Release()` 之后调用依然完全安全）。
3. **用户并发槽短时有界排队（严控总预算 `<= 10s`，零 DB 占锁）**：
   - 仅当**并发槽满**且 `user_queue_wait_ms > 0` 时进入 FIFO 等待队列（RPM/TPM 超限不排队直接返 `429`）；
   - 槽释放时通过通道精准唤醒队首 1 个等待者；`ctx.Done()`、队列满或超时立即摘除并返回 `429`/`499`（在 handler 层显式处理 `context.Canceled` 避免落入 `500`）。

### 2.4 上游主动 RPM/TPM 整形、Provider 有界排队与首字节前单调 `attemptSeq` 重试（`L2 router` + `L5 api`）

新建 `internal/router/shaping.go`（约 230 行）和 `internal/api/dataplane_dispatch.go`（约 210 行）：

1. **上游 Provider 主动 RPM / TPM 整形（覆盖文本 + 多模态统一槽）**：
   - 每个 Provider 维护 60s 环形秒桶 `rpmRing` / `tpmRing` + 并发槽 `inFlight`；
   - 主动整形触发返回 `PermitRateSaturated` 立即切备路，**绝不调用 `RecordFailure` 触发 30s 熔断**。
2. **Provider 并发槽短时有界排队（统一全请求等待预算 `<= 10s`，零 DB 事务持锁）**：
   - 同优先层先非阻塞找空槽路由；同层全满时，若存在 `max_queue_wait_ms > 0` 的候选且全请求剩余排队预算 `> 0`，选最短队列等待（在 `PinRouteCall` / `StartAttempt` 之前，等待期 0 DB 连接、0 行锁）；超时或队列满立即尝试下一优先层备路。
3. **首字节前可配瞬态退避重试（单调 `attemptSeq++` + 严禁重试排队超时）**：
   - 跨轮重试使用单调递增 `attemptSeq++` 传入 `StartAttempt`，彻底避免 `supplier_attempts(request_id, attempt)` 主键冲突；
   - 仅当未向客户端写出任何响应字节、客户端 `ctx` 未取消、且本轮为上游瞬态网络/`502`/`503`/`504` 错误时按 `retry_times`（0..3）与 ±20% jitter 退避重试（**严禁对排队超时触发重试，401/402/403/429 立即冷却不重打同渠道**）；单轮瞬态 `502/503/504` 在重试耗尽后再触发熔断冷却。

### 2.5 Admin API 与管理台配置界面（`L5 api` + `web/src/apps/admin`）

1. **Admin API（指针语义部分更新）**：
   - `modelUpsertRequest` 新增可选 `*string TrafficPolicyJSON`；
   - Provider CRUD 新增可选指针字段 `RPMLimit`、`TPMLimit`、`MaxQueueWaitMs`、`MaxQueueDepth`，编辑时省略自动保留旧值。
2. **Admin 管理台（严守 `<= 600 LOC` 与 100% EN/ZH i18n）**：
   - 新建 `ModelTrafficPolicySection.tsx` + `modelTrafficPolicyForm.ts` 挂入 `ModelFormPanel.tsx`；
   - 新建 `ProviderShapingFields.tsx` 挂入 `ProviderFormDrawer.tsx`；
   - 补齐 `types.ts` 与 `i18n/{en,zh}-catalog.ts` 对等中英文词条。

---

## 3. 改动文件清单与 `<= 600 LOC` 预算

### Batch A（P0 · Zero-Migration）

| 层级 / 审批 | 文件路径 | 当前行数 | 预计行数 | 变更要点 |
|---|---|---:|---:|---|
| `L0` **Red** | `internal/store/store.go` | 287 | ~325 | PG 连接池可配置项（默认 `50/15/1800s`）、`Close()` 同步刷空 `keyLastUsed` |
| `L0` **Red** | `internal/store/hot_cache.go` | 157 | ~275 | 新增 9 个热配置分区 + 按 `providerID` 精准失效 `hotRoutes`（保留 `generation++`） |
| `L0` **Red** | `internal/store/key_stats_buffer.go` | —（新增） | ~120 | `TouchAPIKeyLastUsed` 60s 内存去抖 + `FlushKeyLastUsed`（校验 `mode == 'normal'`） |
| `L0` **Red** | `internal/store/auth.go` / `m5_auth.go` / `m6_ops_keys.go` / `m11_setup.go` | 347 / 232 / 385 / 145 | ~400 / ~238 / ~395 / ~155 | 新增 `GetAuthAPIKeyByHash` / `GetAuthUserByID`、缓存 `ResolveEffectiveUserLimits`、全写入口失效（含 `CompleteSetup` 与 `ApplyLedgerCutover`） |
| `L0` **Red** | `internal/store/brand.go` / `ledger_currency.go` / `ledger_verification.go` / `reference_price_plans.go` / `reference_dispatch.go` / `reference_reconciliation.go` | 146 / 100 / 166 / 131 / 82 / 140 | ~160 / ~115 / ~170 / ~145 / ~105 / ~145 | 接入 `hotBrand` / `hotLedgerCurrency` / `hotRefPlan` / `hotProcurementRefs` 与全写入口失效 |
| `L0` **Red** | `internal/store/m9_admission.go` / `m8_compute_deployments.go` / `m9_publish.go` / `routes.go` | 101 / 443 / 120 / 333 | ~130 / ~452 / ~128 / ~340 | `PinRouteCall` `hotComputeRouteSet` 零事务快路径及全写入口失效（在事务 `Commit()` 之后） |
| `L0` **Red** | `internal/store/funding.go` / `catalog.go` | 285 / 486 | ~300 / ~498 | 移除 `tryHoldSubscriptionTx` 盲写 + 新增低频 `ExpireSubscriptions`、`RecordProviderHealth` 精准失效 |
| `L0` **Red** | `internal/egress/client.go` | 348 | ~380 | `Options` 支持可配 `MaxIdleConnsPerHost` / `MaxIdleConns` / `MaxPooledProxies`（新默认 `128 / 256 / 256`） |
| `L1` **Red** | `internal/auth/service.go` | 363 | ~363 | `AuthenticateAPIKey` 切换 `GetAuthAPIKeyByHash` / `GetAuthUserByID`（保留 `TouchAPIKeyLastUsed` 内存去抖调用） |
| `L1` Yellow | `internal/ratelimit/limiter.go` | 211 | ~275 | 64 分片锁（按升序锁防死锁）+ 分片周期清理过期 `windows` 键 |
| `L2` **Red** | `internal/router/router.go` | 499 | ~530 | 并发槽 `inFlight` 独立 `slotMu` 拆锁、`RecordFailure` 重复熔断写库边沿防抖 |
| `L5` Yellow | `internal/api/dataplane.go` / `admin_commerce.go` / `cmd/server/main.go` / `cmd/server/pool_config.go` | 528 / 165 / 488 / — | ~525 / ~185 / ~495 / ~110 | 修复 Gemini 双重鉴权、`RunCommerceWorkers` 周期刷 `FlushKeyLastUsed` + 60s 归档过期订阅、拆分连接池 env 配置并确保 Egress 配置始终注入 |

### Batch B（P1 · 迁移 `0035` + 模型三桶流控 + 有界排队 + 整形与重试）

| 层级 / 审批 | 文件路径 | 当前行数 | 预计行数 | 变更要点 |
|---|---|---:|---:|---|
| `L0` **Red** | `migrations/{sqlite,postgres}/0035_concurrency_shaping.sql` | —（新增） | ~6 | `models.traffic_policy_json` + `providers` 4 个整形/排队列 |
| `L0` Yellow | `internal/domain/traffic_policy.go` / `m1_entities.go` | — / 319 | ~150 / ~330 | `ModelTrafficPolicy` / `ModelTierTrafficLimit` 校验与实体字段 |
| `L0` **Red** | `internal/store/catalog.go` / `routes.go` / `reference_model_pricing.go` | ~498 / ~340 / 350 | ~545 / ~360 / ~365 | 读写新列 + `hotModels` 顺带计算 Tier 稳定总天花板 |
| `L1` Yellow | `internal/ratelimit/policy.go` | —（新增） | ~250 | 三桶无毒化模型流控、跳过空 Key 桶、60s 环形 TPM 窗口、用户槽 FIFO 有界排队 |
| `L2` **Red** | `internal/router/shaping.go` | —（新增） | ~230 | Provider 主动 RPM/TPM 环形桶整形、Provider 并发槽有界排队（统一多模态） |
| `L5` Yellow | `internal/api/dataplane_dispatch.go` + 4 数据面入口 + `admin_catalog_*.go` | — | ~210 | 优先层派发、统一 `<= 10s` 总排队预算、单调 `attemptSeq` 重试、Admin CRUD 指针更新 |
| `L5` Web | `ModelTrafficPolicySection.tsx` / `modelTrafficPolicyForm.ts` / `ProviderShapingFields.tsx` + 挂载与 i18n | — | ~95–165 | 模型流控与上游整形配置表单 + 100% EN/ZH 词条 |

---

## 4. 实证验收门禁（Falsify Before Verify）

### 4.1 Batch A（P0）必过实证门禁
1. **热路径 SQL 计数基准（`internal/api/p0_hotpath_test.go`）**：利用 `sqlite.AuthorizerRegisterer` 在热缓存态实测 1 次 `POST /v1/chat/completions` 与 1 次 Gemini 请求的精确表访问计数：
   - 核心 3 事务（`HoldBalance`、`StartAttempt`、`FinalizePurchase`）之外的独立热路径 `SELECT`（`brand_configs`、`user_tier_overrides`、`access_tiers`、`commerce_settings`/`ledger_maintenance`、`active_price_references`、`api_keys`/`users` 鉴权读）全部降至 **`0`**；
   - 非托管活跃路由 `PinRouteCall` 对 `compute_deployments`/`compute_calls` 查询降至 **`0`**；
   - 热路径 `TouchAPIKeyLastUsed` 同步 `UPDATE api_keys` 降至 **`0`**（并在 `FlushKeyLastUsed` / `Close` 后落盘）；
   - 无订阅用户 `HoldBalance` 不再触发 `UPDATE user_subscriptions`；
   - Gemini 请求鉴权仅执行 1 次。
2. **安全与财务不变式零退化**：
   - `RevokeAPIKey` / `AdminSetAPIKeyStatus(disabled)` / `SetUserStatus(disabled)` 毫秒级立即生效；
   - `CompleteSetup` 后立即发起推理不报 `409 Conflict`；`ApplyLedgerCutover` / `ReleaseVerifiedLedger` / `RevertReferenceRollout` 后缓存立即可见；
   - `m18_reference_dispatch_test.go` 定时涨价 `effective_at` 测试 100% 通过；
   - 单 Provider 熔断时，其他无关模型的 `hotRoutes` 缓存命中率保持 `100%`，且并发旧读不会回填过期路由；
   - `TestUsageAtomicRecovery`、`TestM10SensitivityAndConcurrentInvalidation`、M18 维护冻结/割接测试、`go test -race` 并发压测全绿；
   - `go test -bench` 输出 `ratelimit.Enforcer` 64 分片并发吞吐基准对比。

### 4.2 Batch B（P1）必过实证门禁
1. **三桶无毒化模型级限流测试**：`Tier=4`、`qwen-flash=10`、`claude-opus=2` 下：未设限流 Key 跑 6 个 `qwen-flash` 时发 1 个 `claude-opus` 正常放行（零误杀）；未配置策略的普通模型仍严守 4 并发；10 个高并发模型扇出仍被 Tier 稳定总天花板封顶在 10；显式设限 Key 严格生效；TPM 预扣 + 释放后结算补差精确生效。
2. **有界排队、上游主动整形与单调 `attemptSeq` 重试测试**：脉冲削峰 10/10 绿灯、队列满与 `ctx` 取消 `< 50ms` 退队、全请求等待严守 `<= 10s`；上游主动 RPM/TPM 满时切备路不触发熔断；首字节前瞬态 `502` 按单调 `attemptSeq` 重试成功且绝不重试排队超时、首字节后严禁重试。
3. **全仓发布门禁**：`gofmt`、Linux/Windows 双平台 `go vet`、`go test -count=1 ./...`（含 `archtest` DAG & 600-LOC、白标防火墙、M8 13 制品 pins）、PG 16 与 `web` 全部 8 项门禁全绿。
