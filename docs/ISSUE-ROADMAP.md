# RelayMux Open Issues 迭代排期与依赖基线（#4–#23、#28–#35）

> 更新日期：2026-12-27 · 覆盖范围：`RelayMux/relaymux` 原始 **20 个跟踪 Issues（`#4`–`#23`）**、线上补充根治单 **`#28`、`#29`**，以及 `v0.4.0` 之后排期并落地的 **Post-0.4 Wave 1–3（`#30`、`#32`–`#35`）**（均已随 `v0.5.0` 发版验收关闭）。
> 本文件记录已拍板的迭代分组、落地提交、先后依赖及收尾发版基线。

---

## 一、已拍板的关键决策与最新进度

1. **Wave 0 & Iter 1a + 1b（`v0.3.1` 已发版并上线 OVH01）**：
   - `feat/modal-task-runner` 已合入 `main`（PR #3 / `6b0d379` / `v0.3.0`）。
   - **Iter 1a（`#19`、`#17`、`#18`、`#9`）+ Iter 1b（`#22`、`#20`、`#21`、`#23`）** 已通过 PR #24 合入 `main`（`89d1305`），发布 `v0.3.1` 并在 OVH01 上线运行（`gemini-image` 已同步 `v1.0.1`）。
   - `#22` 采用方案 A（收敛 `/health` 与注释为 `["/v1/cv/infer", "/v1/inputs"]`）；`#23` 采用方案 A（`GET /v2/usage/{request_id}` 与 `GET /v2/usage?request_id=<id>`，M18 显式币种、跨租户统一 `404`、同步 `/openapi.json`）。
2. **`v0.3.2` 热修（PR #25 / `3820e48` · 已上线并真机验收 `#19` & `#20`）**：
   - 补齐 `#20` 跨协议编码至 `openai_responses` 时 `role == "assistant"` 历史文本的 `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"..."}]}` 结构修复及三协议回归单测。
   - OVH01 通过管理后台**一键升级**至 `v0.3.2` 成功（`relaymux`、`compute-launcher`、`updater` 成组升级、`launcher-handshake` 就绪，真机验证 `#19`）；线上 `/v1/messages -> openai_responses (deepseek-v4.1-flash)` 多轮含文本旁白与工具调用实测 HTTP `200`（真机验证 `#20`）。
3. **Wave A（Iter 2 + Iter 3 · PR #26 / `b43395c` · 已过 CI 合入 `main`，待随 `v0.4.0` 发布）**：
   - `#11`、`#13`、`#8`、`#15`、`#12`、`#14` 全部完成编码、全量 Go/前端/Playwright（Chromium + WebKit 双桌面/移动端明暗）CI 验收并合入 `main`（零 DB 迁移、零新依赖）。
4. **Wave B（Iter 4a + 4b · PR #27 / `3bb2b37` · 已过 CI 合入 `main`，待随 `v0.4.0` 发布）**：
   - `#5`、`#6`、`#4`、`#10` 全部完成编码、全仓 Go/PG 16/Windows/Docker `amd64+arm64` 隔离容器与前端 E2E CI 验收并合入 `main`（仅 `#10` 含 1 对 `0033_modal_scaledown_override.sql` SQLite/PG 迁移，零新依赖）。
5. **Wave C（Iter 5 + 线上音频/媒体托管根治 · PR #31 / `7d4e02f` · 已过 CI 合入 `main`，随 `v0.4.0` 统一发布）**：
   - `#28`（多模态媒体托管进度驱动超时、解耦上游/Poller 预算与落盘上传单次 `Seek(0)` 新键重试）、`#29`（`/v1/audio/generations` 插件前置纯函数 `validate(ctx)`、`volcengine-audio v1.1.0`、400 状态码映射与 `/openapi.json` / `/llms.txt` / 示例提示）、`#7`（工作台在线调试新增音频与视频入口，复用播放器且 URL 零 API Key）、`#16`（按需静态引入 `@lobehub/icons-static-svg` MIT，零第三方 CDN，全站统一模型厂商与客户端图标）已全部通过全量 Go（含 Linux `-race` / PG 16 / Windows）、全部插件契约测试、前端 7 项门禁与 Chromium/WebKit 三视口明暗 Playwright E2E 并合入 `main`。
   - `v0.3.1` / `v0.3.2` 已上线验收的 8 个旧单（`#9, #17–#23`）已关闭；Wave A + Wave B + Wave C 共 14 个单（`#4–#8, #10–#16, #28, #29`）已随 **`v0.4.0`** 发布并全部关闭。
