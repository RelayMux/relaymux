# M18 开发与验收清单

基线 `c7c623d`。验收口径以[实施与验收附录第 8 节](m18-usd-pricing-implementation.md#8-分阶段交付与通过标准)为准。非生产阶段验收 **8/8**，最终统一验收通过。

| 阶段 | 开发与验收 | 当前证据 |
| --- | --- | --- |
| Phase 0 | 核对原有改动、规则和分批提交范围 | `c7c623d`，21 个未提交文件，`git diff --check` 通过，`git ls-files -u` 无结果 |
| 基线回归 | 通过 | 在 `7bce9c4` 上补齐 CNY 旧报价和历史接口测试。本位币锁、支付直接入账和 M17 双库及浏览器回归通过 |
| M18-A | 通过 | 双库验证采购与零售独立发布、锁版、重发旧版、官方涨价暂停及恢复分发、排期生效复核。已实抓一手来源和发现流，并验证断网、去重、错位单位、错误别名、删除与冲突 |
| M18-B | 通过 | 模型报价方案版本、供应商合同和路由倍率、逐行结算、预扣与采购快照、全量历史回放及毛利复核通过。已在隔离账库测试方案生效路径。生产启用需独立审批 |
| M18-C1 | 通过 | 双库核对原币、兼容投影、跨代次拒写、过期汇率、套餐收入、充值抵债和共享月费。桌面与移动验证显示切换、原币下单和余额稳定 |
| M18-C2 | 通过 | 渠道币种和最小单位、用户确认锁价、独立收件及幂等结算通过。双库核对旧订单、部分已兑批次、套餐码和排队订阅。D1 接入原子切换 |
| M18-D1 | 通过 | 双库原子切换、冻结复核、逐户分科目凭证、旧权益映射、并发旧写入与恢复边界通过。整场非生产工具演练进入 D2 |
| M18-D2 | 非生产通过 | 两库各 1,000 户，逐户对账、备份恢复、回调重放、崩溃重跑和放行通过。生产切账独立审批 |
| M18-D3 | 非生产通过 | 双库按试点、核对、批量、暂停和恢复顺序验证，真实请求沿用快照。生产倍率独立审批 |
| M18-E | 通过 | 双库验证真实请求和异步终态、分组指标、阈值、时间格、维护、白标、并发去重与离线降级。默认收费探测为零 |

## 附录第 8 节逐项复核

在 `34e6f13` 上复跑 41 个顶层用例，包含 SQLite 和 PostgreSQL 16 子测试，均通过，无跳过。各阶段的业务证据见下表及后续验证记录。D2 和 D3 的审批、账单及观测窗口均使用隔离演练数据。

| 项目 | 非生产验收证据 |
| --- | --- |
| 基线 | `TestM18CNYQuoteAndLegacyUsageBaseline` 验证原报价和历史接口。M17 升级与新装、路由遮蔽、故障转移、会话与白标隔离通过 |
| A | `TestLivePriceReferenceSources` 实抓 OpenAI 177 条、LiteLLM 15,366 条。同步、存储与发布测试覆盖去重、错误单位及别名、断网、删除、冲突、独立版本和锁版。联动路由涨价暂停，采购复核发布后恢复。手工价继续有效，候选与降价未改零售 |
| B | `TestM18PricePlanVersionedSettlementAndReplay` 与报价、合同、图片结算测试覆盖两种 0.5×、继承与覆盖、包月、自定义、上下文分界及 1 Token。真实请求回放前后流水数一致 |
| C1 | `TestM18LedgerCurrencyCompatibility`、`TestPaymentReportCurrenciesParity` 和 `TestM18SharedMonthlyContracts` 核对旧读、跨代次拒写、过期汇率、套餐收入 $20、还债净入 $8、月费去重及历史不漂移。桌面和移动切换显示币种后钱包与下单仍用原币 |
| C2 | `TestM18CheckoutConfirmation`、`TestInboxDelayedSettlementAndCommitReplay` 和 `TestM18LegacyEntitlementParity` 覆盖停写 15 分钟、超时、重复事件与不同事件号、收件失败、提交后重放、错币、过期、旧兑换码及订阅排队。有效的 ¥72 订单仅兑现一次 $10 |
| D1 | `TestM18PreflightBoundaries`、`TestLedgerPreflightParity` 与 `TestM18AtomicLedgerCutover` 验证空站、已有 USD、未知币种、混币、极小额、溢出、部分已兑、并发旧写入、流式及异步排空、崩溃重跑和冻结期只读。首笔 USD 前验证冻结备份恢复，首笔后验证原凭证冲正和幂等重放 |
| E | `TestM18StatusRequestOutcomes`、`TestStatusTimelineParity`、`TestM18StatusConcurrentChecks` 与独立监听器验证 56 格、跨格、2 次异常和 3 次恢复、缺测、无样本、无路由、断流、故障转移、异步终态、90 天历史、维护、多副本、白标与离线过期提示。收费探测 0 次。撤下模型后平台与其他模型历史保留 |
| D2 | [SQLite](m18-evidence/d2-sqlite.json) 和 [PostgreSQL](m18-evidence/d2-postgres.json) 各 1,000 户，公告、冻结摘要、演练审批和核验报告齐备。复算两份报告的 5 类科目等式、2,000 条凭证和流水计数、回调及期末余额。未决预扣、重复凭证、漏单、旧代次写入及未解释差额均为零 |
| D3 | `TestM18RolloutRehearsal` 逐笔核对新旧请求快照和故障转移单次扣费。模拟账单 1,261 微美元比预估多 61 微美元，其中税费 60、取整 1。批量发布出现 200 微美元未解释差额时拒绝扩展，恢复上一版 USD 报价 |

## 分阶段验证记录

- M18-D3：`TestM18PricePlanVersionedSettlementAndReplay` 在 SQLite 和 PostgreSQL 16 通过发布接口启用隔离库的零售 0.1×、路由 0.5×，采购 4,446 微美元，零售 16,000 微美元，核对后回退到 12,000 微美元。
- M18-D3：`TestM18RolloutRehearsal` 双库执行单模型试点和双模型发布，观察窗口使用演练数据。试点前在途请求扣 12,000，试点后扣 24,000，故障转移只结算一次，公开目录仅提供最终零售价。模拟账单 1,261 = 预估 1,200 + 税费 60 + 取整 1。试点未核对及批量摘要不符时拒绝发布。批量每笔 36,000，出现未解释采购差额 200 后暂停扩展并恢复 12,000，试点仍为 24,000。8 笔共扣 168,000 微美元。定向测试、白标、M17、架构与迁移检查通过。

- M18-D2：各 1,000 个合成账户。SQLite 切换事务 101 ms，日志 1,590,320 字节，备份 1,253,376 字节，恢复 8 ms，停写 278 ms。PostgreSQL 16 切换事务 2,734 ms，日志 5,058,192 字节，备份 213,994 字节，恢复 854 ms，停写 6,998 ms。数据为本机演练测量。报告见 [SQLite](m18-evidence/d2-sqlite.json) 和 [PostgreSQL](m18-evidence/d2-postgres.json)。
- M18-D2：每库 2,000 条逐户科目明细、2,000 笔结转及期初流水，无未决预扣。余额微单位等式为 72,000,403,500 × 1,000,000 = 10,000,056,528 × 7,200,000 − 3,501,600,000。旧价 96,000 微元与新价 13,334 微美元的两行回放差额为 4,800,000 / 7,200,000 微美元。中断后清单摘要一致，恢复副本的 CNY 余额 71,904,000 微元经重放变为 143,904,000 微元。独立收件库积压 1 笔，USD 放行后只处理 1 次，兑换码一次性核销，最终余额 29,986,667 微美元。临时容器已清理。

- M18-E：`TestM18StatusRequestOutcomes` 在双库以回环服务验证无路由、故障转移、断流、正常流、异步失败、取消和完成。共 6 个有效最终样本，取消排除。异步完成 800 ms。另一站点无样本，撤销公开后模型立即消失。状态检查前后上游请求数相同。
- M18-E：`TestM18StatusReplayThresholds` 用非生产样本回放校准 m18-v1，5 分钟内 9 笔为灰，10 笔生效，失败率 10% 降级，全失败中断。前 24 小时基线至少 30 笔，首 Token P50 达到基线 2 倍降级。速度用首末有效增量间隔和已确认输出量，缺失时隐藏。`TestM18StatusGroupReaggregation` 以 10 个 500 ms 和 100 个 100 ms 样本算出分组 P50 为 100 ms，单模型失效时组为部分受影响。
- M18-E：`TestStatusTimelineParity` 与 `TestM18StatusConcurrentChecks` 双库验证 56 格 UTC 边界、跨格事件、连续 2 异常和 3 恢复、漏检与无样本、90 天边界及维护到期。8 并发每分钟仅写一次，6 分钟共 2 个异常点。`TestM18StatusFallbackWithStoppedOrigin` 验证源站停止后独立监听器返回过期快照。Playwright 状态页 6 项通过，含深浅色、移动端、键盘、触摸、悬停与事件定位。白标、类型、lint、i18n、构建、架构及迁移检查通过。

- M18-D1：`TestM18AtomicLedgerCutover` 在 SQLite、PostgreSQL 16 分别执行 CNY→USD 事务。流式预扣、活动异步任务及待结算记录阻止冻结。事务内中断回滚后清单摘要一致，成功批次重跑返回原报告，改率拒绝。第二连接旧写入和复验期直写被拒绝。订阅与 Key 查询未改变复验摘要，错误复核人无法放行。
- M18-D1：双库按 7.20 将 ¥720.000001 换为 $100.000001，余差 −6,200,000。¥14.400001 欠款换为 $2，余差 1,000,000。Key 已用 $7.50，两个套餐窗口各余 $2.50。正剩余额不足 1 微美元的 Key 须明确批准，迁后仍为有限额 0。最小预扣 139 微美元，双行实扣 13,334 微美元。旧 ¥72 订单与兑换码各兑现 $10。
- M18-D1：`TestM18PreflightBoundaries` 与 `TestLedgerPreflightParity` 双库覆盖空站、原生 USD、未知币种、混币、溢出及原账保护。切换后复验中允许核对指定冻结备份，SQLite 另开备份复算源摘要。PostgreSQL 恢复点见下方实库证据。放行后拒绝旧库恢复，首笔 USD 回调后通过原流水幂等冲正测试调账 123 微美元，重复冲正不再入账。双库定向回归、M17、架构、行数及迁移检查通过。

- M18-C2：`TestM18CheckoutConfirmation` 校验 49 小时失效 FX、渠道最小单位、跨用户确认、重复确认和过期报价。¥72.01 按 7.20 向下取整为 10,001,388 微美元，更新市场报价至 7.10 后仍按确认值到账。10,000,001 微美元套餐按 7.10 和分级收款单位锁定实付 ¥71.01。渠道配置为空时保留原生账本的同币旧下单入口。
- M18-C2：`TestInboxDelayedSettlementAndCommitReplay` 先创建 CNY 订单并冻结账库，独立 SQLite 收件库接收通知，模拟时钟推进 15 分钟。停写期间结算数为零，恢复后在隔离库预置 USD 代次及订单映射。提交后丢失消费确认，重放及另一事件号只兑付一次 $10，净入 $8。6 分钟超时签名拒绝，关闭收件库后写入失败，错币和过期支付进入核对。
- M18-C2：`TestM18LegacyEntitlementParity` 在 SQLite、PostgreSQL 16 预置目标代次并调用旧权益映射。已用码和重复兑换拒绝，未用 ¥72 余额码到账 $10，1 微元码向上取整为 1 微美元。旧套餐码和待付套餐使用映射版本，后者排队。源订单和批次仍为 ¥72。实际原子切账由 D1 核验。
- M18-C2：`pnpm exec playwright test m13-storefront-plans-toggle.spec.ts -g "live plans"` 桌面和移动共 2 项通过。确认前回环渠道无新单，确认后发送原币 12.34，两个订单分别可查。Go 支付、白标、架构、文件行数、双库迁移与前端类型、lint、i18n、构建通过。

- M18-C1：SQLite 与 PostgreSQL 16 的 `TestPaymentReportCurrenciesParity` 核对 ¥72 和 $10 两笔套餐收入为 $20。另笔 ¥72 充值到账 $10，偿还 $2，钱包净增 $8。重复提交后各项保持一致，管理看板收入仍为 $20。
- M18-C1：`TestM18SharedMonthlyContracts` 在双库验证两路由共享 ¥72 月费仅计 $10，汇率 7.20 更新至 7.10 后原金额保持。冲突金额被拒绝，停用第二条路由后首条改为 ¥142，删除后两期合计 $30。固定月费按 30 天预付期起点计入，保留合同版本和当期汇率。缺少历史快照的路由列入待核对。
- M18-C1：`TestM18LedgerCurrencyCompatibility` 追加管理和用户用量及财务报表复核。两笔各 10,000 微单位的消费按 CNY 和 USD 分列，当前账本汇总为 10,000 微美元。`TestM18ExpiredFXOnlyBlocksNewDynamicPurchases` 拒绝 49 小时的动态汇率，固定汇率和同币采购通过。
- M18-C1：`pnpm exec playwright test m13-storefront-plans-toggle.spec.ts` 桌面和移动端共 6 项通过。浏览器注入过期显示报价，切换后输入 12 与钱包余额保持，回环支付适配器收到原币 12,000,000 微单位。类型、lint、i18n、构建、Go 定向回归、架构、行数及双库迁移检查通过。

- `go test ./internal/pricingsync ./internal/store ./internal/api ./internal/archtest ./migrations` 通过。
- `go test -count=1 -v ./internal/store -run TestPriceReferenceStorageParity` 的 SQLite、真实 PostgreSQL 16 子测试均通过。
- `RELAYMUX_TEST_LIVE_PRICE_REFERENCES=1 go test -v -count=1 -timeout 90s ./internal/pricingsync -run '^TestLivePriceReferenceSources$'` 通过。实抓 OpenAI 177 条规范化记录及 LiteLLM 15,366 条发现记录。
- `go test -v -count=1 -timeout 60s ./internal/store -run TestReferencePublicationParity` 在 SQLite 和 PostgreSQL 16 均通过。
- `go test -count=1 -timeout 90s ./internal/pricing` 通过，包括 4,446 微美元采购成本、16,000 微美元售价、1 Token 舍入及上下文临界两侧。30 分钟写入规格在缺少计量时拒绝编译报价。

## 非生产工具

- `go run ./cmd/server ledger-rehearsal -db-driver sqlite -users 1000` 在临时目录自建账库。`-db-driver postgres` 启动独立的本地 PostgreSQL 16 容器。工具仅生成测试账户，无外接账库参数。报告包含通知、演练审批、冻结摘要、备份摘要、逐科目核对结果和切换计时。

- `ledger-preflight -db-driver sqlite -rate-ppm 7200000 -rate-source "fixture"` 从 `RELAYMUX_PREFLIGHT_DSN` 读取脱敏副本。PostgreSQL 使用 `-db-driver postgres`。工具以只读连接运行，输出分类、计数、精确尾差和清单摘要。报告用途为清点，尚无生产执行入口。
- `ledger-retail-preview -rate-ppm 7200000` 从标准输入读取模型 JSON，输出保价折算的两份报价和最小预扣，供离线回放。默认没有汇率。
- `payment-inbox -addr 127.0.0.1:8081` 独立运行回调接收。收件端与结算端共享专用 `RELAYMUX_PAYMENT_INBOX_FILE`，并使用分别配置的 `RELAYMUX_PAYMENT_INBOX_WEBHOOK_SECRET` 和 `RELAYMUX_PAYMENT_INBOX_RECEIPT_SECRET`。保持专用收件库独立于账库备份和恢复。
- 设置 `RELAYMUX_STATUS_CACHE_DIR` 后，网关写出脱敏状态快照。`status-fallback -addr 127.0.0.1:8082 -site default` 独立读取对应站点的快照。

## 最终统一验收

业务和后端源码为 `34e6f13`。最终浏览器回归使用 `3bb0227`，该提交只调整 M11 测试等待条件。以下检查于 2026-12-24 完成。

- [x] 附录第 8 节逐项复核通过。价格源实抓、双库业务测试、支付回放、迁移及恢复、倍率试点和状态页均有独立证据。
- [x] `CGO_ENABLED=0 go test -count=1 -timeout 10m ./...` 在 Windows 使用 SQLite、本地 PostgreSQL 16 和真实价格源通过 26 个测试包。双库迁移、依赖和生产文件行数检查通过。规范换行源码 `gofmt -l .` 无输出，Windows 和 Linux amd64 的 `go vet ./...` 均通过。
- [x] Linux 非 root 容器执行 `CGO_ENABLED=1 go test -p 3 -race -count=1 -timeout 20m ./...`，26 个测试包全部通过，未报告竞态。临时数据库、容器和卷已清理。
- [x] `pnpm run typecheck`、`lint`、`test:eslint-rules`、`check:loc`、`build`、`check:whitelabel` 和 `check:i18n` 通过。调整 M11 等待条件后再次执行类型检查及 lint。
- [x] `CI=1 RELAYMUX_TEST_LIVE_PRICE_REFERENCES=1 pnpm exec playwright test` 完成 Chromium 桌面 57 项和移动 57 项，全部一次通过，零跳过、零重试。覆盖零售品类、套餐、充值、对账、重试、价格发布、状态页键盘和触摸操作、事件定位及 M17 隔离。
- [x] 复验保留了 M16 的移动端检查。M13 页脚文案按实际状态接口核对，M11 等待版本接口后再检查菜单。M10 本地端口冲突在更换测试端口后复跑通过。模型撤回以后，平台时间线及其他公开模型历史仍可读取。

## 工程门槛

- [x] v1 报价、本位币锁定、原支付入账、无币种历史读取回归。
- [x] Go 格式与架构、LOC 检查，Windows/Linux vet，全量测试，Linux race。全量竞态在最终后端源码快照通过。
- [x] SQLite 和真实 PostgreSQL 16 回归及故障演练。原子切账、首笔 USD 前备份恢复及首笔后幂等冲正均通过。
- [x] 前端类型、lint、ESLint 规则、LOC、构建、白标、国际化。ESLint 规则 43 项，前端最大文件 573/600 行。
- [x] Chromium 桌面及移动端工程回归。附录第 8 节各阶段的完整业务流程验收见阶段表。

## 历史验证记录

- M18-C1 阶段进度：`TestM18LedgerCurrencyCompatibility` 在 SQLite 和 PostgreSQL 16 的预置双代次账库通过。旧 CNY 请求 10,000 微元保留原值，新 USD 请求 10,000 微美元按 7.20 投影为 72,000 微元 CNY，嵌套明细一并投影。市场 7.10 报价已过期，兼容读仍按迁移率。新版用量和流水保留逐笔币种及代次。无代次、旧代次和错误币种的调账均返回 409，正确代次只入账一次。实际迁移流程另在 D1 验证。
- M18-B：`TestM18PricePlanVersionedSettlementAndReplay` 在 SQLite 和 PostgreSQL 16 通过。回环请求实测 10,000 输入、2,000 输出，继承 0.8× 成本 7,112 微美元，路由覆盖为 0.5× 后成本 4,446 微美元，合同原币 32,000 微元 CNY。0.5× 直付成本 80,000 微美元，触发亏损保护。真实用量回放匹配 1 笔，试算前后流水数相同。保存方案后重复提交旧版本返回 409。隔离数据库显式关联方案后，v1 和 v2 两笔结算分别为 12,000 和 16,000 微美元，脱离价格库重放预扣及采购快照均一致。
- M18-B：`TestReferenceQuoteReplayAndRounding` 验证 0 和 1 Token，单 Token 两边取整均为 1 微美元，0% 实际毛利触发正底线保护。`TestReferenceBookWholeContextAndUnsupportedRetention` 验证含缓存的 272,000 和 272,001 边界。`TestReferenceCustomAndMonthlyContracts` 验证原币自定义、月费单列及倍率互斥。`TestM14OpenAIImageTierAndTokenSettlement` 验证两笔不同规格的真实图片请求，回放零售 2,400、采购 138 微美元。异步任务、供应商尝试和预扣同事务提交。未完整记录计量维度的旧请求在回放中单列。
- M18-B：`pnpm exec playwright test m18-price-plan.spec.ts` 在 Chromium 桌面和移动端深浅色共 4 项通过，覆盖供应商合同、固定 USD 零售、试算、方案持久化和现价复核。类型、lint、i18n、构建、Go 定向回归、架构、行数和双库迁移序号通过。
- 基线回归：`TestM18CNYQuoteAndLegacyUsageBaseline` 验证 3 微元扣费、保存在预扣记录的 v1 报价、旧记录的 72,000 微元和 `/v1/usage` 原数字字段。`TestCommerceUpgrade` 在 SQLite 与 PostgreSQL 16 均拒绝普通设置换币。`TestOrdersWebhookReplayMismatchAndDebtRepay` 验证 CNY 旧支付直接入账、重复通知及先抵欠款。M17 Go 回归矩阵和 `playwright test m17-session.spec.ts` 的桌面、移动及深浅色共 4 项通过。
- M18-A：`TestLivePriceReferenceSources` 重新实抓 OpenAI 标准价 177 条及 LiteLLM 发现流 15,366 条。`TestReferenceRefreshKeepsCandidateAndCustomerPrices` 验证断网保留候选、去重和涨价触发一次风险评估。`TestOpenAIStandardReferenceDimensions` 拒绝错位列与计量单位，`TestReferencePublicationParity` 在双库拒绝错误别名并验证独立绑定、排期校验、锁版及重发旧版。
- M18-A：`TestM18OfficialIncreaseRequiresMatchingProcurementPublication` 在 SQLite 与 PostgreSQL 16 发出真实回环推理请求。验证未核实与未生效时可分发、第三方冲突仅进入审核、核实涨价后已明确订阅联动的路由停止分发、手工锁定路由可继续用、旧成本不能记新单、毛利变化拒绝排期、独立采购发布后恢复、删项及降价保留现价。恢复前后用户均扣 3 微元 CNY，采购成本分别记 1 与 2 微元 CNY，既有快照未重算。
- M18-A：`RELAYMUX_TEST_LIVE_PRICE_REFERENCES=1 pnpm exec playwright test m18-reference-prices.spec.ts` 在 Chromium 桌面与移动通过 6 项，覆盖深浅色审核、实抓与独立零售绑定。前端类型、lint、i18n 及构建通过。双库迁移序号、Go 架构与文件行数检查通过。
- `go test -count=1 -timeout 5m ./...`、Windows/Linux amd64 `CGO_ENABLED=0 go vet ./...`、规范换行源码的 `gofmt -l .` 在 `0779dc7` 通过。
- Linux 非 root 容器 `CGO_ENABLED=1 go test -p 3 -race -count=1 -timeout 20m ./...` 在 `a811dbb` 通过。对 `0779dc7` 的 `./cmd/server ./internal/store ./internal/payment` 追加 Linux 竞态复验通过。
- SQLite 与本地 PostgreSQL 16 在 `0779dc7` 运行 `go test -count=1 -timeout 5m ./internal/store/... ./internal/ops/... ./internal/media/... ./internal/multimodal/...` 通过。两笔原币实收分别为 ¥72 和 $10，套餐收入合计 $20，后缴费的套餐按上一份权益的到期时间排队。
- 独立收件测试覆盖验签、超时拒绝、收件存储故障、重启、同事件内容冲突、同订单不同事件号、15 分钟延迟、账库提交后重放、错币、过期。锁定到账 $10，先抵 $2 欠款，余额净增 $8。
- SQLite 备份通过实际 `VACUUM INTO` 创建并另行打开复验。PostgreSQL 16 使用实际 `pg_dump -Fc` 和 `pg_restore --single-transaction --exit-on-error` 恢复到独立测试数据库，保留冻结状态、代次 1、72,000,000 CNY 微单位余额和原账，直接写入仍被拒绝。
- 离线保价试算固定 7.20 汇率，¥0.096 的两行消费折成 $0.013334。USD 报价保持精确比例，只有逐行结算时才取整。
- `go test -count=1 -timeout 45s -v ./cmd/server -run '^TestM18'` 验证状态快照在网关停止后可由独立 HTTP 监听器返回且标记过期。独立支付收件监听器在账库未启动时接受已验签通知，重启后可识别同一事件。
- `RELAYMUX_TEST_LIVE_PRICE_REFERENCES=1 pnpm exec playwright test` 在 `0779dc7` 完成 107 项通过、1 项跳过、0 失败。跳过项为既有的 M16 移动端测试。M17 隔离回归、M18 实抓审核及零售绑定、状态页键盘和触摸交互均通过桌面和移动端检查。

## Git 记录

- `f4a9fd0` 保留 Phase 0 核对的 21 个原有文件及清单。
- `d45739d` 精确基准价绑定、独立发布和报价快照试算。
- `047fc96` 合同草稿、独立收件、币种报表、财务维护、只读工具及状态历史。
- `a811dbb` 排队权益、保价回放及冻结备份复验。
- `d13afde` 独立收件及状态降级的真实 HTTP 监听测试。
- `0779dc7` 锁价代次及等值金额检查，浏览器验收数据隔离。
- `84e9640` CNY 与 M17 基线。
- `f6ebf89` A 采购变价保护与独立发布。
- `1f409ef` B 报价方案及快照回放。
- `84f948f`、`80fd9f5` C1 账本代次、币种报表及月费。
- `1d18d73` C2 支付确认与旧权益。
- `f602050` D1 冻结、原子切账和复验。
- `e406c04` E 请求监测与状态时间线。
- `5f1e92f` D2 双库迁移与恢复演练。
- `ff06c73` D3 试点、批量对账及报价恢复。
- `34e6f13` 目录撤回时保留平台历史，核对实时页脚状态，补齐移动端及首次安装后的版本检查。
- `3bb0227` M11 首次进入控制台等待版本接口完成，随后验证移动菜单与版本标记。

## 生产审批

生产切账、生产资金操作和实际倍率启用均需独立审批。目标站点与源代次、批次、锁定的 `R₀` 与来源、窗口和超时退出点、冻结清单、备份恢复、差额预算、支付补单保障、用户公告、核验报告、操作人和复核人。切账验证及观察后单独审批倍率发布。
