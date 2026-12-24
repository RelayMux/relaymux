# M18 开发与验收清单

基线 `c7c623d`。验收口径以[实施与验收附录第 8 节](m18-usd-pricing-implementation.md#8-分阶段交付与通过标准)为准。完整验收 **0/8**。

| 阶段 | 开发与验收 | 当前证据 |
| --- | --- | --- |
| Phase 0 | 核对原有改动、规则和分批提交范围 | `c7c623d`，21 个未提交文件，`git diff --check` 通过，`git ls-files -u` 无结果 |
| M18-A | 来源抓取、精确映射、独立发布、变价毛利保护 | 一手来源及发现流实抓通过，采购与零售基准绑定、锁版、排期复核、重发旧版通过双库测试。待接运行时涨价保护和毛利重验 |
| M18-B | 合同、倍率、零售、报价快照、毛利、历史回放 | USD 试算、倍率继承覆盖、独立原币计算和 v2 快照可用。待接合同及零售配置版本、发布批次、运行时快照和历史回放验收 |
| M18-C1 | 显示币种、接口兼容、代次写入、历史报表 | 待验收 |
| M18-C2 | 锁价、独立支付收件、幂等结算、既有权益 | 待验收 |
| M18-D1 | SQLite/PostgreSQL 迁移、冻结、对账和恢复 | 待验收 |
| M18-D2 | 受控迁移工具、冻结清单和非生产整场演练 | 待验收，生产切账独立审批 |
| M18-D3 | 单模型和批量倍率发布、回退及非生产演练 | 待验收，生产倍率另行审批 |
| M18-E | 公开状态页、事件、历史聚合、白标和离线降级 | 待验收 |

## 已有工作验证

- `go test ./internal/pricingsync ./internal/store ./internal/api ./internal/archtest ./migrations` 通过。
- `go test -count=1 -v ./internal/store -run TestPriceReferenceStorageParity` 的 SQLite、真实 PostgreSQL 16 子测试均通过。
- `RELAYMUX_TEST_LIVE_PRICE_REFERENCES=1 go test -v -count=1 -timeout 90s ./internal/pricingsync -run '^TestLivePriceReferenceSources$'` 通过。实抓 OpenAI 177 条规范化记录及 LiteLLM 15,366 条发现记录。
- `go test -v -count=1 -timeout 60s ./internal/store -run TestReferencePublicationParity` 在 SQLite 和 PostgreSQL 16 均通过。
- `go test -count=1 -timeout 90s ./internal/pricing` 通过，包括 4,446 微美元采购成本、16,000 微美元售价、1 Token 舍入及上下文临界两侧。30 分钟写入规格在缺少计量时拒绝编译报价。

## 工程门槛

- [ ] v1 报价、本位币锁定、原支付入账、无币种历史读取回归。
- [ ] Go 格式与架构、LOC 检查，Windows/Linux vet，全量测试，Linux race。
- [ ] SQLite 和真实 PostgreSQL 回归及故障演练。
- [ ] 前端类型、lint、ESLint 规则、LOC、构建、白标、国际化。
- [ ] Playwright 桌面及移动端真实流程与恢复检查。

## 生产审批

目标站点与源代次、批次、锁定的 `R₀` 与来源、窗口和超时退出点、冻结清单、备份恢复、差额预算、支付补单保障、用户公告、核验报告、操作人和复核人。切账验证及观察后单独审批倍率发布。