6. **Post-0.4 Wave 1–3（`#30`、`#35`、`#32`、`#33`、`#34` · `58d0e2d` / `v0.5.0` 已过 CI 发版并在生产实机验收关闭）**：
   - **Wave 1**：`#30`（跨协议 `tool_result` 内嵌图片及与图片混排，5 目标协议对称编解码、MIME 规范化、Guardrails 与预扣估算闭环，`fe591d4` / `17d55fb`）+ `#35`（`cmd/server` 受控生产切账 CLI `ledger-maintenance` / `ledger-manifest` / `ledger-cutover` / `ledger-verify`、多币种展示验证与 `docs/DEPLOYMENT.md` Runbook，`db3412a` / `1e9ed0e`）。
   - **Wave 2**：`#32`（`/status` 方案 A 顶部共享时间尺 + 悬停本地时区轻浮层 + 全局互斥固定、低频组件故障自动收口与管理员手动结案、进程内状态快照缓存/ETag 与低频基线/批量落库，`51dd2a5` / `a83a1f5` / `6e6cf6a`）+ `#33`（模型目录 24h 迷你图重写为纯 SVG、分桶独立着色、固定 `0–100%` 量程、可读时段/百分比 Tooltip 与 `ListPublicModelMetrics` 剔除 4xx/取消对齐 `/status`，`51dd2a5` / `5d65e19` / `bb2bd11`）。
   - **Wave 3**：`#34`（统一官方一手源优先 + LiteLLM 补齐 + 本地兜底基准价格库、`0034_reference_auto_sync.sql` 双库迁移、手工固定 > 跟随基准价×倍率 > 本地兜底三层优先级、3 类熔断护栏与人工放行/忽略状态机、后台 1 模型 1 行基准价格库与一步到位表单绑定及跨币种汇率参考提示，`8fc7f5d`–`68cde23`）。
   - 上述 5 单已随 **`v0.5.0`**（`58d0e2d`，CI Iron Gate / PG16 / Linux `-race` / Windows / Chromium+WebKit E2E / Docker Multi-Arch / Plugins 全绿）发布并在生产环境实机验收通过后全部关闭。
7. **全局工程红线**：全部迭代严格遵循 [AGENTS.md](../AGENTS.md) 与 [cloud-compute-testing.md](../../.agents/rules/cloud-compute-testing.md) 约束（非生成生产文件 `<= 600 LOC`、零非必要 DB 迁移、金额严格 `int64` 微单位/十进制无损换算、白标防火墙、托管算力测试两级清理与延迟账单 API `>= 120s` 容错）。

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

    subgraph I5["Iter 5 · Wave C 媒体根治、音视频调试与全站图标 (PR #31 已合入)"]
        I28["#28 媒体托管进度超时与预算解耦"]
        I29["#29 音频插件前置校验与 400/文档契约"]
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

### Iter 1a + 1b · P0 基础止血、协议可靠性与数据面补齐（已随 `v0.3.1` / `v0.3.2` 发版上线）

- **PR #24（`89d1305` / `v0.3.1`）**：`#19`、`#17`、`#18`、`#9`、`#22`、`#20`、`#21`、`#23`。
- **PR #25（`3820e48` / `v0.3.2`）**：`#20` 跨协议 `openai_responses` `assistant` 历史文本 `output_text` 热修；OVH01 后台一键升级已真机验收 `#19` 与 `#20`。

### Iter 2 + Iter 3（Wave A）· 运维/公开页快赢 & 价格币种展示统一（已合入 `main`：PR #26 / `b43395c`）

- `#11` + `#13`（后台路由逐行启停开关 + `allow_lossy_failover` 文案）、`#8`（公开状态页移除顶部旧卡片）、`#15`（快速开始按「你想做什么？」分组并移除轨道 A/B）、`#12`（用户端模型目录官方参考价对比）、`#14`（后台模型列表按计费项对齐本站售价和主线路成本）。

