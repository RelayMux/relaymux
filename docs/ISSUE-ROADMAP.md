# RelayMux Open Issues 迭代排期与依赖基线（#4–#23）

> 基准日期：2026-12-25 · 覆盖范围：`RelayMux/relaymux` 当前全部 **20 个 Open Issues（`#4`–`#23`）**。
> 本文件记录已拍板的迭代分组、先后依赖、优先级排序及逐单工程防坑要点，作为后续分轮次开发与验收的执行基线。

---

## 一、已拍板的关键决策与进度

1. **Wave 0 & Iter 1a（已完成并本地全绿验收，待合并发版）**：
   - `feat/modal-task-runner` 已合入 `main`（PR #3 / `6b0d379` / `v0.3.0`），`#10`–`#19` 标签已补齐。
   - **Iter 1a（`#19`、`#17`、`#18`、`#9`）** 已在 `feat/iter1-p0-fixes` 完成编码与全量本地验收（全仓 26/26 Go 包、29/29 插件契约、前端 7 项门禁、Playwright 46/46 E2E 全绿），待先做本地 checkpoint commit。
2. **Iter 1b（`v0.3.1` 发版补齐包：`#22` → `#20` → `#21` → `#23`）**：
   - 线上新增 4 个 Issue（`#20`–`#23`）全部并入本次 `v0.3.1` 发版前一并修完，按 **`#22` → `#20` → `#21` → `#23`** 严格顺序执行（原因见第二节依赖说明）。
   - `#22` 采用**方案 A**：删除未注册 4 个 CV 别名注释与 `/health` 声明，收敛为 `["/v1/cv/infer", "/v1/inputs"]`。
   - `#23` 采用**方案 A**：新增只读精确查询 `GET /v2/usage/{request_id}` 与 `GET /v2/usage?request_id=<id>`（遵循 M18 显式币种 `{micro, currency}`、租户隔离未知/越权统一 `404`、同步更新 `/openapi.json`；暂不改动推理响应体以免破坏严格 SDK schema）。
3. **`#19` 升级架构与上线口径**：
   - 按**「新版 `updater` 支持自升级 + 从无 `compute-launcher`/共享卷的旧网关布局免 SSH 一键直升与成组回滚」**实现和验收；不考虑老版本 `updater` 原地自举，本次 `v0.3.1` 线上重新部署一次即可永久生效。
4. **`#16`（全站品牌图标）落地节奏**：放在 **Iter 5**，待 `#7`、`#12`、`#14`、`#15` 全部页面结构定型后一次性全站挂载验收，零冲突、无半成品中间态。
5. **全局工程红线**：全部迭代严格遵循 [AGENTS.md](../AGENTS.md) 与 [cloud-compute-testing.md](../../.agents/rules/cloud-compute-testing.md) 约束（非生成生产文件 `<= 600 LOC`、零非必要 DB 迁移、金额严格 `int64` 微单位/十进制无损换算、白标防火墙、托管算力测试两级清理与延迟账单 API `>= 120s` 容错）。

---

## 二、依赖关系与防冲突视图

