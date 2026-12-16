# M2 收口实施文档：`paymux` V1 独立支付网关 + Admin 控制台补齐

**状态：** 已全部完成实现与双二进制联调验收（`relaymux` Admin A1–A7: `dd42666`；`paymux` V1 全部 7 渠道: `1522202`）  
**适用范围：**
1. 独立私有仓库 `D:\AgyRepo\RelayMux\paymux`（`paymux` V1 收银台与支付通道服务）
2. 主仓库 `relaymux` Admin 控制台（`web/src/apps/admin/`）全量后端能力补齐
3. M2 最终签收与合入 `main` 前的 CI / 双引擎验证清单

---

## 一、关于 `paymux` 收费模式与收款渠道的架构说明

### 1. 是否参考 New API 的收费机制？

- **核心计费与商业模型并非照搬 New API，而是完全独立重设计：**
  - New API 侧重“余额充值 × 固定换算倍率成额度 + 兑换码 + 渠道回调”。
  - RelayMux 主仓库（`internal/ledger`、`pricing`、`subscription`、`payment`）实现了精确 `int64` 微单位账本（`1 credit = 1 USD/CNY = 1,000,000 micro`）、**权限层（`access_tiers`）与商业套餐（`subscription_plans`）物理隔离**、锚定 5h/7d 双窗口限额、显式钱包超额兜底、欠费（`user_debts`）优先自动抵扣、以及多币种成本毛利倒挂保护。
  - **与 New API 相关的部分仅限 M2-3 上游定价同步（`internal/pricingsync` 按公开文档解析 `/api/pricing`）**，与 `paymux` 收款无关；且严格遵守 Clean-Room 版权红线，零复制任何 GPL/AGPL 代码。
- **`paymux` 的定位是纯外部支付通道与托管收银台**：
  - `paymux` **不知道**模型定价、积分倍率、用户权限或订阅窗口；它只接收 `relaymux` 的签名结账请求（金额、币种、订单号、商品标题、回跳地址），完成第三方支付渠道收款，再通过签名 Webhook 通知 `relaymux` 入账或发套餐。
  - 这样做的核心价值：商户私钥、支付 SDK、渠道合规和风控逻辑 100% 隔离在私库 `paymux`，保持主仓库开源/白标干净可控。

### 2. 收款渠道设计（参考生态习惯 + 商业出海）

渠道覆盖业界主流收款方式（包含 New API 站长常用生态与海外商业收款），按统一 `ChannelAdapter` 接口解耦：

| 渠道 | 适用主体 / 场景 | 支持币种 | 建议落地节奏 | 说明 |
| :--- | :--- | :---: | :---: | :--- |
| **Sandbox / Mock 通道** | 本地开发、CI 联调、演示环境 | CNY / USD | **V1 必做**（仅测试模式开启） | 一键模拟支付成功/失败/金额篡改/重复回调，端到端验收 `relaymux <-> paymux` 闭环 |
| **Stripe Checkout** | 海外公司 / 个人出海（信用卡、Apple Pay、Alipay/WeChat via Stripe） | USD / CNY | **V1 优先** | 官方 REST API + Webhook 验签，文档规范、接入最稳、天然支持国际收款 |
| **易支付（Epay 兼容协议）** | 国内中小站长 / 聚合支付常见方案（与 New API 生态习惯一致） | CNY | **V1 优先** | 标准表单跳转 + MD5/RSA 异步回调验签，国内落地门槛最低 |
| **支付宝官方（当面付 / 电脑网站支付）** | 国内企业直连商户 | CNY | **V1 可选 / V1.1** | RSA2 签名直连，无中间聚合手续费 |
| **微信支付官方（Native 扫码 / H5）** | 国内企业直连商户 | CNY | **V1.1** | APIv3 证书与 AEAD_AES_256_GCM 回调解密 |
| **加密货币（USDT TRC20/ERC20 / NOWPayments / Coinbase）** | 跨境无卡用户 | USD (USDT/USDC) | **V1.1 / V2** | 需处理链上确认数、汇率滑点与过期超时 |

> **建议 V1 务实组合**：`Sandbox`（仅测试开关） + **`Stripe Checkout`** + **`易支付 Epay`**（或按你的主体资质把易支付替换为**支付宝官方当面付**）。渠道抽象做好后，V1.1 增量加微信官方/加密货币无需改动 `relaymux` 一行代码。

---

## 二、`paymux` V1 具体开发清单（独立私库 `D:\AgyRepo\RelayMux\paymux`）

### 2.1 与 `relaymux` 既定线协议（已在 `internal/payment/service.go` 锁定）

1. **创建收银台（`relaymux` → `paymux`）**
   - `POST /v1/checkouts`
   - 请求头：`X-Paymux-Timestamp: <unix_sec>`、`X-Paymux-Signature: v1=<hex(HMAC-SHA256(secret, ts + "." + raw_body))>`
   - 请求体：`{"order_id","amount_micro","currency","subject","return_url"}`
   - 响应体（`200/201`）：`{"checkout_url","provider_ref"}`