### Iter 4a + 4b（Wave B）· 托管算力（Modal / RunPod）体验与控制面闭环（已合入 `main`：PR #27 / `3bb2b37`）

- **4a**：`#5`（简化 Modal 新增连接，复用 `#19` 的 `launcher.sock` 握手）+ `#6`（发布新线路自动匹配已有模型）。
- **4b**：`#4`（查看 Modal 和 RunPod 账单及资源明细）+ `#10`（按部署覆盖 Modal GPU `scaledown_window`、热更新与回读，`0033` 迁移）。

### Iter 5（Wave C）· 线上音频/媒体托管根治、音视频调试 & 全站品牌图标（已合入 `main`：PR #31 / `7d4e02f`，随 `v0.4.0` 发版）

- `#28`（多模态媒体托管进度驱动超时与预算解耦）→ `#29`（`/v1/audio/generations` 插件前置校验、`volcengine-audio v1.1.0`、400 映射与文档示例）→ `#7`（在线调试增加音频和视频入口）→ `#16`（全站统一模型厂商和接入客户端图标，按需静态引入 `@lobehub/icons-static-svg` MIT，零第三方 CDN）。
- 合入后与 Wave A（PR #26）、Wave B（PR #27）一起打 **`v0.4.0`** 发版并全部关闭。

### Post-0.4 Wave 1–3 · 协议多模态工具图、CNY→USD 切账 CLI、服务状态/目录修复与轻量化基准价自动同步（已随 `v0.5.0` 发版验收关闭）

- **Wave 1**：`#30`（跨协议 `tool_result` 内嵌图片及与图片混排，`17d55fb`）+ `#35`（CNY → USD 受控生产切账 CLI 与 `docs/DEPLOYMENT.md` Runbook，`1e9ed0e`）。
- **Wave 2**：`#32`（`/status` 方案 A 时间轴交互、低频事件自愈/手动结案与前后端性能优化，`6e6cf6a`）+ `#33`（模型目录 24h 纯 SVG 迷你图、分桶着色、可读 Tooltip 与可用率口径统一，`bb2bd11`）。
- **Wave 3**：`#34`（统一官方 + LiteLLM 基准价格库、三层优先级、三类熔断护栏与人工放行、后台 1 模型 1 行基准价 UI、表单一步到位绑定与跨币种汇率参考提示，`68cde23`，含 `0034_reference_auto_sync.sql` 双库迁移）。
- 全部 5 单已随 **`v0.5.0`**（`58d0e2d`）发版上线并完成生产实机验收后批量关闭。

---

## 四、Iter 1b 新增 4 单工程 Review 与防坑要点（#20–#23）