```mermaid
flowchart LR
    W0["Wave 0: main 合入 PR #3 + 补标签 (已完成)"]

    subgraph I1A["Iter 1a · P0 基础止血 (本地已验收)"]
        I19["#19 后台一键升级: updater自升级 + 成组升级回滚"]
        I17["#17 nano-banana-3 托管超时 502"]
        I18["#18 gemini-image 1024x1024 尺寸漏传"]
        I9["#9 用量日志货币切换未同步"]
    end

    subgraph I1B["Iter 1b · v0.3.1 补齐包 (按序串行收口)"]
        I22["1. #22 lokarts_cv_onnx /health 收敛 (方案A)"]
        I20["2. #20 /v1/responses 跨协议工具调用 + 编辑预设不重置协议"]
        I21["3. #21 流式首包+空闲续期超时 + responses 完整终态"]
        I23["4. #23 按 request_id 精确查询单笔用量结算 (方案A)"]
    end

    subgraph I2["Iter 2 · P1 运维与公开页快赢"]
        I11["#11 路由列表逐行启停开关"]
        I13["#13 allow_lossy_failover 文案"]
        I8["#8 状态页移除顶部卡片"]
        I15["#15 快速开始按场景分组"]
    end

    subgraph I3["Iter 3 · P1 价格与币种展示统一"]
        I12["#12 用户端官方参考价对比"]
        I14["#14 后台售价与主线路成本对齐"]
    end

    subgraph I4["Iter 4 · P1/P2 托管算力闭环"]
        I5["#5 简化 Modal 新增连接"]
        I6["#6 发布新线路自动匹配已有模型"]
        I4["#4 Modal/RunPod 账单与明细"]
        I10["#10 Modal GPU 保活时间热更新"]
    end

    subgraph I5["Iter 5 · P2 调试能力与全站图标收口"]
        I7["#7 在线调试增加音视频入口"]
        I16["#16 全站统一厂商与客户端图标"]
    end

    W0 --> I19
    I17 -->|"nano-banana-3 终验"| I18
    I1A -->|"先打本地 checkpoint commit"| I22
    I22 --> I20
    I20 -->|"先稳固 sse_writer Responses 输出项结构"| I21
    I21 -->|"先改完 dataplane.go 再加查询端点并反查截断计费"| I23

    I9 -.->|"共用货币上下文与精度口径"| I12
    I9 -.->|"共用货币上下文与精度口径"| I14
    I12 -.->|"共用 1M/1K 换算组件"| I14

    I19 -.->|"共用 socket 握手与版本契约"| I5
    I5 -.->|"复用连接目标与错误分类"| I4
    I5 -.->|"复用连接目标与控制面协议"| I10

    I12 -.->|"结构定型后零冲突挂载"| I16
    I14 -.->|"结构定型后零冲突挂载"| I16
    I15 -.->|"结构定型后零冲突挂载"| I16
    I7 -.->|"结构定型后零冲突挂载"| I16
```

### Iter 1b 排序依据（`#22` → `#20` → `#21` → `#23`）

| 顺序 | Issue | 为何排在这个位置 |
| :---: | --- | --- |
| 0 | **Checkpoint** | 先将已全绿验收的 Iter 1a（`#19`/`#17`/`#18`/`#9`）在 `feat/iter1-p0-fixes` 打干净本地 commit，隔离 diff 便于审查与回溯。 |
| 1 | **#22** | 纯 Python 制品 2 处小清理（`lokarts_cv_onnx`），与 Go 协议/数据面完全无关，最快清零拿绿灯。 |
| 2 | **#20** | 与 `#21` 同改 `internal/protocol/sse_writer.go`。`#20` 属于结构性扩建（补全 Responses `output_item.added/done`、`function_call_arguments.delta/done` 与 `response.completed.response.output` 输出项状态机，以及请求双向编解码和 `ProviderFormDrawer.tsx`），必须先定型骨架。 |
| 3 | **#21** | 直接在 `#20` 稳固后的 `sse_writer.go` 上叠加 `response.incomplete`/`done`/`failed`/`cancelled` 终态与截断原因映射，并完成 `egress/client.go`、`dataplane.go`、`dataplane_relay.go` 的流式首包+空闲续期超时、H2 PING、下游写预算与租约一致性改造。 |
| 4 | **#23** | 同触 `internal/api/dataplane.go` / `explicit_currency.go` 与 `/openapi.json`，放在 `#21` 改完 `dataplane.go` 之后零冲突，且可顺手用新端点交叉验证 `#21` 截断流结算账单的精确性。 |

---

## 三、分轮次迭代排期

### Iter 1a · P0 基础止血与升级链路闭环（本地已完成，待合入发版 `v0.3.1`）

- `#19`、`#17`、`#18`、`#9`（已在 `feat/iter1-p0-fixes` 完成编码与本地全量验收）。

### Iter 1b · P0 协议/流式可靠性与数据面补齐（下一批立即执行，随 `v0.3.1` 一并发布）

- **执行顺序**：本地 Checkpoint Commit → **`#22`** → **`#20`** → **`#21`** → **`#23`**。
- **发版动作**：Iter 1a + Iter 1b（共 8 个 Issue）统一走 PR → GitHub CI（Linux race + Docker amd64/arm64 真实容器冒烟）→ 合入 `main` → 打 **`v0.3.1`**；线上重部署换上新版 `updater`，更新 `gemini-image v1.0.1` 并跑 4 条生图线路尺寸终验，确认后关闭对应 Issue。

### Iter 2 · P1 运维与公开页快赢包