2. **异步支付通知（`paymux` → `relaymux`）**
   - `POST {RELAYMUX_WEBHOOK_URL}`（即 `/api/v1/payments/paymux/webhook`）
   - 请求头：`X-Paymux-Event-Id`、`X-Paymux-Timestamp`、`X-Paymux-Signature`（同上 HMAC 算法）
   - 请求体：`{"event_id","order_id","status":"paid|failed|expired","amount_micro","currency","provider_ref","paid_at"}`

### 2.2 `paymux` V1 核心模块拆分

1. **骨架与持久化（Go `CGO_ENABLED=0` 单二进制 + SQLite/PostgreSQL）**
   - `orders` 表：`id`（`provider_ref`）、`merchant_order_id`（对应 `relaymux.order_id`，唯一索引实现下单幂等）、`amount_micro`（`int64`）、`currency`、`subject`、`return_url`、`channel`、`channel_trade_no`、`status`（`pending`/`paid`/`failed`/`expired`/`refunded`）、`expires_at`、`paid_at`
   - `webhook_deliveries` 表：`event_id`（主键，固定 UUID，确保重试时 `event_id` 不变！）、`order_id`、`payload_json`、`attempts`、`next_retry_at`、`status`（`pending`/`delivered`/`dead`）、`last_http_status`、`last_error`
   - `channel_configs` 表：各支付渠道商户密钥（AES-GCM 加密存储）与启用状态
2. **入站签名与下单接口**
   - 常量时间验签 + `±300s` 时间窗校验（与 `relaymux` 双向对称）
   - `order_id` 幂等：同一 `order_id` 在相同金额/币种下重复请求返回已有未过期 `checkout_url`；金额/币种冲突返回 `409`
   - 金额换算守卫：`amount_micro` 精确转渠道分/厘单位（检查不能有无法表示的子分余数，禁止 `float64` 精度损失）
3. **托管收银台页面（SSR / 轻量 HTML）**
   - `GET /checkout/{provider_ref}`：展示白标订单标题、金额、币种、倒计时，以及当前币种可用的支付渠道选择（支持多渠道并存时由用户二选一，单渠道时可直接拉起二维码/跳转）
   - `GET /checkout/{provider_ref}/status`：前端轮询支付状态，完成后自动跳转 `return_url`
4. **渠道适配层（`internal/channel/`）**
   - 统一接口：`CreatePayment(order) -> RedirectURL / QRCode`、`VerifyCallback(http.Request) -> VerifiedPayment`、`QueryOrder(order) -> Status`
   - V1 实现：`sandbox`（受环境变量严格隔离，生产默认禁用）+ `stripe` + `epay`（可选 `alipay`）
   - **安全铁律**：收到渠道回调时必须校验签名 **且** 核对实付金额与币种与本地订单完全一致，否则拒单并告警，绝不下发 `paid` 事件
5. **高可靠 Webhook 投递器（Outbox + 退避重试）**
   - 订单 CAS `pending -> paid` 与插入 `webhook_deliveries` 在同一数据库事务提交
   - 后台 Worker 指数退避重试（如 `1s, 5s, 30s, 2m, 10m, 30m, 1h`，最多 10 次），收到 `relaymux` HTTP `200` 标记 `delivered`；支持人工触发补发（手动对账）
6. **对账与超时关单 Worker**
   - 定期扫描超过 `30m` 仍为 `pending` 的订单：先向渠道主动查单（防漏回调），确认未支付则置为 `expired` 并通知 `relaymux`
7. **测试与双仓联调验收**
   - `paymux` 单测：HMAC 验签、金额精确分换算、渠道回调伪造/篡改拦截、Webhook 重试幂等
   - **双进程真联调测试**：同时拉起编译好的 `relaymux` 与 `paymux` 二进制，走完「Portal 下单 → `paymux` 创建收银台 → 模拟渠道回调 → `paymux` 投递签名 Webhook → `relaymux` 钱包入账/欠费抵扣/授予套餐 → 重放 Webhook 确认 200 无双倍入账」

---

## 三、Admin 控制台功能补齐清单（主仓库 `web/src/apps/admin/`）

对比后端已实现的全部 `/api/v1/admin/*` 接口与当前前端界面，梳理出以下 **7 项可补齐能力**（均保持 `<= 600 LOC`/文件、三层语义 Token、`@/components/ui` 白名单与 i18n 双语一致）：