| # | 标题 | 优先级 | 规模 | 涉及端 | 核心防坑点与门禁 |
| --- | --- | :---: | :---: | --- | --- |
| **#22** | 清理 `lokarts_cv_onnx` `/health` 与注释中未注册的 4 个 CV 路由别名 | **P1** | XS | Python 制品 | 方案 A：同步收敛 `01_runtime.py:7` 注释与 `02_decode_ctc_greedy.py:448-455` `/health` `endpoints` 为 `["/v1/cv/infer", "/v1/inputs"]`；不改异步契约与鉴权；过 `scripts/compute/check-modal-artifacts.py` 与 `go test ./internal/compute/...`。 |
| **#20** | 修复 `/v1/responses` 与其他协议跨协议工具调用丢失及编辑出站预设静默重置协议 | **P0** | M-L | 协议层 / 前端 | (1) `sse_writer.go` 补全 `output_item.added`（首帧空 `arguments` 不可跳过）、`function_call_arguments.delta/done`、`output_item.done` 与 `response.completed.response.output`；(2) `request_decode.go` 正确解码 `function_call_output` 与 `reasoning`，核对 `developer` 角色跨协议兼容；(3) `request_encode.go` 完整编码 `tools`/`function_call`/`function_call_output`；(4) `ProviderFormDrawer.tsx` 编辑态/手动改协议后切通用预设不静默覆盖 `protocol_type`，仅保留强绑定云预设约束；(5) 严控 `<= 600 LOC`、零 DB 迁移。 |
| **#21** | 修正 LLM 流式超时为首字+空闲续期并补全 `openai_responses` 截断终态识别 | **P0** | M-L | 数据面 / Egress / 协议层 | (1) 流式请求取消总墙钟 `context.WithTimeout(timeout_ms)`，拆为首包响应头超时（写 `200` 前可 Failover）+ 有效业务帧空闲续期超时（纯 `: keepalive` 注释不得无限续命 + 安全最大流时长兜底），非流式维持原 `timeout_ms`；(2) `egress/client.go` 配 `ResponseHeaderTimeout` 与 H2 `ReadIdleTimeout`/`PingTimeout`；(3) 回写加 `http.ResponseController.SetWriteDeadline` 单次写预算，确保 `PinRouteCall` 租约与槽位在长流期不过期、断连/超时即释放；(4) `sse.go`/`sse_writer.go`/`response_codec.go` 补全 `response.incomplete`/`done`/`failed`/`cancelled`/`canceled`/裸 `error`，先提 `usage`、映射 `length`/`content_filter`、不伪造 502、同协议终态写出后及时收尾防空等 EOF；(5) 零 DB 迁移、`<= 600 LOC`。 |
| **#23** | 支持按 `request_id` 精确查询单笔用量结算记录 | **P1** | S-M | 数据面 API / Store / OpenAPI | 方案 A：同时支持 `GET /v2/usage/{request_id}` 与 `GET /v2/usage?request_id=<id>`；严格 M18 显式币种 `{micro, currency}`（微单位整数字符串、零浮点误差、不改历史币种）；严格租户隔离（未知或跨租户统一 `404`，零内部成本/供应商字段泄露）；同步更新 `/openapi.json` 并覆盖 SQLite/PG 双库单测（已结算/已退回/越权/未知/跨代次 CNY-USD）。 |

---

## 五、全量 Issue 总优先级清单

