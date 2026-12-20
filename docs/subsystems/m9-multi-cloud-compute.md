# M9 实施记录 · 跨云模型部署与 GPU 资源管理

**方案 B 已批准。M9.1 已验收，M9.2 离线通过。[验收 A 第三轮](#12-验收-a-第三轮实测)三个目标均完成真实推理。已验证同一 Pod 的修订切换和回退，[T2 收官](#18-t2-跨云收官2026-12-20)确认客户交付、双向在途切换、同参隔离、同键重放与最终零残留。验收 A 实机证据已齐，提交 CTO 复审。** 承接 [M8 托管算力](m8-managed-compute.md)，沿用 [统一模型目录和模块分层](../ARCHITECTURE.md)。实施范围和验收进度见[路线图](../ROADMAP.md)。

**目标是让运营人员只维护一份工作负载，部署时再选供应商和算力形态。** 首个验收场景是将同一版本的 ComfyUI 工作流分别部署到 Modal Serverless、Runpod Serverless 和 Runpod 整租 GPU（Pod）。切换部署时，调用方沿用原模型 ID、请求参数和结果格式。

## 1. 背景与问题

- [M8 扩展目录](../../internal/compute/artifacts/modal/catalog.json)有 13 个蓝图，H3 三档共用脚本。11 套脚本都依赖 Modal，涉及容器创建、卷挂载、任务状态和远程调用。[平台驱动](../../internal/compute/driver.go)已抽象部署动作，推理代码仍需要解耦。现有真实付费验收只覆盖 ACE-Step。
- [ComfyUI 示例](../../internal/compute/artifacts/modal/comfyui_workflow/01_runtime.py)把 SDXL Turbo 权重、工作流和 Modal 部署放在一起。当前图只映射正负提示词、宽高和种子。新增工作流需要改脚本，换云还要处理平台依赖。
- Wanflux v3.1 已有通用推理接口、平台适配器和按成本启停整租 GPU 的策略。对源码 `c6591bd` 离线检查发现，13 个内置蓝图中仅 ComfyUI 和 vLLM 能直接生成 Runpod 镜像配置，另外 11 项导出的推理函数仍含占位实现。M9 借鉴其分层，按实际推理结果记录兼容性。

## 2. 需求与职责划分

**ComfyUI 是跨云工作流引擎，SDXL Turbo 是示例工作流使用的模型。** 工作流保存为独立版本，可绑定多个部署目标。接入新供应商时，适配一次资源管理和调用方式。已符合通用接口的工作负载只需做兼容性验证，依赖厂商专有能力的工作负载须列出缺口。

| 对象 | 管理内容 | 换云时的处理 |
| --- | --- | --- |
| 运行环境 | ComfyUI、vLLM 或自定义 Python 引擎，锁定版本、节点、依赖与镜像构建清单 | 复用环境定义，由适配器生成目标平台制品 |
| 工作负载蓝图 | 工作流或推理入口、权重清单与校验值、资源下限、输入输出契约、访问限制 | 保持同一版本和摘要，不写入厂商 SDK、账号、挂载路径或实例 ID |
| 部署目标 | 供应商、账号、区域、Serverless 或整租、可用 GPU、存储与网络能力 | 选择目标并检查显存、依赖、可用权重、并发与预计成本 |
| 部署修订 | 蓝图版本、环境摘要、目标参数、远端资源引用、健康状态 | 新建独立修订，允许多目标并存，保留旧修订供回退 |
| 对外模型与路由 | 复用 `models`、`providers`、`model_routes` 和现有定价、权限、账本 | 健康检查后由管理员显式发布或切换路由 |

**供应商与算力形态独立选择。** Serverless 管理最小和最大实例数、空闲缩容、冷启动与可选快照。整租管理申请或接入、启动、续租、到期、排空和释放，显示空闲期间的租金。一个实例可承载多个兼容服务，释放前检查全部使用者。停止服务、退租实例和删除持久卷是三个独立操作。

## 3. ComfyUI 跨云部署流程

1. **定义环境。** 管理员选择受信任的 ComfyUI 版本和已审核的自定义节点，锁定依赖。多个兼容工作流可共用环境。版本冲突时提示新建隔离环境。
2. **导入工作流。** 支持 ComfyUI API 格式 JSON。解析节点、连线和权重引用，列出缺失项。将 SDXL Turbo 保留为可复制的示例。新增兼容工作流无需修改 Python 或供应商驱动。
3. **定义 API。** 将外部字段映射到节点输入，例如示例图中 `seed` 对应节点 5 的 `inputs.seed`。配置类型、范围、默认值、必填项及输出节点。仅允许调用者填写已发布字段，拒绝整图覆盖、任意命令和未授权资源引用。
4. **预检与部署。** 展示目标差异、权重下载量和计费方式。平台适配器将逻辑权重名映射到实际路径，校验摘要后复用缓存。必要能力缺失须在申请付费资源前阻断。可选优化缺失须明示影响。跨云复制权重需单独确认来源、授权与费用。
5. **试跑与发布。** 管理端用同一测试输入检查输出数量、格式、尺寸和签名媒体访问。复用网关异步任务与轮询，保留原模型 ID。新任务切到新修订，在途任务继续由原修订完成。失败时恢复旧路由。

## 4. 实施顺序与交付边界

| 阶段 | 交付与完成条件 |
| --- | --- |
| M9.1 通用契约 | 在 `internal/compute` 分离蓝图、运行环境和部署目标。平台驱动负责资源生命周期，Worker 适配器封装队列或 HTTP、存储和任务状态。以同一组输入验证模型加载、推理、输出和错误处理。保留 M8 全部制品 ID、摘要及已有部署，旧版继续可用。 |
| M9.2 跨云验证 | 管理端打通工作流导入、参数映射、预检、部署和发布。先用 SDXL Turbo 验证三个目标，再导入第二个工作流验证环境复用。用 vLLM 验证文本请求与流式响应。 |
| M9.3 存量迁移 | 先迁 Lokarts、SeedVR2、Qwen、Ming，再迁 ACE-Step、MiniMax-Music3、FlashVSR。最后迁 H3 三档与 FlashVSR、YuE2 与 SheetSage2 的协作流程。用逻辑服务引用替换跨应用 SDK 调用，逐项记录目标、测试证据和限制。 |
| M9.4 成本调度扩展 | 比较同一模型的 Serverless 实际支出和整租总成本，计入空闲、存储及传输费用。先输出建议。自动租退、溢出扩容和故障切换另行评审，需预算上限、冷却时间和人工停用开关。 |

**分两次验收。** A 先完成 M9.1–M9.2，证明两种算力形态和跨云部署可行。B 在 A 通过后完成 M9.3，逐个替换原生脚本，重点验证多阶段任务和资源释放。A 必须有三个目标的实机输出，并证明 vLLM 首个内容分片早于生成结束。B 按 13 × 3 共 39 项记录。M9.4 在本轮范围外。

## 5. 验收与回退

- **可移植性**　三个目标使用相同工作流、权重清单、参数映射和蓝图摘要。允许平台制品不同。第二个工作流无需新增驱动或修改推理代码。缺节点、权重摘要不符、显存不足、越权参数均有可定位错误。
- **可靠性与成本**　重复提交或重启不会重复租机、派发或结算。远端结果不明时先对账。切换中验证排空、在途任务取回、回退及共享实例保护。退租后核对远端资源和残留费用。成本与客户扣费分开，沿用整数微单位。
- **隔离与兼容**　部署凭据和推理凭据分离，出口代理失效时禁止直连。保留 Lokarts 与 YuE2 白名单、YuE2 非商用零售价限制。转谱失败时终止生成。保留 M8 回归、双数据库迁移验证、管理端中英文及移动端检查。关闭算力模块后网关可独立运行。
- **证据**　为 13 个蓝图逐目标记录未适配、离线通过、实机通过或受阻原因。仅生成 Dockerfile 或部署配置不能判定实机通过。实机记录资源规格、耗时、输出、费用及清理结果。付费验证需单独确认预算和回收方案。开发批准不包含付费部署或生产变更。

## 6. M9.1 离线交付与恢复

**2026-12-18 · 基线 `ca5fdb4` · 分支 `work/m9-multicloud` · 实现 `2164ae7`**。测试使用隔离数据库、模拟云驱动、CPU 线性模型和本地媒体服务。本轮没有申请 GPU、访问生产资源或增加实机通过项。

| 边界 | 实现与验收证据 |
| --- | --- |
| 蓝图与制品 | [通用契约](../../internal/domain/m9_workload.go)分别计算蓝图、运行环境、目标制品摘要。制品包含目标、平台内容摘要和封闭配置。驱动预检在租机或部署前验证实际能力。两种测试驱动共用蓝图和环境，白名单、隐藏及非商用零售价校验一致。 |
| 兼容与隔离 | [M8 快照](../../internal/compute/testdata/m8_artifacts.json)锁定 13 个 ID、脚本摘要、运行配置摘要、版本、模态和插件。平台导入限于适配器与原有 `artifacts/modal`。CPU 契约覆盖权重校验、模型加载、分片、输出、非法输入、重复提交。 |
| 修订与切换 | 创建时用 `previous_deployment_id` 延续修订序列，每个修订有独立部署 ID。发布时显式指定 `replace_deployment_id`，在同一事务激活新路由并关闭旧路由准入。保留旧提供方、凭据、路由和插件快照。旧修订健康且尚未执行停机时，可反向发布切回。 |
| 结算与幂等 | 客户端可传 `Idempotency-Key`，按虚拟密钥与接口隔离，与预扣同事务登记。同键同请求的异步重试复用任务，同键异参或同步重复请求返回冲突。未传键视为独立请求。ACE-Step 离线用例在途切换并替换为不兼容插件后，旧任务仍完成轮询和媒体托管，只扣 200000 微单位，冻结归零，再切回旧路由。 |
| 停机与对账 | 修复前默认期限到达时仍有 1 项在途任务，30.003 秒时已调用停止且报告成功。修复后同条件调用停止 0 次，保留排空状态。异步任务、同步请求及流式请求均受保护。查询失败阻断停机。排空超时后待任务结束，用新操作键重试。远端超时或未确认进入 `needs_reconcile`，重启后先观察再决定后续动作。 |
| 租约 | 整租修订通过 `lease_id` 绑定。申请前持久化操作意图，超时后按原标识对账。任何未结束的绑定均阻止退租。没有远端 ID 的整租草稿和失败部署，显式结束时只观察，不凭应用名停止服务。停服务、退租、删卷分别执行，采购成本单独记账。M9.1 的租约测试覆盖服务层与模拟驱动。M9.2 的真实适配器和资源管理界面见第 7 节。 |

**数据迁移与回退**　原 `0008` 不变。[SQLite](../../migrations/sqlite/0009_m9_workloads.sql) 在事务内重建约束涉及的表并复制原记录，[PostgreSQL](../../migrations/postgres/0009_m9_workloads.sql) 前向调整约束。逻辑蓝图按名称和版本唯一，允许同版本多个目标制品。新装和带 M8 数据升级均重复运行迁移，检查加密凭据、修订、在途任务、发布绑定与新驱动。SQLite 另查外键完整性。

升级前停止写入，保留原密钥和二进制，SQLite 用 `VACUUM INTO`，PostgreSQL 用 `pg_dump -Fc`。优先用上述路由切换回退。若必须回到旧数据库，在独立位置打开备份或用 `pg_restore` 恢复到新库，核对升级后的任务、账本差额、资源与凭据后再由人工批准切换。禁止原地降级或用旧快照直接覆盖新增交易。离线演练验证 SQLite 备份内的原始修订及迁移版本、PostgreSQL 16.16 恢复库中的连接、余额与表结构。

### 复跑命令

以下命令用 Bash 语法表示环境变量，本轮在 Windows PowerShell 中设置同名变量，竞态测试使用 Linux 容器。在仓库根执行，需本地已有依赖和 `postgres:16-alpine` 镜像。[离线脚本](../../scripts/compute/check-m91.py) 只连本次创建的临时容器，设置 `RELAYMUX_TEST_POSTGRES_DSN` 和 `RELAYMUX_TEST_DEFAULT_DRAIN=1`，依次运行备份恢复演练、`python -I -B scripts/compute/check-workloads.py` 与 `go test -count=1 -timeout=180s ./...`，退出时停止容器。实机测试关闭。

```bash
go test -count=10 -timeout=90s ./internal/compute -run 'TestM9|TestDrain|TestStop'
gofmt -l .
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
python -B -I scripts/compute/check-m91.py
uv run --no-project --with modal==1.7.1 --with fastapi --with httpx python scripts/compute/check-modal-artifacts.py
# 在 Linux 执行
CGO_ENABLED=1 go test -race -count=1 ./...
```

在 `web` 目录执行。浏览器测试通过 `PLAYWRIGHT_CHROMIUM_PATH` 指向本地 Chrome，设置 `PLAYWRIGHT_PORT=18971` 和 `RELAYMUX_COMPUTE_ENABLED=false`。

```bash
pnpm run typecheck
pnpm run lint
pnpm run test:eslint-rules
pnpm run check:loc
pnpm run check:i18n
pnpm run build
pnpm run check:whitelabel
pnpm run test:e2e
```

双平台静态构建与 vet、25 个 Go 包及 Linux race、13 项 Modal 离线检查、前端八项检查通过。Playwright 26 项通过，覆盖中英文、明暗主题、桌面及移动端。Windows 工作区 `gofmt -l .` 列出 107 个仅有 CRLF 差异的文件。用 `core.autocrlf=false` 导出 Git 索引后，257 个 Go 文件的 `gofmt -l .` 输出为空。

## 7. M9.2 实现与离线证据

**2026-12-18 · M9.1 经人工验收 · 基线 `0432ac2` · 本地实现 `d91ec98`**。M9.2 离线通过。本节记录当时的离线结果，后续实机证据见第 10 至 12 节。

| 目标 | 受信任的部署路径 | 离线验证及实机待核对项 |
| --- | --- | --- |
| Modal Serverless | 按 [SDK 1.7.1](https://pypi.org/project/modal/1.7.1/) 和 [ASGI](https://modal.com/docs/sdk/py/latest/asgi_app) 实现[固定入口](../../internal/compute/adapters/modal_app.py)。沿用隔离 Runner，App 名由部署 ID 派生，部署前检查重名。强制 [Proxy Auth](https://modal.com/docs/guide/webhook-proxy-auth)，单个 L4 容器。 | SDK 离线加载、模拟 CLI、Runner 固定摘要、同名拒绝和原 13 个制品通过。按 [Web 请求时限](https://modal.com/docs/guide/webhook-timeouts) 控制流式请求时长。冷启动与边缘认证待实测。 |
| Runpod Serverless | 按 [v2 OpenAPI](https://api.runpod.io/v2/openapi.json) 和 [负载均衡协议](https://docs.runpod.io/serverless/load-balancing/overview) 调用 `/v2/serverless`，`LOAD_BALANCER`，`ADA_24`，0–1 个 Worker，闲置 180 秒。 | 模拟账号、库存、分页、创建、观察和删除。独立推理密钥，校验管理资源和推理域名。地址不一致时返回未确认。真实权限、网络与冷启动待测。 |
| Runpod Dedicated | [Pod](https://docs.runpod.io/pods/connect-to-a-pod) 使用 Secure RTX 4090、60 GB 临时盘、8000 端口 HTTPS 代理。租约控制密钥和各修订的推理密钥分开派生。 | 模拟重复租用、修订绑定、停服务、显式退租和采购账单。停服务保留 Pod。多修订使用同一个 Worker 的独立路径。真实租约、状态和最终账单待测。 |

### 配置、工作流和管理端

- [镜像定义](../../internal/compute/workloads/Dockerfile) 保留 `comfyui`、`vllm` 两个完整目标，新增云端准备使用的 `prepared` 目标。由操作员校验构建来源、依赖、镜像拉取权限和许可后，将两个不可变的 `registry/repository@sha256:…` 引用分别写入 `RELAYMUX_COMFY_IMAGE` 与 `RELAYMUX_VLLM_IMAGE`。账号和推理凭据只经管理端录入。Modal 另设 `RELAYMUX_COMPUTE_MODAL_RUNNER`、`RELAYMUX_COMPUTE_MODAL_RUNNER_SHA256`、`RELAYMUX_COMPUTE_MODAL_BIN`、`RELAYMUX_COMPUTE_PYTHON_BIN`。Runpod 选择明确的数据中心，Serverless 使用独立的调用密钥。缺镜像摘要、平台能力、必要凭据或已审权重时阻断。预检只能证明本地契约和可读远端条件，仍需确认实际拉取和启动。
- [工作流编辑器](../../web/src/apps/admin/ComputeWorkloads.tsx) 接收 ComfyUI API JSON，配置字段映射、类型、上下限、默认值和输出节点。按[七种受信节点的契约](../../internal/domain/workflow.go)拒绝越界、缺失、断连、环、连线类型错误和未许可权重。复制 [SDXL Turbo](../../internal/compute/workloads/sdxl.json) 后可插入 ImageScale 生成 768 × 768 示例。共享环境依赖和版本由服务端固定。附加权重需预置到已审核镜像，`/opt/worker/checkpoints.json` 与 `RELAYMUX_COMFY_CHECKPOINTS` 同步登记文件名到 SHA-256 的映射。Worker 加载时校验 [SDXL](https://huggingface.co/stabilityai/sdxl-turbo/blob/main/sd_xl_turbo_1.0_fp16.safetensors) 或 [Qwen](https://huggingface.co/Qwen/Qwen2.5-0.5B-Instruct/blob/main/model.safetensors) 权重。
- 在管理端验证连接，预检后显式登记，整租另确认操作键和租约。创建部署时选择上个修订或独立实例，按需执行部署、对账、健康检查、未发布试跑。健康检查也可能启动 GPU。显式发布时确认同一模型的替换对象、成本和白名单。SDXL 隐藏且零售价，客户仅能提交映射参数。切回时在仍健康的原部署反向替换，保留旧任务轮询和结算，确认后再排空停止。已停止的服务不能直接切回。
- [通用 Worker](../../internal/compute/workloads/relaymux_worker.py) 使用固定回环地址访问 [ComfyUI](https://docs.comfy.org/development/comfyui-server/comms_routes) 和 [vLLM 0.10.2](https://docs.vllm.ai/en/v0.10.2/serving/openai_compatible_server.html)。图片通过现有 Poller 和媒体托管返回，文本直接转发 SSE，最终 usage 由原账本结算。首批每个 Serverless 目标限单 Worker。图像结果、执行去重表和 Pod 修订注册驻留在 Worker 进程，重启可能中断任务。网关持久化操作意图和客户幂等记录，远端状态不明时须对账，禁止自动重发或重复结算。当前未验证 Worker 重启后的实机恢复能力。

### 本轮复跑

复用第 6 节的双平台 vet、`check-m91.py`、Modal 13 项检查、Linux race 和 `web` 八条命令。隔离 PostgreSQL 16.16 设置 `RELAYMUX_TEST_POSTGRES_DSN`，验证备份、升级与独立恢复。SQLite、PostgreSQL、25 个 Go 测试包、Linux race、双平台静态构建与前端八项通过。Playwright 26 项通过，含关闭 compute 时中英文、明暗、桌面和移动端工作流编辑。Windows 工作区 `gofmt -l .` 列出 107 个仅有 CRLF 差异的文件，按 LF 导出索引 269 个 Go 文件未格式化数为 0。

```bash
go test -count=1 -timeout=90s ./internal/compute ./internal/api -run 'TestM92|TestModalDriverMock'
go test -count=1 -timeout=30s ./internal/compute -run TestM92Runpod
uv run --no-project --with modal==1.7.1 --with fastapi --with httpx python -I -B scripts/compute/check-m92.py
RELAYMUX_M92_LIVE=0 python -I -B scripts/compute/probe-m92.py  # 预期拒绝，退出码 1
```

[Worker 离线测试](../../scripts/compute/check-m92.py)覆盖 SDK 加载、共享环境、流式转发和实机探针。Python 与 Go 分别用本地 HTTP 对端等待首内容确认后才发送结束事件，检测整段缓存。管理端 API 测试覆盖预检不写入、重复登记、试跑、显式发布、拒绝整图覆盖、幂等派发、签名媒体取回和冻结清零。Runpod 负例先复现对账忽略返回地址异常，再验证异常时不返回凭据。在 `d91ec98` 离线阶段未连接真实云账号，未上传镜像、下载权重或申请 GPU。本机无 `python:3.11-slim-bookworm` 基础镜像缓存，离线未构建 GPU 镜像，未运行真实 ComfyUI 或 vLLM 模型。

### 云端 CPU 准备与复用

同一启动镜像供 CPU 和 GPU 使用。CPU 分别在目标云按固定提交从 Hugging Face 直取 [SDXL](https://huggingface.co/stabilityai/sdxl-turbo/tree/71153311d3dbb46851df1931d3ca6e939de83304) 与 [Qwen](https://huggingface.co/Qwen/Qwen2.5-0.5B-Instruct/tree/7ae557604adf67be50417f59c2c2f167def9a775)，不从本机中转模型。只下载清单内的文件，流式写入以 SHA-256 区分的目录，校验长度与摘要。已存在的文件若校验失败则阻断，禁止静默覆盖。完整分片可复用，单文件断点续传和任意本地模型导入未实现。

- [CPU 任务](../../internal/compute/workloads/prepared.py)在目标云 CPU 的临时盘用 [ComfyUI](../../internal/compute/workloads/comfyui.lock) 和 [vLLM](../../internal/compute/workloads/vllm.lock) 的版本及 wheel 哈希清单安装依赖，锁定 ComfyUI 源码提交与压缩包摘要。只向卷写独立的只读用途数据文件和运行环境归档。归档包含可执行依赖，受信任的摘要仅来自本次 CPU 进程，保存在卷外。GPU 在本地临时盘重新校验后安全解包，不直接从可写卷导入 Python。权重只在挂载路径校验，GPU 无需联网拉模型。
- [Modal Volumes](https://modal.com/docs/guide/volumes) 使用独立的新卷，CPU 提交，复核和 GPU 只读挂载。按 [Runpod v2](https://api.runpod.io/v2/openapi.json) 使用单独的 [Global Volume](https://docs.runpod.io/storage/globalvolume/overview)，Serverless 和 Pod 均映射至 `/runpod-volume`。该卷不保证文件锁、原子改名或即时可见，不能直接部署 Python 虚拟环境。网关只挂载预先核准的卷，不能接收用户提供的挂载路径、镜像、命令和下载地址。第 12 节已验证 CPU Pod 挂载全局卷，准备阶段未分配 GPU。
- 网关仅在配置 `RELAYMUX_PREPARED_DIR` 时强制启用。指定仓库外的绝对目录，限制为操作员可写、网关只读。两项镜像配置指向同一份经核准的轻量镜像摘要。Runpod 连接用只读 registry ID，Modal 连接用只读 Secret 名称。固定 Runner 1.2.1 的实际文件 SHA-256。部署前在目标系统核对文件内容和摘要，旧版摘要不可沿用。缺失或过期的 CPU 结果、镜像或账号不符、卷不可见、运行环境或权重不匹配均阻断预检、登记及新的租机或部署。续验时间不进入修订摘要。卷和归档改变时须登记新修订。存量无卷配置及 M8 兼容入口保留。
- [准备工具](../../scripts/compute/prepare-m92.py)为独立操作员命令，仅允许已批准直连的隔离环境。禁止代理必选连接使用。操作员经安全环境注入 Modal 部署凭据或 Runpod 管理凭据，不传给 GPU。先运行一次构建，再用该次输出的 `--archive` 在新 CPU 工作进程复核，无额外源站下载才签出 15 分钟有效的本地记录。相同运行号拒绝重复执行。失败保留 `.claim` 与未决标记，核对远端及账单后才能解除。并发运行只允许一个写入者。验后变动不能仅靠时间戳发现，GPU 启动时必须复验。不要与其他写入者共享验收卷。
- 沿用旧系统在云端准备、提交卷、加载权重的职责划分。只读核对 Wanflux `c6591bd` 的 H3、Qwen 和 YuE2 下载行为，未引入其代码、配置、状态或身份。未启用 GPU 快照或 FlashBoot。本次仅覆盖两套固定运行环境，不推断其他 11 项的适配情况。

下例展示命令形态。新一轮测试需单独批准。Modal 的 CPU 函数通过 `serialized=True` 传输，操作端与轻量镜像须同为 Python 3.11。先在隔离环境安装 `modal[api-proxy-support]==1.7.1`，将 `PYTHON311` 指向该解释器。上传镜像、登记拉取凭据及建卷前，先离线核验解释器与 SDK。后续核验私有镜像可见性及拉取权限。Runpod 额外提供 `--region` 和 `--flavor`，Modal 不传。复核选用不同运行号，后续只在必要时重新复核同一个已知摘要。

```bash
set -e
"$PYTHON311" -I -B -c 'import sys, modal; sys.exit(0 if sys.version_info[:2] == (3, 11) and modal.__version__ == "1.7.1" else 1)'
docker build --target prepared --platform linux/amd64 -t "$LOCAL_IMAGE" internal/compute/workloads
# 已配置 RELAYMUX_M92_LIVE=1 和 RELAYMUX_PREPARE_EGRESS=direct 时才允许发起 CPU 作业
extra=()
if [ "$PLATFORM" = runpod ]; then extra=(--region "$REGION" --flavor "$FLAVOR"); fi
"$PYTHON311" -I -B scripts/compute/prepare-m92.py --approved-isolated-test --direct \
  --platform "$PLATFORM" --run "$BUILD_RUN" --connection "$CONNECTION_ID" --image "$PIN" \
  --volume "$VOLUME" --registry "$PULL_REF" --engine "$ENGINE" --directory "$RELAYMUX_PREPARED_DIR" "${extra[@]}"
"$PYTHON311" -I -B scripts/compute/prepare-m92.py --approved-isolated-test --direct \
  --platform "$PLATFORM" --run "$VERIFY_RUN" --connection "$CONNECTION_ID" --image "$PIN" \
  --volume "$VOLUME" --registry "$PULL_REF" --engine "$ENGINE" --directory "$RELAYMUX_PREPARED_DIR" \
  --archive "$ARCHIVE_SHA256" "${extra[@]}"
```

## 8. 验收 A 预算与回收方案

2026-12-18 的[首轮](#10-验收-a-首轮实测)和[第二轮](#11-验收-a-第二轮实测)分别获批。每轮允许上传隔离私有镜像、创建及清理两个临时测试卷。用户追加批准[第三轮](#12-验收-a-第三轮实测)在原总预算内先对账再重试，复用本轮两个新卷和私有镜像。三轮合计不超过 5 美元，均已停止。实际复核次数和预算计算调整见第 12 节。剩余预算不构成重试授权。

**总支出上限 5 美元，总计最多 80 GPU 分钟，单个计算资源从创建起最多 20 分钟。** 仅在同一模型切换时短暂并行两个目标。开始前检查账号可见的实际报价、费用限额、镜像权限、配额和回收权限。单价超过下表保护价、无独立凭据、无可验证的预算控制或无法清理时均不启动。授权范围仅限测试账号和本次新建的资源。若需上传制品，须一并明确批准隔离镜像仓库及其可见性，禁止公开源码、凭据或测试数据。Git 不推送。

| 顺序与测试 | GPU 和资源上限 | 报价参考 | 预算保护价 |
| --- | --- | --- | --- |
| Modal SDXL | L4 24 GB × 1，20 分钟 | [Modal](https://modal.com/pricing) $0.000206/秒 | $0.2472 |
| Runpod Serverless SDXL | ADA_24，RTX 4090 24 GB × 1，20 分钟 | [Runpod](https://www.runpod.io/pricing) 参考 $1.34/小时 | $1.50/小时，即 $0.50 |
| Runpod Secure Pod SDXL 与缩放工作流 | RTX 4090 24 GB × 1，共享一个 Pod，20 分钟 | [Runpod](https://www.runpod.io/pricing) 参考 $0.89/小时 | $1.50/小时，即 $0.50 |
| Modal vLLM 普通文本与 SSE | L4 24 GB × 1，20 分钟 | [Modal](https://modal.com/pricing) $0.000206/秒 | $0.2472 |

**费用分配。** GPU 参考约 $1.24，保护价合计 $1.4944。另分配云端准备 $0.65、卷存储及请求 $0.80、GPU 侧 CPU 和内存、磁盘、镜像、媒体与出站合计 $1.05。合计 $3.9944，保留 $1.0056 处理回收和延迟费用。

- Modal 准备与复核共至多 4 次，单次最多 2 物理核、8 GiB、20 分钟，依[公开价格](https://modal.com/pricing)约 $0.211。Runpod 至多 3 次，每次最多一台 4 vCPU Secure CPU Pod、50 GB 临时盘、20 分钟，按 $0.40/小时封顶，共 $0.40。数据中心优先 US-IL-1，库存不足才用 EU-RO-1。只读报价时满足条件的 CPU 在 EU-RO-1，cpu5c 为 $0.14/小时。不得自动换机或重试。
- 只申请本次新建一个 Modal Volume v2 和一个 Runpod Global Volume，分别预计不超过 32 GiB、20 GB，按实际占用、剩余免费额度及请求费用复核。允许的存续期为本次窗口内最多 3 小时，准备失败提前回收。Modal 可能在删除后继续计量最多 4 天。Runpod 前 100 GB 存储额度按账号共享，读写另计。禁止动已有卷。私有仓库只上传轻量启动镜像，禁止共享写入凭据。准备前先确认独立包的删除路径，无法清理则阻断。

准备顺序为先构建三份环境（Modal 两份，Runpod 一份），再按 GPU 测试顺序及时复核。两种 Runpod 模式共享一份归档和同一份 SDXL，按需多做一次 CPU 复核。每次复核要求 `downloaded=0`。CPU 阶段不得分配 GPU。单次复核失效、达到次数或时间上限时停止，不放宽检查。CPU 作业使用运行号登记，独立核查费用和清理。按卷归属登记供应商、区域、连接、名称、创建回执和实际 ID，禁止猜测或复用已有同名资源。

报价与计费粒度以启动时测试账户为准。每分钟复核用时和费用，按已发生费用与尚未出账的用量估算。累计预计达 $4 或单个计算资源到第 15 分钟即停止新请求并开始清理，预留至少 5 分钟。禁止扩大规格、开第二个同类实例或自动重试。限时和预算是操作约束，供应商延迟计费仍可能造成尾款。Pod 使用 `RELAYMUX_POD_LIFETIME=20m` 添加平台定时停止保护，仍须显式退租。

### 取证顺序

1. 先在隔离环境构建并检查轻量镜像，按第 7 节分别完成两个引擎的 CPU 构建与复核，确认重复加载不再从源站传输，记录依赖、权重和镜像摘要，验证只读账号权限、调用密钥作用域、Runner 和出站策略。使用独立数据库、媒体桶前缀、测试白名单及新虚拟密钥。只在回环网关 `127.0.0.1:18979` 操作。测试会话和客户密钥由环境变量 `RELAYMUX_A_SESSION`、`RELAYMUX_A_KEY` 注入，禁止写入文件和日志。旧会话授权无效。
2. 三个 SDXL 目标使用同一蓝图名称、版本、工作流、权重清单、模型 ID 及请求参数。逐个登记、部署、检查、试跑，人工显式发布。对每个活动目标单独执行一次[探针](../../scripts/compute/probe-m92.py)，传入登记时核对的摘要。下例仅在批准后使用。`TARGET` 依次为 `modal`、`lb`、`pod`。`RUN_ID` 取本次小写字母数字和短横线标识，同次重试不换键。保存部署、任务、蓝图和环境摘要、PNG 校验和、尺寸及目视检查结果。

```bash
RELAYMUX_M92_LIVE=1 python -I -B scripts/compute/probe-m92.py --approved-isolated-test \
  --target "$TARGET" --run "$RUN_ID" --model "$MODEL" --blueprint "$BLUEPRINT"
```

3. 在相邻目标均可用时，另发在途任务，显式替换路由，核实旧任务媒体和结算、新任务归属，反向发布切回再恢复目标。探针单次测量时保持路由稳定。`resize` 目标另用缩放示例的模型和摘要，复用原 Pod，确认 768 × 768 PNG。`text` 目标用独立 vLLM 模型和摘要，核对普通文本、多个非空内容分片、首内容比结束事件早逾 20 毫秒、`[DONE]` 和最终 usage。探针不创建资源、不改路由、不代替人工切换和账本复核。
4. 逐笔核对客户请求、白名单、零售价或文本扣费、重复请求、冻结归零及独立采购账单。任一条件失败或证据不全均保留 A 未通过，禁止开始 M9.3。

### 成功或失败均执行的清理

- 按本次运行清单逐一关闭测试准入、排空并确认任务和媒体落账。超时或结果不明先对账并告警，保留未确认状态和资源标识。禁止重复创建或把停机请求直接当作已回收。
- 确认 Modal 应用停止、活跃容器归零，仅撤销本次创建的代理令牌及 Secret。核实 Runpod Endpoint 的 ID 与名称后删除并再次查询。逐个停掉 Pod 上的修订，确认无其他用户后显式终止本次 Pod，复查远端消失或已终止。按本次记录逐个确认 CPU 任务退出、Pod 终止和临时盘回收，核对新卷的归属、ID、名称、所有挂载和使用者。确认无使用者后独立删除本次两个新卷，复查 GET 和清单。禁止级联删除，禁止按同名猜测所有权。
- 复核临时磁盘、容器、镜像仓库、测试媒体和令牌残留。只处理获批的本次测试对象。即时和 24 小时后复查资源清单、供应商账单和余额差额，Modal 涉及卷尾款时第 4 天再查，记录未结费用。异常时停止后续测试并汇报，禁止改动既有资源或生产路由。

## 9. M9.2 增补证据 · 2026-12-18

**验收 A 未通过，实机步骤待修订方案批准。** 基线 `ff4c301`，私有镜像引用 `b05937b`，云端准备实现 `a84e73e`。本轮主机为 Windows，临时测试使用容器和独立数据库，未连接生产。开发改动与检查均在 `work/m9-multicloud`。

| 范围 | 结果和限制 |
| --- | --- |
| 账号与镜像 | 前一轮已验证两家管理凭据与只读拉取引用，临时引用登记后已移除，Runpod 推理密钥没有管理权限。曾向隔离私有 GHCR 路径上传部分层，未发布 manifest。2026-12-18 18:22（UTC+8）读取测试包返回 404。对未完成会话取消请求返回 405，无法确认服务器已回收全部未引用层。未上传本轮轻量镜像。 |
| 费用与余留 | 相对 17:46（UTC+8）的基线，18:22 只读复核 Modal 计量与账单差、Runpod 余额差均为 0 微美元。Modal 应用、活跃容器、Secret 均为 0，另有 1 个非本次卷，未读卷内容、未作变更。Runpod 的 Pod、Endpoint、仓库凭据引用、全局卷和网络卷均为 0。未申请云端 CPU 或 GPU、未创建测试卷。未取得最终延迟账单。清理本机本轮大型归档、分层文件及两套完整镜像标签，保留轻量镜像和复核记录。未清理共享 Docker 构建缓存。 |
| 契约与回归 | 先加失败用例，暴露缺失的 CPU 准备入口与网关检查。准备记录绑定连接、引擎、镜像、卷、权重与归档。验证数据损坏、归档变更、错绑、过期、重复操作、异地跳转拦截、超价拒绝和模拟 CPU Pod 失败清理。同一内容第二次读取的下载次数增量为 0。测试使用小文件，只覆盖固定模型清单。 |
| 构建与启动 | 两个旧完整镜像在本机构建成功，未压缩分别约 8.32 和 10.95 GB。新启动镜像以 `docker build --network none --pull=false --platform linux/amd64 --target prepared` 使用本地基础层构建，129,409,535 字节，镜像配置摘要 `424c991e49d284be0c052896cbf9c2345f48c8fc758fe4de9bbe3137d6ea8564`。这不是仓库 manifest 摘要。单独验证禁网环境下 SDXL 的 1 个、Qwen 的 7 个模拟文件挂载。 |
| 引擎 | 用已安装的完整镜像依赖作为本机还原样本，不含模型权重。轻量镜像解包后，ComfyUI 0.3.65 通过 CPU 启动检查，系统和节点接口返回 200，七个节点及 bicubic 可用。vLLM 环境的临时归档首次超过本地封装器 330 秒等待上限，确认容器写完并复核摘要后使用同一份归档。恢复后导入 vLLM 0.10.2、PyTorch 2.8.0 成功。 本机测试容器缺少 CUDA 驱动，两个环境里 vLLM 的 `--help` 均停在设备检测，使用测试设备类型只验证了 CLI 参数解析。尚未验证云端依赖安装、模型加载、实机增量流和跨修订切换。 |
| 自动化 | 第 6、7 节所列命令复跑通过。Go 25 个测试包，SQLite 和隔离 PostgreSQL 16.16 真实升级、恢复，双平台 vet 和静态构建，13 个 M8 制品，5 项 M9.2 Worker 检查，6 项准备与故障注入检查。Linux 竞态首次额外指定 180 秒导致 API 包超时，使用 `CGO_ENABLED=1 go test -race -count=1 ./...` 重跑全部通过，API 包 218.615 秒。Windows 工作区 `gofmt -l .` 列出 107 个仅 CRLF 差异的文件，按 LF 检查索引 271 个 Go 文件为 0。前端八项通过，30 个浏览器测试含四项模拟准备回执的中英文、明暗和移动端检查。 |

额外复跑命令如下。首条同时由 `check-m91.py` 调用。平台命令均为离线测试，实机开关默认关闭。

```bash
python -I -B scripts/compute/check-prepared.py -v
go test ./internal/compute -run 'TestM92Runpod|TestPrepared|TestModalDriver' -timeout=125s -count=1
uv run --no-project --with modal==1.7.1 --with fastapi --with httpx python -I -B scripts/compute/check-m92.py
docker build --network none --pull=false --platform linux/amd64 --target prepared -t worker:prepared internal/compute/workloads
(cd web && pnpm run test:e2e --grep 'prepared asset receipt')
```

## 10. 验收 A 首轮实测

**2026-12-18，北京时间。基线 `1204415`，A 未通过，GPU 0 分钟。** 操作端用 Python 3.13.18 运行 Modal SDK 1.7.1，轻量镜像为 Python 3.11。Modal 在注册序列化的 `modal_stage.<locals>.prepare` 函数时返回 `InvalidError`。未进入准备函数，未生成可用于部署的回执。按第 8 节终止，未自动重试。

| 时间 | 实测与复核 |
| --- | --- |
| 18:38:39 起 | 保存隔离账户计量、账单与余额基线。只读报价为 Modal L4 $0.74/小时，Runpod EU-RO-1 的 4 vCPU $0.14/小时。登记的两端拉取引用只含只读权限。私有镜像共 7 层，压缩层合计 48,705,055 字节。匿名拉取返回 401，授权读取清单并核对摘要通过。 |
| 18:42:11 | 隔离回环网关的四项缺失准备回执检查均被阻断，未创建计算资源。 |
| 18:44:01 至 18:44:20 | 新建一个 Modal Volume v2，卷 ID 的 SHA-256 前 16 位为 `42159928e91d2fc5`。18:44:05 发起 `a92cbf-mo-co-build`，15 秒后失败。约束为 1 至 2 核、2 至 8 GiB、单容器、重试 0 次。未启动 Runpod 准备，也未建 Runpod 卷。 |
| 18:44:46 至 18:54:24 | 关闭网关、临时媒体服务和费用监测，确认本地端口 18979、18980 均无监听。Modal 应用 `stopped`，任务、活跃容器、Sandbox 均为 0。本轮卷为空，核对名称与 ID 后单独删除。首次即时清理检查未确认，未重复删除。18:47:42 独立清单确认消失，18:54:24 禁止创建的按名查询返回 `NotFoundError`。一个既有卷保留。 |
| 拉取凭据与镜像 | Modal Secret 和代理令牌均为 0。Runpod 仓库引用删除返回 204，复查仓库引用、Pod、Endpoint、Global Volume 和 Network Volume 均为 0。经用户确认删除本轮独立私有包的唯一版本，原账号查询由 200 变为 404。本地保留轻量镜像与核查记录。 |
| 费用 | 18:43:45 至 18:47:21 共 5 次采样，18:48:11 和 18:53:12 另行复查。相对基线，Modal 计量差、已出账差及 Runpod 余额差均为 0 微美元，Runpod 当时费率为 0。[GHCR 容器存储及传输](https://docs.github.com/en/billing/concepts/product-billing/github-packages)按当时免费政策计。当前可见合计 $0.00，未确认最终尾款。两轮的延迟账单复查时间合并至第 11 节。若设备或授权不可用，保留未核实状态。 |

镜像清单摘要为 `sha256:924549266a4acd78f89efc8ac7cd656f7437f9027622a0e6896342a86eb980af`。本地镜像配置摘要为 `sha256:424c991e49d284be0c052896cbf9c2345f48c8fc758fe4de9bbe3137d6ea8564`。

**未验证项。** 云端依赖安装、Hugging Face 权重下载与零重复下载复核、三个目标的 SDXL 推理（0/3）、第二工作流、vLLM 文本与增量流、修订切换与回退、旧任务媒体和账本结算均未取得实机证据。没有发布或切换生产路由，M9.3 继续关闭。

**离线修复 `68f39bc`。** 先复现 Python 3.13 越过本地检查触发模拟提交，再将版本检查移到写运行记录和调用 Modal 之前。3.13.18 实际命令行以退出码 1 拒绝，目录无新增文件。Runpod 路径保持独立。3.11.15 下使用本地模拟卷和 SDK 完成构建、复核两种函数的序列化与反序列化。未重新提交云端函数。

在 Python 3.11.15 与 3.13.18 各自的隔离环境（Modal 1.7.1、FastAPI 和 httpx）分别执行前两条命令，7 项准备与 5 项 Worker 测试均通过。另复跑双平台 vet、13 个 M8 制品及 25 个 Go 测试包，含隔离 PostgreSQL 16.16 升级与恢复、SQLite 回归。Windows 工作区 `gofmt -l .` 列出的 107 项均只有 CRLF 差异。此次只改操作脚本、回归和文档，Linux race 与前端全套检查沿用第 9 节记录。

```bash
python -I -B -X utf8 scripts/compute/check-prepared.py
python -I -B -X utf8 scripts/compute/check-m92.py
gofmt -l .
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
uv run --no-project --with modal==1.7.1 --with fastapi --with httpx python scripts/compute/check-modal-artifacts.py
python -B -I scripts/compute/check-m91.py
```

## 11. 验收 A 第二轮实测

**2026-12-18，北京时间，基线 `5b49196`。A 未通过。** 首轮的版本问题已在实机验证中消除。隔离控制端 Python 3.11.15、Modal 1.7.1，Linux/amd64 镜像 Python 3.11.18。独立临时目录、SQLite、回环网关及私有测试媒体存储。匿名媒体请求返回 403。两端账号校验通过，Runpod 推理密钥访问管理接口返回 403。未提供准备回执的四项预检全部被拒绝。

### CPU 构建与跨进程复核

| 启动时间 | 云端 CPU 任务 | 用时 | 从模型源下载的字节数 | 结果 |
| --- | --- | ---: | ---: | --- |
| 19:00:40 | Modal ComfyUI 构建 | 200 秒 | 6,938,081,905 | SDXL Turbo 文件摘要与清单一致 |
| 19:04:23 | Modal vLLM 构建 | 236 秒 | 999,586,347 | Qwen 权重、配置与分词文件校验通过，尚未独立复核或推理 |
| 19:09:10 | Runpod ComfyUI 构建 | 286 秒 | 6,938,081,905 | 挂载 Global Volume，未分配 GPU，退出后 Pod 清单为空 |
| 19:14:08 | Modal ComfyUI 复核 | 30 秒 | 0 | 新进程只读挂载，权重与归档复验相符 |
| 19:14:51 | Runpod ComfyUI 复核 | 109 秒 | 0 | 新 CPU Pod 挂载同一卷，复验相符，退租已确认 |

运行号前缀 `b2b648-`。先按第 7 节执行 `prepare-m92.py` 的三次构建，再带各自的 `--archive` 复核 SDXL。两云各从 Hugging Face 拉取一次同一份权重，在本云的独立进程中复用。Runpod 两台先后运行的 CPU Pod 均为 EU-RO-1 的 cpu5c，4 vCPU、50 GB 临时盘，单价 $0.14/小时，账号观测费率 $0.147/小时。CPU 规格在 US-IL-1 无库存。[Runpod v2 的 CreatePodRequest](https://api.runpod.io/v2/openapi.json) 允许 CPU Pod 挂载 Global Volume，本轮已验证挂载、写入和再次读取。

| 校验对象 | SHA-256 |
| --- | --- |
| 独立私有包清单 | `d3423163cf6cde5a476e40b1ec8145446e79a7680f2a4ca32ddffaf946015186` |
| SDXL Turbo 权重 | `e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26` |
| Modal ComfyUI 归档 | `a34dd5e5fb6b8fb3a003ea482d1ee7ea6ccf9e5d9399d24e15e88f946ff4a7b9` |
| Runpod ComfyUI 归档 | `7ecd0136b31c51b7b15983b254fba75cbd03e2f973bdcc573934054f83d300c3` |
| Modal vLLM 归档 | `de66ee4bc6ed3cfddd53d3d54b3fe894c8b218ab3a6d3ca574c533c99e6e86ba` |
| 三个 SDXL 目标的蓝图 | `fdbba7d3f9bd978993bfb779510b5abc590531b4db79b71ce59f794ac75c31fd` |
| 三个目标及缩放示例的逻辑运行环境 | `5f661102c6224fa6fbde015c6b6a57913e5887895ce40e00aa4b20f833bbb8fc` |

私有包匿名拉取返回 401。重新上传后的清单摘要与首轮不同。按新摘要拉回后，镜像配置及七层解压摘要与原镜像一致，部署绑定本轮清单。19:15:08 至 19:17:16 登记 Modal L4、Runpod Serverless ADA_24、Runpod Dedicated RTX 4090 三个目标及第二个缩放工作流。Runpod GPU 目标均选 US-IL-1。SDXL 逻辑摘要相同，缩放工作流有独立蓝图，四个制品摘要各不相同。

### 部署、对账与回收

- 19:17:21 申请首个 Modal Serverless L4 目标。19:17:41 网关返回 502。Windows 隔离网关启动了本地 Python Runner 1.2.0。Modal 已接受部署，但 Runner 用 GBK 输出含 U+2713 的成功日志时抛出 `UnicodeEncodeError`。网关误将任务记为 `failed`，实际应用为 `deployed`。仅请求一次部署，未重复提交、试跑、发布或调用推理。
- 19:18:25 主动对账恢复远端应用 ID。核对部署派生名称、ID 和零任务后，19:18:46 排空停机成功。复查应用 `stopped`，活跃任务、容器和 Sandbox 均为零。未观察到 GPU 容器，无法据此确认最终 GPU 账单。
- 19:18:59 Runpod 临时卷删除返回 204，按 ID 回查返回 404。19:19:31 删除本轮 Modal 卷，删除前共 25,381,108,892 字节，19:20:02 按名查询返回 `NotFoundError`。两卷 ID 的 SHA-256 前 16 位分别为 `dec19a0dbbd22cdb` 和 `218a8398c15bbe7d`。保留原有 Modal 卷。19:20:08 网关与临时媒体服务关闭，端口 18979、18980 无监听。
- Modal 本轮应用均已停止，Secret、代理令牌、活跃容器归零。Runpod Pod、Endpoint、两种卷和仓库凭据引用清单均为空。用户手动删除本轮私有包，经同账号鉴权复查返回 404。本地保留轻量镜像与核查记录。
- 19:00:23 至 19:20:06 共 25 次费用采样，最大间隔 52 秒。相对 18:38:39 的两轮共同基线，19:22:59 复核 Modal 计量增量 10,462 微美元、已出账增量 0，Runpod 余额减少 14,806 微美元、当前费率 0。已观察到的账单与余额净支出合计 **$0.014806**。含未抵扣的 Modal 计量合计 **$0.025268**。供应商分项明细当时尚未返回，暂不能逐作业分摊。12 月 19 日及 22 日 19:25 已安排在本机各只读复查一次，最终费用待核实。

**仍无实机推理证据。** SDXL 0/3，第二工作流仅登记。vLLM 独立复核、普通文本与增量流、在途任务、修订切换与回退、媒体取回及账本结算未执行。未修改生产路由，M9.3 未启动。

### 回归与下一轮前置检查

`3879ee5` 将 [Runner](../../scripts/compute/relaymux-modal-runner.py) 升至 1.2.1。Go 与 Runner 的管道固定读写 UTF-8 JSON，输出错误不再被捕获为确定的部署失败。响应缺失时 Go 对变更操作要求先对账。本轮文件 SHA-256 为 `49f246086443c46e6fd64c5b770550111b5e86571ac149cd6f064120f15a3264`。新一轮如获批准，建议用隔离 Linux 网关和 Python 3.11 Runner，核对部署文件摘要后重新准备测试卷。此次没有使用修复版再次向云端提交。

[回归](../../internal/compute/modal_driver_test.go)在 Windows 与无网络的 Linux/amd64 容器内强制 Runner 继承 GBK 管道，修复前均复现中文输入解码失败和成功日志编码失败。修复后两项均通过。使用真实 Go 驱动、Python Runner 与模拟 Modal CLI。Windows 使用下列首条命令。Linux 将测试二进制与 Runner 按仓库目录结构放入只读挂载，在 `internal/compute` 下执行第三条命令。

```bash
go test -count=1 -timeout=150s -run '^TestModal(RunnerProxyFailClosedZeroDirectConnectAndAllowlist|DriverMockCLIRoundTripAndSecretScrub)$' ./internal/compute -v
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -o compute.test ./internal/compute
./compute.test -test.v -test.timeout=120s -test.run '^TestModal(RunnerProxyFailClosedZeroDirectConnectAndAllowlist|DriverMockCLIRoundTripAndSecretScrub)$'
```

另复跑第 10 节的格式、双平台 vet、13 个旧制品和 `check-m91.py`，25 个 Go 测试包、SQLite、PostgreSQL 16.16 升级与恢复通过。107 个格式提示均仅涉及 CRLF。未重跑完整 Linux race 和前端套件。没有推送、合并或修改生产。

## 12. 验收 A 第三轮实测

2026-12-18，北京时间。用户授权在所有轮次合计 $5 内对账后修复重试，同一轮复用镜像和两个临时卷。第 8 节的 $4 停止线、单资源 15 分钟停止新请求、20 分钟硬上限和 80 GPU 分钟总量保持不变。只使用隔离账号、回环网关、临时 SQLite 和独立媒体存储。网关与 Modal Runner 1.2.1 部署在 Linux 容器，Windows 主机用 Python 3.11.15 操作云端 CPU 准备，双方 Modal SDK 均为 1.7.1。

### 复用与修复

- 基线 `d68c936`。新私有清单 `sha256:d3423163cf6cde5a476e40b1ec8145446e79a7680f2a4ca32ddffaf946015186`。19:31:04、19:37:49 分别创建 Modal 和 Runpod 卷，ID 的 SHA-256 前 16 位为 `72e5a39b4b1d03fd`、`afbf0dff51d7b2ce`。首次预检对四种缺少回执的请求均拒绝分配。
- 20:03:58 提交 Modal SDXL 部署，20:04:16 网关确认成功。容器首次导入时仅发现两个依赖对象，平台下发了三个。20:04:58 排空停机，20:07:16 复查应用停止、任务为零并清理推理凭据。此部署没有完成推理。
- `d6eca70` 先在 `Checks.test_modal_sdk` 只用函数配置重新导入模块，复现 `/rm-volume` 丢失，再将只读卷名加入函数配置，保持拉取凭据隔离。重建 Linux 网关后两个测试连接 ID 变更。核对原卷 ID、名称、构建记录、镜像和引擎后，按新连接写入原构建的候选摘要。旧回执未复制或延期，新回执由独立 CPU 复核签出。

| CPU 环境 | 首次构建秒数 | 源站下载字节 | 归档 SHA-256 |
| --- | ---: | ---: | --- |
| Modal ComfyUI | 203 | 6,938,081,905 | `9c618dfda68dc9f0e9df132d7ba2eb862987e6243ae9514f7e2c65a055f0c847` |
| Runpod ComfyUI | 801 | 6,938,081,905 | `3d5339fb9d0562df33c5891ad297510756669b82012dbf5ec89493c15a88a691` |
| Modal vLLM | 172 | 999,586,347 | `4b1cbe7a75d97cc5398d202643794ac53e4ea37119952e5b0d18b6924f39ee3e` |

首次 ComfyUI 复核用时分别为 27 秒和 715 秒，两边新增下载均为 0。Runpod 的 CPU Pod 位于 EU-RO-1。

### 实机路径和异常

- 新网关先后在 Runpod、Modal 复核 SDXL，用时 460、33 秒。第二次 Modal 应用部署成功，挂载检查报错。应用于 20:18:46 停止。用 vLLM 的 CPU 只读复核观察到 `/rm-volume` 是指向 `/__modal/volumes/` 下独立挂载点的符号链接。复核 25 秒。适配器修复 `e41aed2` 只接受预定目录及其平台挂载，通用代码不放宽其他符号链接限制。Linux 网关使用本次编译的程序重启，保留测试数据库。
- 20:21:40 Modal L4 修订 2 部署成功，20:23:26 健康，20:23:44 管理试跑返回 512 × 512 PNG。启动耗时 104.9 秒。隔离站点初始化 USD 基准币、零售显式零价及单独采购价格后才允许发布。白名单虚拟密钥通过 `/v1/images/generations` 发起请求，经过任务轮询和 `/v1/media/` 取回。20:35:38 提交排空，初始为待对账，20:36:06 确认停止。
- 紧接试跑以相同参数调用，ComfyUI 记录 0.00 秒执行，任务 `tsk_425216c33bca706947ee10c2` 返回 `media_job_failed`，扣费 0。独立对照请求换种子后成功，再提交标准输入成功。离线复现不同请求共享 SaveImage 前缀，已取回的输出会被清理。这与缓存复用旧路径的假设相符，尚未在云端对照确认。修复 `7f58ff3` 仅为每个新任务分配独立的输出前缀，同一请求 ID 仍去重。云端按批准复用已上传的镜像，尚未实测此修复。三个标准探针参数保持一致，额外试跑与切换任务使用独立输入。
- US-IL-1 的 Serverless 修订 3 在 20:25:41 部署成功，端点限制为 0 至 1 个 Worker。平台完成镜像拉取，Worker 持续 `THROTTLED`，[Runpod 的定义](https://github.com/runpod/docs/blob/main/serverless/workers/overview.mdx)为等待可用算力。健康检查多次超过 115 秒，未发起推理。20:36:35 删除，20:36:37 清单为空且按 ID 返回 404。
- Runpod 再次复核 306 秒。20:42:19 起通过租约申请 US-IL-1 的 Secure RTX 4090，GPU $0.89/小时，账号费率 $0.898/小时。重复同键申请返回同一租约，远端仅一台 Pod。20:45:13 确认就绪。首次部署预检因新卡库存不可用拒绝，确认未发起部署、已有 Pod 可用、目录恢复后以相同键完成。回归测试复现新卡售罄影响已租 Pod 以及同键查询，`9a19b18` 改为查询已有租约，部署前核实其归属、状态与镜像，申请新卡仍校验库存。实机用的是修复前版本，修复经模拟库存耗尽回归。
- 20:45:50 同一租约上三个服务均健康。Pod 首次试跑在 480 秒超时，网关记录失败，ComfyUI 实际在 536.39 秒后结束。确认执行结束再用不同输入试跑成功。真实健康通过不代表首张图能在超时前交付。第二工作流增加 `ImageScale` 并接回 `SaveImage`，无需修改驱动和推理代码。
- 同一 Pod 上的修订 4 和 5 完成两轮显式正向切换、反向回退。每次切换前的旧任务为 `queued`。8 个任务分别核验原路由、供应商、托管 PNG 和唯一 usage，4 次重复提交均返回原任务 ID。第一次回退的账户级断言与缩放任务重叠，短暂仍有 1,000 微单位冻结，2 秒后归零。排除并行任务后整轮复测通过。20:56:05 停一个服务后租约仍为 active，另两个服务在 20:56:07、20:56:09 分别停止。20:56:11 显式退租，20:56:13 确认清单为空且按 ID 返回 404。没有同时就绪的两个云端点，以上只证明共享实例内的切换。
- 20:56:46 Modal vLLM 复核结束，用时 21 秒。20:57:24 部署，首轮健康检查超时，同一应用 20:59:54 健康，管理试跑返回非空文本。客户接口 `/v1/chat/completions` 的普通请求和增量 SSE 均为 200。31 个非空内容分片，首个 484 毫秒，结束 1,031 毫秒，间隔 547 毫秒，收到 `[DONE]`。各输入 38、输出 32 个 token，测试账本分别扣 1,000 微单位。21:00:11 排空返回待对账，首次对账远端仍在停止。21:00:44 确认停止，21:00:51 验证令牌回收。
- US-IL-1 没有可用的 Serverless GPU，按授权换到 EU-RO-1。21:05:51 完成同卷 CPU 复核，215 秒，新增下载 0 字节。21:06:19 申请，21:06:24 部署修订 6，21:06:33 观察到挂载。使用负载均衡 HTTP 端点，RTX 4090 报价 $1.34/小时，Worker 最少 0、最多 1，空闲 180 秒，启动限制 600 秒。平台另列多条无运行时长的待机、初始化或等待资源记录，采样仅见一个 Worker 运行。
- 两次健康检查超时，保留同一端点。21:12:12 健康并发起试跑，ComfyUI 执行 449.59 秒，21:19:46 取回 PNG。21:19:56 显式发布，21:20:04 取回正式探针结果。21:20:11 排空并确认停止，21:20:13 复查端点清单为空且按 ID 返回 404。

### 可复核的推理结果

按第 8 节命令执行 `scripts/compute/probe-m92.py`，运行号 `relaymux-m92a-0cf5b48914-matrix`。三个标准目标使用 `sdxl-acceptance`，提示词 `A mountain lake at sunrise`、种子 42、512 × 512。目视均为日出、山湖与松林。两个 Runpod 文件逐字节相同，Modal 图像符合相同输出契约。缩放模型为 `sdxl-resized`，文本模型为 `qwen2.5-0.5b`。

- 标准蓝图 SHA-256 为 `fdbba7d3f9bd978993bfb779510b5abc590531b4db79b71ce59f794ac75c31fd`。
- 共用运行环境 SHA-256 为 `5f661102c6224fa6fbde015c6b6a57913e5887895ce40e00aa4b20f833bbb8fc`。
- SDXL 权重 SHA-256 为 `e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26`。
- 缩放蓝图 SHA-256 为 `9e94015596120df9761f1d7be8d74268338e7d0e69f5e71911970237a6098f6f`。
- 文本蓝图 SHA-256 为 `43d86f5e135383923cfc6e84c59889a2d5f5bb22624a209ddb8a3cbd87ab177a`。

| 探针 | 部署 | 构建摘要前 12 位 | 任务 | PNG SHA-256 或流式结果 |
| --- | --- | --- | --- | --- |
| Modal Serverless (`modal`) | `cdp_35d3598e6c8edd1c71c5ec18` | `0b418175a408` | `tsk_f206e2e20ff04ca89ef0c79f` | `b53d0d276186646359522792b0e763ec8733cc64ad870b215271aa0dba306de7` |
| Runpod Pod (`pod`) | `cdp_49dad3cfe8b73f051a081084` | `7499ecf028bf` | `tsk_35511832c8669f8e143ee034` | `d76ee576c46b4ee8a083e910d37fffd38fc323f45bc6f08609f98d3a6c6dc21d` |
| Runpod Serverless (`lb`) | `cdp_322f3ba447d544399e770665` | `e2054c352a74` | `tsk_3da16045138cdd0730d0f717` | `d76ee576c46b4ee8a083e910d37fffd38fc323f45bc6f08609f98d3a6c6dc21d` |
| Pod 缩放 (`resize`) | `cdp_3b3b142d5356c739c603d7bc` | `3ffbffff8eb3` | `tsk_6cac8e85ff667d8253211904` | `62272b4f4d122cecb674b668745234d92de5d75299e792ffbcc75432c6ab9231` |
| Modal vLLM (`text`) | `cdp_642e62d73e9a762f45a79e59` | `eab974766094` | 同步 | 31 片，484 / 1,031 ms |

### 账本、费用与回收

- 测试网关有 14 个图片任务，13 成功、1 失败，零售均为零。另有两笔文本用量。16 个请求 ID 对应 16 笔唯一用量记录，余额从 1,000,000 降至 998,000 微单位，冻结为 0。采购与客户账本分开计算。
- 第三轮 Modal 共 6 次 CPU 操作，Runpod 共 5 次，合计 3 次构建、8 次复核。复核均为零新增下载。修复后重绑、检查挂载及等待库存导致回执需重签。按追加的总预算内对账重试授权执行，次数超过第 8 节初始 4 次和 3 次，未扩大并发或规格。
- 19:30:48 至 21:20:52 预算监测 137 次，最长间隔 53 秒。从申请到远端确认停止，第三轮 7 段 GPU 窗口累计 3,723 秒，最长 891 秒。含第二轮的 85 秒共 63 分 28 秒，含等待容量和对账时间。
- 监控估算峰值 $3.993583，包含 $1.95 预留、账户差额及可能与之重叠的用量估算。已停 CPU 按实测时长加 61 秒余量计，未再按满 20 分钟计。最后一次探针前，若将 EU 端点预留至满 20 分钟，估算约 $4.094。此次采用已运行时长与最近采样间隔，加 25 秒余量、每秒 417 微美元核算，给探针 16 秒超时，完成后立即停机。没有再申请资源。
- 三轮合计按 18:38:39 至 21:24:56 的测试账号差额核算。Runpod 余额减少 $0.628908，Modal 用量 $0.200768、已出账 $0。当前可见扣款 $0.628908，按用量合计 $0.829676，尾款未定。Runpod 的单项金额在停止时尚未反映相应扣款，无法按端点拆分。已安排 12 月 19 日和 22 日北京时间 21:30 在本机只读复查延迟费用和资源，设备或凭据不可用时仍记为待核实。
- 21:07:10 复查 Modal 测试卷已不存在。21:20:35 确认 Runpod 卷已删除。21:21:11 网关 8 个部署均已停止，租约已释放。网关、临时媒体、数据库与临时管理凭据已清理。用户手动删除本轮 GHCR 私有包，已登录账号查询返回 404。最终清单中 Modal 应用均已停止，任务、容器、Secret、代理令牌为零，保留既有卷。Runpod Pod、端点、仓库授权、全局卷、网络卷及当前费率均为零。

**验收 A 待人工验收。** 三目标真实推理 3/3，第二工作流、真流式、同一 Pod 的修订切换与回退、结算、资源回收有实机证据。跨云在途切换与回退缺少两端同时就绪的实测。首次推理超时仍有风险，两个后续修复仅离线验证，尾款待复查。未进入 M9.3，未推送、合并或变更生产。

### 离线回归

最终后端提交 `9a19b18` 复跑第 10 节的检查，两个目标平台的 vet、13 个旧制品、6 项 Worker 测试、7 项云端准备测试、25 个 Go 测试包、SQLite 和隔离 PostgreSQL 16.16 升级恢复通过。另在无外网的 Linux amd64 容器中使用 Go 1.27.5、该提交的 LF 归档和本机模块缓存执行 `gofmt -l .` 与 `CGO_ENABLED=1 go test -race -count=1 ./...`，格式输出为空，竞态测试全部通过。Windows 工作区 107 个格式提示均仅为 CRLF 差异。

在 `d6eca70` 的 `web` 下依次执行 `pnpm run typecheck`、`pnpm run lint`、`pnpm run test:eslint-rules`、`pnpm run check:loc`、`pnpm run check:i18n`、`pnpm run build`、`pnpm run check:whitelabel` 和 `pnpm run test:e2e`。首次 E2E 缺少 Playwright 自带的 Chromium，设置 `PLAYWRIGHT_CHROMIUM_PATH` 指向已安装的 Chrome 后 30 项全部通过。包含桌面、移动端、中英文及明暗主题。后续修复未涉及前端，未重复运行前端套件。另用 `docker build --network none --pull=false --platform linux/amd64 --target prepared` 在本地构建并离线还原模拟 vLLM 归档，未上传该镜像。

## 13. 验收 A 跨云复验预检（2026-12-19）

**验收 A 仍未闭环，M9.3 暂不启动。** [T2 预检](m9-gpu-cold-start.md#75-t2-实机预检中止2026-12-19)首轮缺少隔离凭据。第 2 轮取得计量基线和远端清单，按现有单笔预留规则无法在分组限额内跑完，未创建资源。第 12 节的三目标推理和同 Pod 切换仍为历史证据。

| 实机验收项 | 本轮状态 |
| --- | --- |
| Modal → RunPod → Modal | 未执行。两次在途切换、旧路由排空保护、新旧单媒体归属、唯一结算和冻结清零均待验证 |
| `7f58ff3` | 离线通过。未在新镜像上复验同参不同键的独立输出与同键重放 |
| `9a19b18` | 离线通过。未触发已有租约下新卡售罄的条件，实机未验证 |
| 回收 | 只读复核显示 Modal 活跃应用、任务、Secret、代理令牌均为 0，既有卷 ID 哈希一致。RunPod 端点、Pod、全局卷、网络卷、仓库授权均为 0，费率 $0/小时。GHCR 候选包 404，R2 测试前缀为空。未验证部署后的回收路径 |

## 14. 验收 A 第 3 轮实机进展（2026-12-19）

**验收 A 未通过，M9.3 继续阻断。** [冷启动实测与计量](m9-gpu-cold-start.md#76-t2-第-3-轮实机记录2026-12-19)记录了本轮独立部署和回收。两云的预装运行时摘要一致，第二个 CPU 实例均为 0 B 下载。

| 验收项 | 本轮结果 |
| --- | --- |
| RunPod Serverless | 三个端点到达 `control_ready`。归档端点未取得两次空列表，预装端点仅观察到初始化。没有可比较的冷启动、FlashBoot 或客户样本 |
| Modal 白名单客户 | B0 捕获并自然归零，B1 客户经 `/v1/media/` 取得 512×512 PNG，20.907 秒。唯一用量、冻结归零、账本平衡通过。事后按原调用与任务日志确认 `direct_restore`，交付后 180 秒双零窗口超时，未完成控制面零唤醒复验 |
| 在途切换、回退及 `7f58ff3` | 无合格的 RunPod 修订，未执行双向替换、同参多键隔离及同键重放实测。单云成功不抵扣跨云验收 |
| `9a19b18` | 离线通过，未触发整租新卡售罄，实机未验证 |
| 清理与费用 | 两云临时资源、私有包、测试前缀和网关独立复查通过。计量高水位 $0.181767，尾款待核。共享组剩余 $0.079604，不足以覆盖新卷及整轮重建预留 |

保持 `snapshot_mode=off`、`flashboot=OFF`。先解决 RunPod 空列表取证和共享组预算，再复验完整链路。

## 15. 验收 A 保卷暂停（2026-12-20）

**`acceptance_A=false`、`allow_M93=false`。** [续跑数据、预算与回收](m9-gpu-cold-start.md#77-t2-续跑与保卷暂停2026-12-20)补齐了 Modal 客户交付后的控制面验证。第 12 节三个目标的历史推理、同 Pod 切换不替代本轮跨云验证。

| 验收项 | 实测结论 |
| --- | --- |
| Modal L4 | B0 捕获 108.598 秒。B1 跨容器直接恢复，29.242 秒交付 512×512 PNG，唯一用量、冻结归零及账本平衡通过。控制操作前后各两次 Web 和 Worker 调用，未新增容器 |
| RunPod Serverless | 私有镜像和复用卷的 0 B 下载复核通过。预装初始 Worker 在 256×256 预热时超时，未达到应用就绪。归档与预装均无有效归零首单，FlashBoot 与控制操作未验收 |
| 跨云与回归 | 缺少可交付的 RunPod 修订，未做双向在途替换、排空保护、`7f58ff3` 同参多键与同键重放。`9a19b18` 未触发整租售罄条件，仍仅离线通过 |
| 预算与清理 | 两云累计可见净差 $0.7268977867。总额 $5.00，新增一次 RunPod 初始化的最低准入为 $4.027016，超过 $4.00 停止线。已核验算力为零并保留卷、私有包和配套测试资源。最终全清、独立零残留与尾款仍待核 |

保持默认 `snapshot_mode=off`、`flashboot=OFF`。续跑须先解决预热超时与预算准入，用原资源 ID 和摘要复核，禁止重发已占用的原键。

## 16. RunPod 预热修复实测（2026-12-20）

**验收 A 未通过，M9.3 保持阻断。** RunPod RTX 4090 将校验后的 checkpoint 写入本地盘，归档 OFF 的 256×256 预热 5.137 秒，引导 110.965 秒出图。此后独立管理列表未证实自然归零，未进入镜像、FlashBoot、跨云及同参隔离对照。保留已验收的 Modal 客户交付和零唤醒结果。两云算力已清零，保留卷、私有镜像和测试资源。累计可见净差 $0.7418429793，保守敞口峰值 $4.467781。保留第 15 节的最终清理与默认策略要求。[实测与回收记录](m9-gpu-cold-start.md#78-runpod-预热修复与续跑2026-12-20)

## 17. 最后一轮 RunPod 对照（2026-12-20）

验收 A 仍待闭环。归档 OFF 新启动出图，但超过 120 秒窗口。预装 OFF 与 FLASHBOOT 的首次实机冷样本分别在 124.106、97.814 秒交付首图，两组控制面零唤醒均通过。FLASHBOOT 复测出图，但缺全新启动链，按热命中排除并停止本轮。跨云双向在途切换、同参隔离与重放仍无实机证据。两云算力已清零，准备资源按失败规则保留。M9.3 保持阻断。[对照和独立回收详录](m9-gpu-cold-start.md#79-t2-最后一轮对照与回收2026-12-20)

## 18. T2 跨云收官（2026-12-20）

Modal → RunPod 与 RunPod → Modal 均在旧单已派发、未完成时切换。两轮旧任务沿原修订完成，新任务走目标修订。正反切换的客户出图、同参多键隔离和同键重放均通过，五个任务与五条用量一一对应，冻结为零，账本平衡。`7f58ff3` 实机通过，`9a19b18` 未触发整租售罄条件。

RunPod 采用胜出的预装镜像。FLASHBOOT 二次唤醒实测 24.251 秒，OFF 复测新启动首图 85.149 秒。独立核验两云临时资源为零，原共享卷未变，四个 GHCR 私有包均为 404，R2 测试前缀为空，本地网关停监听。两云累计可见净差 $1.2342017186。保持生产默认 `snapshot_mode=off` 与 `flashboot=OFF`。CTO 于 2026-12-20 复审通过验收 A，准许 M9.3 离线实施。[详细时序、预算及回收记录](m9-gpu-cold-start.md#710-t2-跨云收官与独立清理2026-12-20)

## 19. M9.3 第一批离线迁移（2026-12-20）

| 模型 | 接口 | 最低显存 | Modal Serverless | RunPod Serverless | RunPod Dedicated |
| --- | --- | --- | --- | --- | --- |
| Lokarts | `/v1/cv/infer` | 24 GiB | L4 · 离线 | ADA_24 · 离线 | RTX4090 · 离线 |
| SeedVR2 | `/v1/images/upscale` | 24 GiB | A10G · 离线 | ADA_24 · 离线 | RTX4090 · 离线 |
| Qwen-Image-Layered | `/v1/images/layer-split` | 80 GiB | H100 · 离线 | HOPPER_80 · 离线 | H100 · 离线 |
| Ming-Image | `/v1/images/layer-split` | 80 GiB | H100 · 离线 | HOPPER_80 · 离线 | H100 · 离线 |

12 项均用本地夹具验证预检、构建身份与协议。每个模型在三个目标上的蓝图和运行时摘要一致，具体部署摘要包含目标和不可变镜像。两个分层模型拒绝 24 GiB。Lokarts 保持隐藏白名单。第一批新制品当前使用明确的零售价发布策略。现有 M8 制品仍按原策略工作。

便携镜像使用 Dockerfile 的 `portable` 目标。由操作者提供本地构建上下文 `portable_inputs`，内含经审阅的 `libraries/`、`revisions.json` 和 `files.json`。有源码提交的运行时按便携目录中的 40 位提交核验检出版本。H3 与 YuE2 使用固定发行版，`revisions.json` 的源码提交项使用空字符串，运行时另核验安装版本，镜像制备须锁定已审阅的 CUDA 构建和依赖摘要。`files.json` 按引擎映射文件路径及其 `sha256`、`size`。网关的绝对配置路径 `RELAYMUX_PORTABLE_PROFILES` 按引擎配置同一份 `files` 和 `image` 摘要引用。部署预检可通过 `gpu` 选择平台白名单中的卡型。

CPU 准备使用 `prepare-m92.py --baked --portable-files` 校验预分发卷上的 `<sha256>/<相对文件路径>`。首次校验生成候选镜像运行时摘要，第二次只读复核绑定账号、卷、镜像、清单和时间。GPU 激活将通过逐文件校验的同一批字节写入容器本地盘，模型加载始终使用本地路径。保留 `HF_HUB_OFFLINE=1`、`TRANSFORMERS_OFFLINE=1`，模型产物走持久认领、试跑和媒体托管。便携图片输入使用内联 Base64，原始字节上限 2 MiB，结果上限 15 MiB。

当前 M8 Lokarts 源文件公开可核验的清单有 9 项。第一批批准规格要求的 11 项清单还需两条真实文件名、长度和摘要，现有校验在清单不完整时拒绝部署。离线测试的两条额外文件使用专门夹具。四个模型的真实权重执行、镜像拉取和 GPU 容量均待实机核验。本批未调用云 API、分配资源或产生新增云费。

## 20. M9.3 三批兼容性矩阵（2026-12-20）

矩阵采用 `offline_passed`、`live_passed` 和 `blocked_reason`。每格的 **O** 表示 `offline_passed=true`，覆盖本地夹具上的预检、构建及摘要；**L** 表示 `live_passed=true`，沿用第 12、18 节的真实推理记录；**O/原因** 表示 `live_passed=false`，斜线后是待解除的 `blocked_reason`。便携 Runner 的离线测试覆盖工作负载契约，真实权重、驱动、租约和性能以实机取证为准。矩阵共 39 项，离线 39/39，历史实机 4/39。本轮云端新增支出 $0.00。

| 工作负载 | Modal Serverless | RunPod Serverless | RunPod Dedicated |
| --- | --- | --- | --- |
| ComfyUI / SDXL | L4 · O、L | ADA_24 · O、L | RTX4090 · O、L |
| vLLM | L4 · O、L | ADA_24 · O/R | RTX4090 · O/R |
| Lokarts | L4 · O/P | ADA_24 · O/P | RTX4090 · O/P |
| SeedVR2 | A10G · O/W | ADA_24 · O/W | RTX4090 · O/W |
| Qwen-Image-Layered | H100 · O/W | HOPPER_80 · O/W | H100 · O/W |
| Ming-Image | H100 · O/W | HOPPER_80 · O/W | H100 · O/W |
| ACE-Step 1.5 | L4 · O/W | ADA_24 · O/W | RTX4090 · O/W |
| MiniMax-Music3 | L40S · O/W | ADA_48_PRO · O/W+T | L40S · O/W |
| FlashVSR+ | L40S · O/W | ADA_48_PRO · O/W+T | L40S · O/W |
| MiniMax-H3 Lite | RTX-PRO-6000 · O/W+G | BLACKWELL_96 · O/W+G+T | RTX-PRO-6000 · O/W+G |
| MiniMax-H3 Highspeed | RTX-PRO-6000 · O/W+G | BLACKWELL_96 · O/W+G+T | RTX-PRO-6000 · O/W+G |
| MiniMax-H3 Pro | RTX-PRO-6000 · O/W+G | BLACKWELL_96 · O/W+G+T | RTX-PRO-6000 · O/W+G |
| YuE2 + SheetSage2 | L4 · O/W+G+S | ADA_24 · O/W+G+S+T | RTX4090 · O/W+G+S |

- **R**：待在 RunPod 目标复验 vLLM 普通文本、真实 SSE 增量与客户结算。
- **W**：待准备签名回执、审阅并固定镜像摘要与完整权重清单，再验证该目标上的真实 CUDA 加载、客户交付和结算。
- **P**：Lokarts 11 项清单缺两条真实文件 pin，补齐后执行 W。
- **G**：待为所选 GPU 目标安装受信阶段代理并核验独立的租约控制面。Modal 复核容器停止，RunPod Serverless 复核工作进程与计费算力归零，整租 Pod 复核原 GPU 租约已释放。两段之间须保留中间对象校验证据。
- **S**：待在 CPU 镜像验证 SheetSage2 依赖、锁定的 MERT-v2 权重和真实 ABC 结果。
- **T**：待验证异步派发和端点窗口。RunPod LOAD_BALANCER 的 120 秒冷等和 285 秒处理窗口分别取证，无法满足时列为该目标阻塞，不延长账单硬界。

### 20.1. 多阶段发布边界

H3 与 YuE2 的客户请求和管理试跑均先发到批准的 `pipeline_url`。CPU 服务用 `runners.pipeline:create_app` 启动，接入对应部署的 `RM_PLAN`、受信调用令牌 `RM_PIPELINE_TOKEN` 和独立管理的 `RM_LOGICAL_SERVICES`。每个逻辑引用登记 HTTPS 作业端点和租约端点，分别使用限定用途的令牌。网关已签名的执行键和存储授权贯穿认领、心跳、结果提交和媒体读取。

阶段代理按稳定的 `stage_id` 幂等提交，并以相同的键提交阶段结果及 `<stage_id>/media` 对象。CPU 端在开始下一阶段前要求独立租约端点确认原阶段终态、`active_gpu=0` 且 `allocation_absent=true`。代理需实现请求期限、租约协调、限时清理及可跨阶段读取的私有对象。FlashVSR+ 可将已校验的阶段对象传给便携 Runner 的 `upscale_file`，使用本地分块处理。CPU 端下载最终对象时校验长度和 SHA-256，再经受保护的媒体路径交付。GPU 平台的阶段代理属于部署依赖，仓库的离线验证使用协议夹具。SheetSage2 CPU 服务可用 `runners.sheetsage2:create_app` 启动。

YuE2 的参考音频先转为 ABC。转谱出错、超时或结果为空时，以 `reference_processing_failed` 持久化终态，停止派发。合规要求隐藏白名单、显式零售价、非商用与 AI 署名；署名随结果保留。H3 的档位及空闲策略写入运行时配置，具体约束见[多阶段冷启动](m9-gpu-cold-start.md#8-m93-多阶段冷启动约束)。

### 20.2. 逐模型实机验收与新预算建议

卡型见上表。下表重量为 CPU 预分发空间规划估值（十进制 GB），批准前按清单重算每文件大小、镜像开销和本地校验副本。时长为小样的单目标计费容量预留，含启动与清退。用于申请下一次独立预算，费率假设为 24/48/80/96 GiB 每小时 $1.50/$2.50/$5.00/$5.50，CPU $0.40/小时。费用按三个目标各一次向上取整。H3 的 FlashVSR+ 阶段按 48 GiB 计费，YuE2 转谱按 CPU 计费。费率、区域及库存以开跑前的计量界面为准。

| 工作负载 | 规划权重 GB | 单目标秒 | 三目标预算 USD | 最小实机取证 |
| --- | ---: | ---: | ---: | --- |
| ComfyUI / SDXL | 6.94 | 150 | 0.19 | 512² PNG；守住两个就绪窗口、取回媒体及验证同键重放 |
| vLLM | 1.00 | 120 | 0.15 | 普通文本与增量 SSE，检查多个非空分片、终态 usage |
| Lokarts | 1–5 | 180 | 0.23 | 补齐权重 pins，测 BEN2、SAM2、深度、OCR，检查非白名单拒绝 |
| SeedVR2 | 6–10 | 200 | 0.25 | 同种子 2× 放大，核验尺寸、格式和客户媒体 |
| Qwen-Image-Layered | 45–70 | 350 | 1.46 | 透明图层顺序、tight crop、低档拒绝 |
| Ming-Image | 45–75 | 390 | 1.63 | 复现两种 FBC 阈值的图层变化、透明边界、原图顺序 |
| ACE-Step 1.5 | 10–20 | 350 | 0.44 | 短片段覆盖 WAV/MP3/FLAC、BPM、参考路径；独立试验核对快照分配器 |
| MiniMax-Music3 | 28–45 | 550 | 1.15 | 记录一段短音频 AR 和 DiT/DAV 时序，媒体与结果中的社区许可和 AI 披露 |
| FlashVSR+ | 8–18 | 360 | 0.75 | 同一短片验证 turbo/base、1080p/2K、流式切块、拒绝内网输入 |
| MiniMax-H3 Lite | 100–200 | 420 + 120 | 2.18 | 配置回读，短片 768p → 1080p，记录 H3 释放至 FlashVSR 分配时间差 |
| MiniMax-H3 Highspeed | 100–200 | 480 + 120 | 2.45 | 回读档位和 LoRA，短片 768p → 2K；控制操作前后复核无唤醒 |
| MiniMax-H3 Pro | 100–200 | 620 + 120 | 3.10 | 回读 Pro 配置，原生有声媒体与串行超分；观察端点自然清退 |
| YuE2 + SheetSage2 | 8–16 + 2–5 CPU | 580 + 150 | 0.78 | 转谱成功、损坏参考音频、无参考三分支；失败零 GPU、零扣款、白名单与署名 |

一次短样的 39 项 GPU/CPU 预留合计 $14.76。建议下次申请独立 $35.00 上限，分配 $10.00 给构建、CPU 准备和存储，$5.24 给针对性补测，$5.00 给强制清退与迟到计量；新增操作在 $30.00 停发。完整执行前按实际价格和清单复核长模型与多模式用例，无法接受的组合保留阻塞原因。每轮保留原始计量基线，独立复查用量、冻结、账本、媒体权限及全资源回收。阶段 3 保持离线，验收 B 待实机证据与单独预算批准。