- `#11` + `#13`（后台路由逐行启停开关 + `allow_lossy_failover` 文案）、`#8`（公开状态页移除顶部旧卡片）、`#15`（快速开始按「你想做什么？」分组并移除轨道 A/B）。

### Iter 3 · P1 价格与币种展示体系统一

- `#12`（用户端模型目录官方参考价对比）+ `#14`（后台模型列表按计费项对齐本站售价和主线路成本）。

### Iter 4 · P1/P2 托管算力（Modal / RunPod）体验与控制面闭环

- **4a**：`#5`（简化 Modal 新增连接，复用 `#19` 的 `launcher.sock` 握手）+ `#6`（发布新线路自动匹配已有模型）。
- **4b**：`#4`（查看 Modal 和 RunPod 账单及资源明细）+ `#10`（按部署覆盖 Modal GPU `scaledown_window`、热更新与回读）。

### Iter 5 · P2 用户端调试能力补齐 & 全站品牌图标收口

- `#7`（在线调试增加音频和视频入口）→ `#16`（全站统一模型厂商和接入客户端图标，一次性零冲突收口）。

---

## 四、Iter 1b 新增 4 单工程 Review 与防坑要点（#20–#23）

| # | 标题 | 优先级 | 规模 | 涉及端 | 核心防坑点与门禁 |
| --- | --- | :---: | :---: | --- | --- |
| **#22** | 清理 `lokarts_cv_onnx` `/health` 与注释中未注册的 4 个 CV 路由别名 | **P1** | XS | Python 制品 | 方案 A：同步收敛 `01_runtime.py:7` 注释与 `02_decode_ctc_greedy.py:448-455` `/health` `endpoints` 为 `["/v1/cv/infer", "/v1/inputs"]`；不改异步契约与鉴权；过 `scripts/compute/check-modal-artifacts.py` 与 `go test ./internal/compute/...`。 |
| **#20** | 修复 `/v1/responses` 与其他协议跨协议工具调用丢失及编辑出站预设静默重置协议 | **P0** | M-L | 协议层 / 前端 | (1) `sse_writer.go` 补全 `output_item.added`（首帧空 `arguments` 不可跳过）、`function_call_arguments.delta/done`、`output_item.done` 与 `response.completed.response.output`；(2) `request_decode.go` 正确解码 `function_call_output` 与 `reasoning`，核对 `developer` 角色跨协议兼容；(3) `request_encode.go` 完整编码 `tools`/`function_call`/`function_call_output`；(4) `ProviderFormDrawer.tsx` 编辑态/手动改协议后切通用预设不静默覆盖 `protocol_type`，仅保留强绑定云预设约束；(5) 严控 `<= 600 LOC`、零 DB 迁移。 |
| **#21** | 修正 LLM 流式超时为首字+空闲续期并补全 `openai_responses` 截断终态识别 | **P0** | M-L | 数据面 / Egress / 协议层 | (1) 流式请求取消总墙钟 `context.WithTimeout(timeout_ms)`，拆为首包响应头超时（写 `200` 前可 Failover）+ 有效业务帧空闲续期超时（纯 `: keepalive` 注释不得无限续命 + 安全最大流时长兜底），非流式维持原 `timeout_ms`；(2) `egress/client.go` 配 `ResponseHeaderTimeout` 与 H2 `ReadIdleTimeout`/`PingTimeout`；(3) 回写加 `http.ResponseController.SetWriteDeadline` 单次写预算，确保 `PinRouteCall` 租约与槽位在长流期不过期、断连/超时即释放；(4) `sse.go`/`sse_writer.go`/`response_codec.go` 补全 `response.incomplete`/`done`/`failed`/`cancelled`/`canceled`/裸 `error`，先提 `usage`、映射 `length`/`content_filter`、不伪造 502、同协议终态写出后及时收尾防空等 EOF；(5) 零 DB 迁移、`<= 600 LOC`。 |
| **#23** | 支持按 `request_id` 精确查询单笔用量结算记录 | **P1** | S-M | 数据面 API / Store / OpenAPI | 方案 A：同时支持 `GET /v2/usage/{request_id}` 与 `GET /v2/usage?request_id=<id>`；严格 M18 显式币种 `{micro, currency}`（微单位整数字符串、零浮点误差、不改历史币种）；严格租户隔离（未知或跨租户统一 `404`，零内部成本/供应商字段泄露）；同步更新 `/openapi.json` 并覆盖 SQLite/PG 双库单测（已结算/已退回/越权/未知/跨代次 CNY-USD）。 |