| 编号 | 所属页面 | 对应后端已就绪 API | 当前状态 | 需补齐的前端功能 |
| :---: | :--- | :--- | :--- | :--- |
| **A1** | **模型与路由**<br>`ModelsRoutesView.tsx` + 拆分抽屉/弹窗 | `POST /api/v1/admin/models/{id}/simulate`<br>`PUT /api/v1/admin/routes/{id}`<br>`DELETE /api/v1/admin/models/{id}` | 仅支持创建/编辑基础模型、挂载/删路由、探活 | 1. **价格与毛利模拟器面板**：输入模拟用量（输入/输出/缓存读写/调用次数 + 请求规格 `options`）及可选试算成本，实时展示零售报价、采购成本、毛利额、毛利率与 Margin Guard 结果<br>2. **编辑已有路由**：修改优先级、权重、区域、`cost_spec_json`、`allow_lossy_failover`、启停状态（自动携带 `cost_revision`）<br>3. **删除模型**（带确认）及模型高级字段（`access_mode` 白名单模式、`routing_strategy`、`sticky_enabled`、缓存单价、`items` 分级价目 JSON、`visible_in_storefront`、启停） |
| **A2** | **供应商与成本**<br>`ProvidersView.tsx` + 新增 `ProxiesSection.tsx` | `GET/POST/PUT/DELETE /api/v1/admin/proxies`<br>`PUT /api/v1/admin/providers/{id}`<br>`POST /api/v1/admin/providers/{id}/reset-circuit` | 仅支持新建/删供应商、探活、基础同步 | 1. **独立出站代理池管理（Egress Proxies）**：HTTP/HTTPS/SOCKS5h 代理 CRUD（密码留空保留、启停）<br>2. **编辑 Provider**：支持修改密钥、超时、并发上限、自定义请求头、切换 `egress_mode`（`direct`/`proxy_required`）并绑定代理池、配置完整 `pricing_sync_json` 合同参数（`pricing_url`、`ratio_config_url`、`base_unit_micro`、`discount_ppm`、`fixed_rate_ppm`、`locked_routes`）<br>3. **一键重置熔断**按钮（调用 `reset-circuit`） |
| **A3** | **套餐与用户**<br>`PlansUsersView.tsx` + 拆分 `TiersSection.tsx` | `PUT /api/v1/admin/plans/{id}`<br>`POST /api/v1/admin/users`<br>`GET/POST/PUT /api/v1/admin/tiers`<br>`PUT /api/v1/admin/users/{id}/tier` | 仅支持创建套餐、生成/吊销兑换码、用户调账与授予套餐 | 1. **编辑订阅套餐（发布新版本 `revision+1`）**：改价、改 5h/7d 限额、改 `model_scope`、上下架开关<br>2. **创建用户表单**：支持管理员新建普通用户或管理员并设置初始余额<br>3. **访问层级（`access_tiers`）管理**：明确与订阅套餐分区展示，支持创建/编辑 Tier（允许模型列表、RPM、并发、异步上限）及给指定用户设置 Tier 覆盖与 `bypass_rate_limits` |
| **A4** | **密钥管控**<br>（放在套餐与用户页子 Tab） | `GET/POST/DELETE /api/v1/admin/keys` | 前端未接入 | 管理员按用户筛选查看全站 API Key（前缀、限流、预算消耗/上限、状态）、替用户签发带 `budget_micro` 上限的 Key、强制吊销异常 Key |
| **A5** | **白标品牌设置**<br>`SettingsBrandView.tsx` | `GET/PUT /api/v1/admin/brands` | 仅支持编辑 4 个基础文本字段 | 支持多域名 `Host` 列表切换/新增、编辑暗/亮主题强调色（`accentDark`/`accentLight`）、默认主题（`dark`/`light`）、`faviconUrl`、`apiBaseUrl` 及商业白标授权状态预览 |
| **A6** | **i18n 与交互抛光** | — | 英文为主、部分按钮文案硬编码 | 把新增表单标签统一纳入 `web/src/apps/admin/i18n.ts`（`en` / `zh-CN` 100% 键对齐），并通过 `check:loc` / `lint` / `check:whitelabel` / `check:i18n` |
| **A7** | **Playwright 覆盖扩展** | — | 已覆盖 4 个旗舰视图主流程 | 补充测试 Admin 价格模拟器、代理池 CRUD、套餐更新版本与访问层级设置，保证 Desktop/Mobile 均无水平溢出和控制台报错 |

---

## 四、M2 最终签收与合入 `main` 门禁清单

全部完成后，按以下顺序逐项确认即可正式将 `docs/ROADMAP.md` 中 M2 标记为 `[x]`：

1. **`relaymux` 主仓验证**：
   - `gofmt -l .`、`GOOS=linux/windows CGO_ENABLED=0 go vet ./...`
   - GitHub Actions Linux CI：`CGO_ENABLED=1 go test -race ./...` + **PostgreSQL 真库迁移与全量账务/并发测试**
   - `cd web && pnpm run typecheck && pnpm run lint && pnpm run test:eslint-rules && pnpm run check:loc && pnpm run build && pnpm run check:whitelabel && pnpm run check:i18n && pnpm run test:e2e`
2. **`paymux` V1 私库验证**：
   - `paymux` 自身单元测试 + 竞态测试通过
   - `relaymux` + `paymux` 双二进制实测：钱包充值（含欠费自动抵扣）、套餐购买、签名伪造拦截、金额/币种不符拦截、Webhook 重放幂等
3. **人工审查与合并**：
   - 按 `.github/CODEOWNERS` 完成人工 Review → 合并 `work/m2-commerce` 到 `main` → 更新 `docs/ROADMAP.md` 记录合并 Commit 并关闭 M2。