| 顺序 | 迭代 | Issue | 状态 | 优先级 | 估量 |
| :---: | :---: | --- | :---: | :---: | :---: |
| 0 | **Wave 0** | 合入 `feat/modal-task-runner` + 补齐标签 | 已上线 (`v0.3.0`) | 前置 | XS |
| 1 | **Iter 1a** | [#19](https://github.com/RelayMux/relaymux/issues/19) 后台一键升级：updater 自升级 + 成组升级回滚 | 已关闭 (`v0.3.1`/`v0.3.2`) | **P0** | L |
| 2 | **Iter 1a** | [#17](https://github.com/RelayMux/relaymux/issues/17) 生图 `nano-banana-3` 托管超时 502 | 已关闭 (`v0.3.1`) | **P0** | M |
| 3 | **Iter 1a** | [#18](https://github.com/RelayMux/relaymux/issues/18) 生图 `gemini-image` 尺寸漏传 | 已关闭 (`v0.3.1`) | **P0** | S-M |
| 4 | **Iter 1a** | [#9](https://github.com/RelayMux/relaymux/issues/9) 用户后台用量日志货币切换不同步 | 已关闭 (`v0.3.1`) | **P0** | S |
| 5 | **Iter 1b** | [#22](https://github.com/RelayMux/relaymux/issues/22) 清理 `lokarts_cv_onnx` `/health` 未注册别名 | 已关闭 (`v0.3.1`) | **P1** | XS |
| 6 | **Iter 1b** | [#20](https://github.com/RelayMux/relaymux/issues/20) 协议层 `/v1/responses` 跨协议工具调用 + 预设重置 + `output_text` | 已关闭 (`v0.3.1`/`v0.3.2`) | **P0** | M-L |
| 7 | **Iter 1b** | [#21](https://github.com/RelayMux/relaymux/issues/21) 流式首包+空闲续期超时 + `responses` 截断终态 | 已关闭 (`v0.3.1`) | **P0** | M-L |
| 8 | **Iter 1b** | [#23](https://github.com/RelayMux/relaymux/issues/23) 数据面按 `request_id` 精确查询单笔用量结算 | 已关闭 (`v0.3.1`) | **P1** | S-M |
| 9 | **Wave A** | [#11](https://github.com/RelayMux/relaymux/issues/11) 模型路由逐行启停开关 | 已关闭 (`v0.4.0`) | **P1** | S-M |
| 10 | **Wave A** | [#13](https://github.com/RelayMux/relaymux/issues/13) 后台路由 `allow_lossy_failover` 文案 | 已关闭 (`v0.4.0`) | **P1** | XS |
| 11 | **Wave A** | [#8](https://github.com/RelayMux/relaymux/issues/8) 公开状态页移除顶部旧卡片 | 已关闭 (`v0.4.0`) | **P1** | XS |
| 12 | **Wave A** | [#15](https://github.com/RelayMux/relaymux/issues/15) 快速开始按「你想做什么？」分组 | 已关闭 (`v0.4.0`) | **P1** | S |
| 13 | **Wave A** | [#12](https://github.com/RelayMux/relaymux/issues/12) 用户端模型目录官方参考价对比 | 已关闭 (`v0.4.0`) | **P1** | M-L |
| 14 | **Wave A** | [#14](https://github.com/RelayMux/relaymux/issues/14) 后台模型列表售价与主线路成本对齐 | 已关闭 (`v0.4.0`) | **P1** | M |
| 15 | **Wave B** | [#5](https://github.com/RelayMux/relaymux/issues/5) 简化 Modal 新增连接 | 已关闭 (`v0.4.0`) | **P1** | M-L |
| 16 | **Wave B** | [#6](https://github.com/RelayMux/relaymux/issues/6) 托管算力发布新线路自动匹配已有模型 | 已关闭 (`v0.4.0`) | **P1** | M |
| 17 | **Wave B** | [#4](https://github.com/RelayMux/relaymux/issues/4) 平台连接查看 Modal/RunPod 账单明细 | 已关闭 (`v0.4.0`) | **P2** | L |
| 18 | **Wave B** | [#10](https://github.com/RelayMux/relaymux/issues/10) Modal GPU 保活时间覆盖与热更新 | 已关闭 (`v0.4.0`) | **P2** | M-L |
| 19 | **Wave C** | [#28](https://github.com/RelayMux/relaymux/issues/28) 多模态媒体托管进度超时与预算解耦 | 已关闭 (`v0.4.0`) | **P0** | L |
| 20 | **Wave C** | [#29](https://github.com/RelayMux/relaymux/issues/29) 音频生成插件前置校验、400 与文档提示 | 已关闭 (`v0.4.0`) | **P1** | M |
| 21 | **Wave C** | [#7](https://github.com/RelayMux/relaymux/issues/7) 用户后台在线调试增加音视频入口 | 已关闭 (`v0.4.0`) | **P2** | L |
| 22 | **Wave C** | [#16](https://github.com/RelayMux/relaymux/issues/16) 全站统一模型厂商和接入客户端图标 | 已关闭 (`v0.4.0`) | **P2** | M-L |
| 23 | **Post-0.4 W1** | [#30](https://github.com/RelayMux/relaymux/issues/30) 跨协议 `tool_result` 内嵌图片及混排 | 已关闭 (`v0.5.0`) | **P1** | M-L |
| 24 | **Post-0.4 W1** | [#35](https://github.com/RelayMux/relaymux/issues/35) CNY → USD 受控生产切账 CLI 与运维指引 | 已关闭 (`v0.5.0`) | **P1** | M |
| 25 | **Post-0.4 W2** | [#32](https://github.com/RelayMux/relaymux/issues/32) `/status` 时间轴交互、低频事件自愈与性能瓶颈 | 已关闭 (`v0.5.0`) | **P1** | L |
| 26 | **Post-0.4 W2** | [#33](https://github.com/RelayMux/relaymux/issues/33) 模型目录 24h 迷你图纯 SVG 与可用率口径统一 | 已关闭 (`v0.5.0`) | **P1** | M |
| 27 | **Post-0.4 W3** | [#34](https://github.com/RelayMux/relaymux/issues/34) 轻量化基准价格库、官方+LiteLLM 自动同步与熔断护栏 | 已关闭 (`v0.5.0`) | **P1** | L |