---

## 五、全量 20 个 Issue 总优先级清单

| 顺序 | 迭代 | Issue | 状态 | 优先级 | 估量 |
| :---: | :---: | --- | :---: | :---: | :---: |
| 0 | **Wave 0** | 合入 `feat/modal-task-runner` + 补齐标签 | 已完成 | 前置 | XS |
| 1 | **Iter 1a** | [#19](https://github.com/RelayMux/relaymux/issues/19) 后台一键升级：updater 自升级 + 成组升级回滚 | 本地已验 | **P0** | L |
| 2 | **Iter 1a** | [#17](https://github.com/RelayMux/relaymux/issues/17) 生图 `nano-banana-3` 托管超时 502 | 本地已验 | **P0** | M |
| 3 | **Iter 1a** | [#18](https://github.com/RelayMux/relaymux/issues/18) 生图 `gemini-image` 尺寸漏传 | 本地已验 | **P0** | S-M |
| 4 | **Iter 1a** | [#9](https://github.com/RelayMux/relaymux/issues/9) 用户后台用量日志货币切换不同步 | 本地已验 | **P0** | S |
| 5 | **Iter 1b** | [#22](https://github.com/RelayMux/relaymux/issues/22) 清理 `lokarts_cv_onnx` `/health` 未注册别名 | **下一批 #1** | **P1** | XS |
| 6 | **Iter 1b** | [#20](https://github.com/RelayMux/relaymux/issues/20) 协议层 `/v1/responses` 跨协议工具调用 + 预设重置 | **下一批 #2** | **P0** | M-L |
| 7 | **Iter 1b** | [#21](https://github.com/RelayMux/relaymux/issues/21) 流式首包+空闲续期超时 + `responses` 截断终态 | **下一批 #3** | **P0** | M-L |
| 8 | **Iter 1b** | [#23](https://github.com/RelayMux/relaymux/issues/23) 数据面按 `request_id` 精确查询单笔用量结算 | **下一批 #4** | **P1** | S-M |
| 9 | **Iter 2** | [#11](https://github.com/RelayMux/relaymux/issues/11) 模型路由逐行启停开关 | 待启动 | **P1** | S-M |
| 10 | **Iter 2** | [#13](https://github.com/RelayMux/relaymux/issues/13) 后台路由 `allow_lossy_failover` 文案 | 待启动 | **P1** | XS |
| 11 | **Iter 2** | [#8](https://github.com/RelayMux/relaymux/issues/8) 公开状态页移除顶部旧卡片 | 待启动 | **P1** | XS |
| 12 | **Iter 2** | [#15](https://github.com/RelayMux/relaymux/issues/15) 快速开始按「你想做什么？」分组 | 待启动 | **P1** | S |
| 13 | **Iter 3** | [#12](https://github.com/RelayMux/relaymux/issues/12) 用户端模型目录官方参考价对比 | 待启动 | **P1** | M-L |
| 14 | **Iter 3** | [#14](https://github.com/RelayMux/relaymux/issues/14) 后台模型列表售价与主线路成本对齐 | 待启动 | **P1** | M |
| 15 | **Iter 4a** | [#5](https://github.com/RelayMux/relaymux/issues/5) 简化 Modal 新增连接 | 待启动 | **P1** | M-L |
| 16 | **Iter 4a** | [#6](https://github.com/RelayMux/relaymux/issues/6) 托管算力发布新线路自动匹配已有模型 | 待启动 | **P1** | M |
| 17 | **Iter 4b** | [#4](https://github.com/RelayMux/relaymux/issues/4) 平台连接查看 Modal/RunPod 账单明细 | 待启动 | **P2** | L |
| 18 | **Iter 4b** | [#10](https://github.com/RelayMux/relaymux/issues/10) Modal GPU 保活时间覆盖与热更新 | 待启动 | **P2** | M-L |
| 19 | **Iter 5** | [#7](https://github.com/RelayMux/relaymux/issues/7) 用户后台在线调试增加音视频入口 | 待启动 | **P2** | L |
| 20 | **Iter 5** | [#16](https://github.com/RelayMux/relaymux/issues/16) 全站统一模型厂商和接入客户端图标 | 待启动 | **P2** | M-L |
