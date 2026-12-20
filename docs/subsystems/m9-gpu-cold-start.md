# M9.2.5 · GPU 冷启动优化实施与验证

**单实例方案已通过评审，P0–P4 已完成离线实施与验证，代码提交 `730cb50`。** 第 1 节记录 M9.2 第三轮实测，第 2–5 节保留从 `8ac79cc` 出发的实施范围、故障基线和验收标准，第 6 节记录实际落地与离线证据。沿用两家云、三个目标。H3 默认不主动保活，快照无收益时接受异步冷启动。Dedicated Pod 仅作正确性、吞吐和租约成本对照。

**Modal 归档快照首次实测停在 B0 挂载校验**　`work/m9-multicloud` · 2026-12-19。R1、R2 各完成一次关闭快照的 A0。R3 首次部署 B，未取得 PNG、快照创建或恢复证据，见[第 6.7 节](#67-modal-第三轮归档快照实测)。三轮均无客户发单。后续实验与生产发布独立审批，不沿用旧预算或重试授权。[路线图](../ROADMAP.md)中的验收 A 仍待人工验收，暂缓 Beam、M9.3 的 39 项迁移和 M9.4 自动调度。

## 1. 第三轮已经证明什么

[验收 A 第 12 节](m9-multi-cloud-compute.md#12-验收-a-第三轮实测)记录了同一 SDXL Turbo 蓝图在三个目标的真实推理 **3/3**，另有第二工作流、vLLM 增量 SSE、同一 Pod 内切换与回退、结算及资源回收证据。没有先确认 Serverless 归零再发首单的样本，**当前没有归零首单 P95、快照恢复率或逐目标单次成功成本基线**。

| 环节 | 第三轮实测 | 本阶段据此验证 |
| --- | --- | --- |
| CPU 预分发 | 3 次构建、8 次复核。Modal、RunPod 各下载 SDXL 6,938,081,905 字节，Modal 另取 Qwen 999,586,347 字节。复核新增下载均为 0。RunPod 四次复核耗时 715、460、306、215 秒 | 复核和 GPU 加载分别测量。CPU 零新增下载不能证明所有 GPU 启动路径均无回源 |
| Modal Serverless | L4 的 SDXL 启动记录 104.9 秒，试跑与客户链路均取回 512 × 512 PNG。vLLM 首次健康检查超时，后续流式请求 31 个非空分片，首内容 484 ms，结束 1,031 ms | [探针](../../scripts/compute/probe-m92.py)先发普通文本。484 ms 是后续请求的首内容时间，归零实验须把 SSE 放在第一单 |
| RunPod Serverless | US-IL-1 已拉镜像，因等待算力持续 `THROTTLED`，多次健康检查超时，未推理。EU-RO-1 从 21:06:24 部署到 21:12:12 健康，期间两次检查超时。随后 ComfyUI 试跑执行 449.59 秒，正式探针成功 | 分开记录缺卡、初始化、模型加载、推理和媒体交付。部署到健康的 348 秒与后续试跑均不能单独代表归零首单 |
| RunPod Dedicated Pod | 服务健康后首次试跑在 480 秒超时，ComfyUI 实际执行到 536.39 秒。后续成功，含 768 × 768 缩放图。同一租约上两轮正反切换，切换前旧任务均为 `queued` | 进程健康不保证检查点已加载。超时不证明远端已经停止。补测已派发任务、重启和迟到结果 |

**账本与回收**　第三轮图片任务 14 个，13 成功、1 失败。加上两笔文本用量，16 个请求各有一笔唯一用量记录，冻结归零。8 个部署均停止，租约已释放，两个临时卷已删除。三轮按可见用量合计 $0.829676，尾款待核，无法据此拆分各目标的单次成本。

**验收 A 仍缺以下三项实机证据。**

- **跨云在途切换与回退**。获批后保持两云同模型修订同时可用，旧任务已受理且尚未完成时显式切换，再反向发布。逐单验证旧路由取回媒体、新单归属、唯一用量、冻结归零及排空保护。
- **`7f58ff3` 仅离线通过**。第三轮复用了修复前的镜像，曾出现相同输入取图失败。复验时核对含修复的镜像摘要，管理员试跑后用完全相同参数、不同请求 ID 连续取图，再同键重放，验证输出路径独立、同键只执行一次。换种子成功不能替代此项。
- **`9a19b18` 仅离线通过**。第三轮库存恢复后才完成部署。复验时核对含修复的网关版本，新卡售罄时复查已有 Pod 的归属、状态和镜像，验证同键返回原租约、原租约可部署、新键申请被拒。未遇到对应库存条件时保留未验证。

## 2. 实施顺序与验收门槛

| 顺序 | 改动范围 | 验收证据 |
| --- | --- | --- |
| 0 · 固定基线 | 扩展现有 Go、Worker、准备和探针测试，先复现第 3 节的故障。增加分段计时、修订身份和归零证据 | 能识别错误归因，普通文本预热、仅 202、仅健康、未证实归零或恢复的样本不能算作恢复成功 |
| 1 · 禁止 GPU 下载 | 收紧现有 CPU 回执、构建校验和启动入口，覆盖三个目标。先保留已验证的归档路径作为对照 | 漏配及失配在分配前阻断，运行期损坏拒绝就绪。断开外部权重源时冷启可用，回源请求和字节均为 0 |
| 2 · 可靠派发和恢复 | 打通六态任务、轮询租约、远端认领与结果托管，分离管理试跑和客户结算。统一截止时间和就绪判定 | 延迟、丢响应、重启、跨实例、取消、超时和排空用例通过。不重复执行或扣款，已完成结果可取回，未决操作可查 |
| 3 · Modal 优先 | 用 SDXL Turbo 验证无快照基线与 GPU 快照，CPU 快照作诊断对照。小型 Qwen 验证流式首单 | 离线验证钩子、只读挂载、身份与失效。获批后对同一部署反复归零，按第 5 节判定真实恢复、未命中与回退 |
| 4 · RunPod Serverless | 先测镜像与加载，再固定胜出配置对照 FlashBoot。保留整租租约和共享引擎 | 离线验证请求配置、就绪、执行保护与缓存缺失。获批后报告全冷与复用的独立结果、成本和释放证据 |

**已选单实例方案**，每个 Serverless 目标保持 0–1 个 GPU 实例，先解决单实例归零和恢复。**扩容方案** 在单实例验收后另测多实例，放开上限前先证明多进程原子认领和结果可见。用 10 个并发请求验证至少两个新实例实际执行、无重复执行或重复结算，另报扩容 P95 与峰值费用。扩容的主要风险是并发费用和抢占重放，需另审上限。单实例突发只能检验排队、拒绝与去重。

各步先离线验证。云端预算未批时可以继续后续离线工作，实机项保留待测。性能不达标时关闭对应优化，保留权重和任务正确性约束。

## 3. 三个目标共用的改动

### 3.1 复用部署与发布边界

沿用 [WorkloadBuild](../../internal/domain/m9_workload.go) 的蓝图、运行环境、部署目标、制品摘要和现有驱动。使用 [Plan](../../internal/compute/plans.go)、[预检与租约](../../internal/compute/workload.go)、[显式发布](../../internal/compute/publish.go)、[切换事务](../../internal/store/m9_publish.go)及[排空](../../internal/compute/drain.go)。不新增模型目录、调度器、部署服务或客户任务队列。平台 SDK 留在适配器，核心路由、权限、定价和账本规则不变。

- [DeploymentConfig](../../internal/domain/m9_workload.go) 已有 `Snapshot` 布尔值和容量字段，`RuntimeSpecJSON` 进入构建摘要。但当前计划固定空闲 180 秒，驱动各自写死参数。扩展同一封闭配置，明确 Modal 关闭、CPU、GPU 三种互斥模式和 RunPod FlashBoot 开关。兼容旧值，冲突或目标不支持时拒绝，不接受任意环境变量、命令或挂载。校验从计划、制品、部署请求到远端实际值的一致性。
- 蓝图和逻辑环境不因换云而变。目标制品绑定镜像、适配器、清单、卷及启动策略。内容变更新建修订，续验时间不改摘要。保留 [13 个 M8 制品](../../internal/compute/testdata/m8_artifacts.json)及存量任务的原始契约，旧修订可观察、排空和回收。不得借兼容入口新建无预分发的 M9 部署。
- 新修订先核对身份，再做获批的未发布试跑。发布事务验证同修订试跑成功、准入条件仍有效。替换已有路由时，管理员显式指定 `replace_deployment_id`。切换只影响新单，旧任务继续使用原路由、插件快照、凭据和权重。仅当旧修订健康、未停机且满足准入条件时反向发布。排空未完成或远端仍待对账时禁止提前销毁。

### 3.2 权重预分发改为强制

**基线缺口**　[verifiedAssets](../../internal/compute/prepared.go) 在 `RELAYMUX_PREPARED_DIR` 为空时返回空回执且不报错。[runtime_boot.prepare](../../internal/compute/workloads/runtime_boot.py) 在缺少 `RM_ARCHIVE` 时能调用 Hugging Face 下载。当前子进程的离线环境变量设置晚于这一步。第三轮缺回执被拒仅覆盖已配置准备目录的路径。

1. 复用 [prepare-m92.py](../../scripts/compute/prepare-m92.py) 与 [prepared.py](../../internal/compute/workloads/prepared.py)。仅获批的 CPU 准备作业能从固定提交取文件。Modal 写入后显式 [commit 并只读复核](https://modal.com/docs/guide/volumes)。保留独立进程复核、卷外可信摘要、单写者与 15 分钟回执。覆盖完整清单的名称、大小和 SHA-256，包括分词器、配置和辅助模型。未纳入准备清单的额外检查点拒绝部署。首批仍用现有两套清单，不新增 R2/S3 同步服务。
2. `Profiles` 明示准备为必需项，预检、登记、新租、部署统一要求有效回执。发布时核对已验证制品与试跑修订一致，禁止借旧的健康状态绕过检查。绑定连接及账号、平台、卷身份、授权区域、引擎、镜像和清单，保留归档模式的归档摘要。支持同一 RunPod 卷在经验证的范围内供两种形态共享。续验只由独立 CPU 复核完成，不能拷贝旧回执或延长时间戳。已发布修订按固定摘要启动，客户请求、重启和回退均不触发准备作业。
3. 三个目标共享[离线激活](../../internal/compute/workloads/activation.py)。删除 GPU 在线补拉分支，在导入依赖前设置离线模式并阻断外部权重源，禁止用外部桶直挂、缓存回填或隐式辅助模型下载绕过。完整冷启动只从预置卷读取权重，保留文件校验和路径边界。Modal 保留 `d6eca70`、`e41aed2` 的远端重导入及 v2 真实挂载检查。可写存储不能作为代码信任源，权重和任务输出隔离。

**验证**　目录未配、回执缺失、过期、准备未决、错绑、摘要漂移或卷不可见时，新分配次数为 0。验后删改文件、替换链接、快照失效及缓存未命中时，缺损一律阻断，只有完整的预置副本可继续。离线先用受控文件和拒绝联网的测试对端，获批后每个目标用无本机缓存、无快照的新 Worker 验证真实输出，保留平台卷访问，核对源站访问计数和出站记录。无法观测时记为未验证。

### 3.3 保住已受理任务

[网关](../../internal/multimodal/service.go)已经通过 [AdmitAsyncTask](../../internal/store/m3_tasks.go) 在同一事务内完成路由准入、幂等登记、预扣和任务落库。`workflow-image` 客户端可先收到 202。当前 [Poller](../../internal/multimodal/poller.go) 调用 [managed.js](../../plugins/managed.js) 向 Worker 提交，等待响应也受钩子时限限制。`submitting` 租约过期后要等到任务总期限才会再被选中。[Worker](../../internal/compute/workloads/relaymux_worker.py) 返回 202 后用 `asyncio.create_task` 执行，`Revision.jobs`、执行集合和 Pod 修订注册都在进程内。

| 责任方 | 变更与不变量 |
| --- | --- |
| 网关 | 保留六态和 `Idempotency-Key` 语义。仅对新托管工作流把长网络等待移出 [Goja 5 秒钩子](../../internal/pluginrt/runtime.go)和 Poller 单轮，保留原插件的字段校验与结果转换。网关经 `internal/egress` 异步发送并限制后台并发，不放宽全局沙箱时限。派发前固定采购快照、原修订、`request_id` 与输入摘要，任一写入失败则禁止派发。按租约原子认领并续租，旧持有者不得覆盖新状态 |
| 平台适配器 | 落实已有 [Jobs.claim / finish / observe 与 Storage](../../internal/compute/workloads/contract.py) 契约。以修订和请求 ID 唯一认领，异参冲突。持久保存执行句柄、阶段、心跳、终态和结果引用，其他实例能按原键查询。未获认领不得进入引擎，平台重放也适用。执行必须受平台调用生命周期保护，不能依靠 HTTP 结束后的后台协程存活 |
| 恢复与结算 | 租约过期的 `submitting` 也要尽早对账。仅确认未受理才允许原键有界重试。丢回包、状态不明、切换或单实例 404 先查原执行，禁止盲重发。先持久化可取回结果，再清理 ComfyUI 输出。复用[媒体托管](../../internal/media/service.go)及 `FinalizeAsyncTask`，终态、用量和预扣只处理一次。取消或到期按现有规则释放预扣。远端未决状态独立保留并纳入排空检查，迟到结果只对账、清理，不能反转终态或补扣 |
| 管理试跑 | [Trial](../../internal/compute/trial.go) 当前复用 `health_check` 作业，等待报错即记失败。改为沿用 `compute_jobs` 按原键可查、可恢复，区分试跑证据与普通健康结果，响应丢失时待对账。试跑和客户任务分账，未决试跑也要阻止冲突的发布、停机和退租 |

**持久化落点**　网关以 `async_tasks` 中的状态为准。平台执行记录需独立于 GPU 进程。已选方案沿用[现有对象存储](../../internal/ops/s3.go)，在独立前缀下增加[条件写入](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html)，确保只认领一次且结果不可覆盖。仅签发限任务、限操作、短时有效的访问权限，签名不进日志或快照。先用并发写、断连和重启验证存储语义，不能把普通覆盖写当作原子认领。认领记录覆盖可能重放的整个窗口。结果保留期覆盖任务和对账窗口，转入媒体托管后再按期清理。

**兼容性**　优先复用现有字段，缺少持久化字段时同步更新 SQLite 与 PostgreSQL 迁移，验证升级和备份恢复。无法可靠确认执行归属或取回有效期内结果时，该目标不发布，也不缩短空闲窗口。管理端只调整[既有接口](../../internal/api/admin_workloads.go)和[工作负载界面](../../web/src/apps/admin/ComputeWorkloads.tsx)所需的准备、状态与试跑提示，保持客户协议、白标和凭据隔离。

### 3.4 分离超时与就绪

| 当前限制 | 实施要求 |
| --- | --- |
| Goja 每钩子 5 秒，Poller 每轮 25 秒、租约 30 秒。图像[插件清单](../../plugins/workflow-image/plugin.js)总期限 600 秒 | 插件和轮询步保持有界。排队、唤醒、执行、取回共用落库的绝对截止时间，重启不重置。按目标计算各阶段剩余时间，预留托管和对账时间 |
| [健康检查](../../internal/compute/service.go)对 `build-` 等待 115 秒，引擎启动轮询 420 秒，ComfyUI 历史查询 480 秒，管理试跑 9 分钟，探针总时限 540 秒 | 统一从工作负载和平台上限派生分段预算。总期限须覆盖获准的排队、加载、执行与取回预算。回放 536.39 秒的执行，仍在总期限内时可跨过 480 秒继续取回结果。确实到达硬期限时停止派发并记录原因，核实远端状态。单次超时不能直接认定引擎已失败，也不能无限延长 |
| ComfyUI `/system_stats` 只证明进程响应。当前 `Trial` 要求部署已健康，`Publish` 没有独立试跑成功条件 | 分清控制入口可达、模型已就绪和发布合格。允许通过身份检查的未发布修订执行受控试跑，避免就绪与试跑互相等待。启动或恢复时核实实际检查点和引擎，用隔离输入完成必要预热，客户首单不得承担首次加载 |

对新托管修订，普通探活、[单个与批量供应商探测](../../internal/catalog/service.go)、客户轮询、媒体取回、未授权请求都不能唤醒 GPU 或续期。没有无 GPU 探测入口时读取控制面状态或明确返回未知。保留平台对运行中 Worker 的内部就绪检查。同步 vLLM 仍使用原有 SSE 协议及独立请求时限，已输出的流不得跨云续接。

## 4. 平台实施与回退

### 4.1 Modal Serverless 先验证 GPU Snapshot

[Modal 入口](../../internal/compute/adapters/modal_app.py)在基线把 ASGI 直接放在 L4 上，`max_containers=1`、`scaledown_window=180`、`startup_timeout=600`、`timeout=300`。沿用 [portable_driver.go](../../internal/compute/portable_driver.go) 的受信任打包、摘要和版本化 Runner。保留 Proxy Auth，把 Web 入口移到 CPU，GPU 用 `@app.cls` 和 `@modal.method` 执行。图片通过 [`.spawn.aio()`](https://modal.com/docs/guide/job-queue) 取得可查询的执行 ID，网关按原请求键关联执行 ID 并查询结果。丢失 ID 时按持久认领记录对账。[Web 请求的 150 秒上限](https://modal.com/docs/guide/webhook-timeouts)与 GPU 函数时限分开处理，覆盖[平台抢占重放](https://modal.com/docs/guide/preemption)。

```mermaid
flowchart LR
    G["网关任务与 Poller"] --> C["CPU 入口 · 鉴权与查询"]
    C -->|"已登记的推理或获批试跑"| W["GPU Worker · 0–1 个实例"]
    I["固定摘要的镜像"] --> W
    V["只读 Volume v2"] --> W
    S["兼容的 GPU 快照"] -.-> W
    W --> R["持久执行状态与结果引用"]
    G -->|"按原键查询"| R
    G --> M["媒体托管与结算"]
```

按 [Modal 快照生命周期](https://modal.com/docs/guide/memory-snapshots) 从同一配置派生钩子，先跑关闭与 GPU 两组。CPU 模式用于隔离导入、编译与显存恢复的贡献。

| 模式 | 捕获前 | 普通启动或恢复后 |
| --- | --- | --- |
| 关闭 | 不设快照钩子 | 普通 `@modal.enter()` 完成离线加载、初始化与同等预热，作为对照 |
| GPU | `enable_memory_snapshot=True` 加 `experimental_options={"enable_gpu_snapshot": True}`。在 `snap=True` 导入、加载到显存、用隔离样例执行最小预热，清理临时输出 | `snap=False` 重建连接，检查挂载、引擎子进程、模型身份与可用性。重拉引擎单列，不能计作直接恢复 |
| CPU | 仅开内存快照，`snap=True` 做 CPU 初始化，禁止访问 CUDA | `snap=False` 再初始化 GPU、加载并预热 |

- 快照只捕获与请求无关的初始化状态。把代码、依赖、镜像、权重清单、GPU、模式和修订身份写入部署指纹。变更即重新部署，禁止覆盖原目录。远端重新导入时核对非敏感配置与只读卷。快照不得包含客户数据、在途任务、短期凭据或旧连接。
- 当瓶颈是读权重时，恢复快照也要读回状态，未必更快。当前 ComfyUI、vLLM 都由[子进程](../../internal/compute/workloads/runtime_boot.py)启动。先证明捕获前已实际加载、恢复后仍可推理，不能仅凭进入恢复钩子判定成功。未命中时从已验证卷正常冷启，身份不符拒绝就绪。创建失败或恢复不稳定时通过已验证的关闭模式修订回退，禁止自动重放在途请求。

### 4.2 RunPod Serverless 先加载再比较 FlashBoot

1. **镜像对照**。第三轮使用 [Dockerfile](../../internal/compute/workloads/Dockerfile) 的 `prepared` 轻量目标。当前 GPU 复验权重，再把 `runtime.tar` 复制到临时盘、校验并解包。保留此路径作基线。候选镜像复用现有锁文件、ComfyUI 固定提交及源码摘要，分层固化依赖，剔除构建工具和模型权重。避免沿用旧完整镜像的可变标签。分别测压缩体积、冷拉取、挂卷、校验、解包和加载。镜像自带运行环境时校验其摘要及依赖清单，调整 `PreparedAssets` 和回执版本，不能伪造归档或用缺少 `RM_ARCHIVE` 选择下载路径。
2. **就绪与执行**。[现有驱动](../../internal/compute/runpod_driver.go)使用 `LOAD_BALANCER`，0–1 个 Worker，`idleTimeout=180`、`initTimeout=600` 秒，另传 `timeout=300000` 毫秒。[负载均衡端点](https://docs.runpod.io/serverless/load-balancing/overview)无可用 Worker 时最多等待 2 分钟，单次处理上限 5.5 分钟。当前初始化完成前 ASGI 尚不能响应，计划让平台内部 `/ping` 在加载时返回 204、真正就绪后返回 200。把加载和隔离预热移至就绪前，记录 204 到 200 的时间及超限原因。
3. **验证执行能否存活**。网关先异步受理。负载均衡端点只承接能在处理窗口内完成并持久交付的调用，执行期间保持平台可见的活动请求。无卡或初始化超出接入等待窗口时，先按原键确认执行状态，只有明确未受理才允许在总期限内重试。第三轮 449.59 秒是后台执行时长，超过单次 HTTP 处理窗口。若预加载后仍超限，或 HTTP 断开后无法安全对账，阻断该组合。可另审同一驱动内的[原生异步提交与查询](https://docs.runpod.io/serverless/endpoints/send-requests)，本轮不引入第二套队列。
4. **单变量实验**。固定选中的镜像、预置卷、卡型、区域、空闲窗口与负载，分别建修订，显式设置并回读 [REST v2 的 `flashboot`](https://docs.runpod.io/serverless/endpoints/endpoint-configurations) 为 `OFF` 或 `FLASHBOOT`。分别报告全冷、宿主缓存复用和未知状态，配置开启不能证明命中。未命中可能触发下载的 [Cached Models](https://docs.runpod.io/serverless/endpoints/model-caching) 暂不启用。[Global Volume](https://docs.runpod.io/storage/globalvolume/overview) 不保证文件锁、原子改名或即时可见性，不能用作任务认领锁。

### 4.3 整租 Pod 与 H3

**Dedicated Pod** 复用[租约与修订管理](../../internal/compute/runpod_lifecycle_driver.go)。重启后按已登记修订核对共享引擎和服务绑定，恢复前拒绝错误路由。分别核算首次申请、已租复用、持续吞吐及整段租金。停止服务、退租、删卷独立确认，热实例不计入归零样本。

**H3** 本阶段固定策略和回归约束，不改 M8 制品、不启动全量迁移。后续新修订最小及备用实例数均为 0，关闭主动保活，无法关闭时显式取[平台支持的最短窗口](https://modal.com/docs/guide/cold-start)。禁止定时推理、探活续期和预留热卡。队列清空后验证实际归零、空闲费用和探活唤醒 0 次。若快照不兼容、收益不稳定或每单成本增加，沿用离线加载和异步归零。按档位测首个可播放视频，不承诺秒级恢复。历史依据见附录。

## 5. 验收与决策

### 5.1 离线先复现，再修复

| 回归入口 | 通过条件 |
| --- | --- |
| [准备检查](../../scripts/compute/check-prepared.py)、[回执检查](../../internal/compute/prepared_test.go)、[RunPod 模拟驱动](../../internal/compute/runpod_driver_test.go) | 覆盖第 3.2 节负例，新增未配置目录用例。模拟三目标禁网启动、同摘要复用和换版失效，验证拉取凭据不进推理进程、代理失效零直连 |
| [管理与客户链路](../../internal/api/m92_workload_test.go)、[六态任务](../../internal/multimodal/multimodal_test.go) | 原草稿的临时观察为 Worker 延迟 4 秒返回 202 可完成，延迟 6 秒两次约 5.001 秒报 `plugin_submit_error`。将该观察固化为回归。两档均要求客户 202 早于远端响应，最终交付一次。模拟跨过 25/30 秒、115 秒及 480 秒后才有进展，分别验证期限内完成和超过硬期限后的处理 |
| [Worker 与探针](../../scripts/compute/check-m92.py)、[切换与排空](../../internal/compute/drain_regression_test.go) | 注入 429、503、提交回包丢失、重启、平台重放、异实例查询、取消与完成竞态、媒体托管中断。相同键同参只执行一次，异参冲突。已完成输出可恢复，未知结果先对账。逐笔核对唯一 usage、正确结算或释放、冻结归零及旧资源未被误删 |
| 平台与兼容性 | 远端仅凭部署配置重新导入，三种 Modal 模式、损坏挂载、子进程失联、快照失效、FlashBoot 开关及 `204 → 200` 可验证。复跑[后端、双库、旧制品及前端检查](m9-multi-cloud-compute.md#6-m91-离线交付与恢复)，保留 compute 关闭路径、白标、权限与流式回归 |

**编码前基线复核**　`8ac79cc` 上复跑 `internal/compute` 和 `internal/api` 的 9 项 Go 定向测试，覆盖准备回执、发布与客户取图、流式响应、租约、制品身份、M8 锁定及排空。另跑 [check-workloads.py](../../scripts/compute/check-workloads.py) 2 项、`check-prepared.py` 7 项、`check-m92.py` 6 项。全部通过。新增故障注入见第 6 节，归零实验待批。

### 5.2 获批后的实机取证

1. **预算单独审批**。分别列出运行目标、区域与卡型、镜像、CPU 准备及复核次数、GPU 分钟、并发、样本上限、卷与传输、总价上限、停止线、清理余量和负责人。沿用[隔离与回收办法](m9-multi-cloud-compute.md#8-验收-a-预算与回收方案)，不继承旧额度。凭据或归属不明、预算或时限触线、无法对账时停止新增操作。
2. **构建对照**。先验证无快照、无本机缓存的全冷启动。用同一 SDXL 蓝图、输入、种子、分辨率和固定卡型，每组只改一个因素。预热用独立样例。Modal 部署后先取快照创建证据，再等同一修订归零。不能用停止应用、删除端点、重新部署或静置指定时长替代归零。
3. **记录每次唤醒**。通过平台控制面确认该修订的 GPU 实例已归零，并且没有正在启动的实例，保留时间和修订标识。首单前不发 GPU 探针。记录网关收单、202、排队、获得算力、拉镜像、挂卷、校验、加载或恢复、引擎就绪、生成、媒体可取回、结算与释放。端到端时间由同机网关与探针用同一时钟基准采集，各平台另报阶段耗时，避免跨主机直接相减。保留失败阶段、实际 GPU、容器与请求关联标识，缺失值标未知。另测归零期间健康、轮询、媒体读取及拒绝请求的 GPU 唤醒次数，应为 0。
4. **判定有效交付**。从网关收单计时，图片计至客户经 `/v1/media/` 取回并验证完整 PNG，文字计至首个非空 SSE 内容，另验多分片、首内容早于结束超过 20 ms、`[DONE]` 和最终用量。H3 后续用首个可播放视频。分别报告就绪与交付，不能用 202、任务 ID、`ping` 或恢复钩子耗时代替。轻量交互模型的 `P50 < 3 秒`、`P95 < 8 秒`仅作候选目标。
5. **区分直接恢复与回退**。用 Modal Containers 的创建或恢复标记、修订指纹、引擎检查和真实输出交叉验证。首次创建单列。归零后按直接恢复、未命中全冷或重建快照、恢复后重启引擎、未知分组。每次归零唤醒均保留，包括失败。直接恢复率为已证实直接恢复并成功交付的次数除以建快照试跑后全部已确认归零的唤醒次数。RunPod 分开报告宿主缓存、FlashBoot 配置、命中证据与缺卡，不能由耗时反推命中。
6. **分批决策**。先小样本筛选，再单独申请扩大样本。建议每个入选策略与其对照各至少 30 次独立归零唤醒，跨至少两个时段。按模型、平台、区域、GPU、制品与策略报告样本数、P50、P95、失败率和回退次数。成功延迟包含回退，超时、限流和无卡记入失败统计。孤立单、连续热单、突发和整租分开。小样本只报观察，不承诺 SLA。
7. **核算和清理**。同一观察期的 CPU 准备、编排、GPU 启动、快照创建、预热、执行、空闲、失败重试、存储及传输费用合计除以成功交付数。共享启动只计一次，零成功列总损失。供应商计量、实付、估算和客户账本分开。成功或失败均排空、按 ID 核对释放和临时资源清理，复查延迟账单。

**默认启用条件**　输出合格、任务与账本正确、成功率不降，至少两个独立时段的归零首单 P95 均低于对应基线，且每次成功成本不升。优先看包含未命中和回退的整体结果。证据不足保留待测，有效但增费单列评审，无收益或不稳定则关闭。未证明直接恢复时，不得宣称 GPU 快照加速达标。

## 6. 实施与离线证据

### 6.1 已落地的行为

| 阶段 | 实现与限制 |
| --- | --- |
| P0 · 取证 | [探针](../../scripts/compute/probe-m92.py)让 SSE 成为文本首单，分别计时首内容与结束，校验最终用量。图片分别记录受理、完成和经媒体接口完整取图。`--zero-record` 只接受同部署、制品和修订在 60 秒内的零运行、零启动观察。离线 `--classify sample.json platform.json` 按 `run/deployment/artifact/revision` 关联平台记录。实际 GPU、容器与引擎证据缺失或冲突时不能认定直接恢复。归零与平台事件由操作者取证，离线分类仅处理本地文件 |
| P1 · 预分发 | [清单](../../internal/compute/workloads/files.json)固定 SDXL 1 个及 Qwen 7 个文件，清单摘要包含运行时锁文件和适用的源码版本。[激活](../../internal/compute/workloads/activation.py)先设置离线环境，只校验预置文件，禁止缺件下载。预分发、挂卷和模型加载各自取证 |
| P2 · 受理与恢复 | 沿用 `async_tasks`、`compute_jobs`、采购快照和媒体托管。两库 `0010` 新增 [compute_executions](../../internal/store/m9_executions.go)，按请求绑定部署、修订、输入摘要和绝对期限。[客户派发](../../internal/multimodal/execution.go)与[试跑](../../internal/compute/delivery.go)分别限制为网关进程内最多 8 和 4 个等待中的调用。长等待移出 Goja 与 Poller，保留插件处理和结算事务。客户派发租约 30 秒，每 10 秒续租。仅明确未认领的 429/503 且读取确认无认领时才重发，共至多 3 次 |
| P3 · Modal | [CPU ASGI](../../internal/compute/adapters/modal_app.py)保留 Proxy Auth。异步任务走 `spawn.aio`，文本流走 `remote_gen.aio`。`snapshot_mode` 默认为 `off`，`cpu` 只在恢复后加载 GPU，`gpu` 在捕获前加载并执行隔离预热，恢复后复核只读卷、制品和子进程。重启引擎单列。GPU 启动上限 900 秒，方法 750 秒，CPU Web 150 秒 |
| P4 · RunPod | 归档基线与镜像内运行环境共用[启动校验](../../internal/compute/workloads/prepared.py)。端口 8001 的 [`/ping`](../../internal/compute/workloads/readiness.py) 在加载时返回 204，预热后返回 200，业务端口为 8000。`flashboot` 默认 `OFF`，可选 `FLASHBOOT`，驱动回读配置，禁用 Cached Models。Pod 重启后仅在显式对账并核实原租约、身份与地址后恢复服务绑定 |

两个 Serverless 目标均限制为 0–1 个 GPU 实例、并发 1。`idle_seconds` 默认 180，允许 2–1800。不增加保活调用。开关与空闲时间属于制品配置，变更要新建修订并重新试跑。回退通过显式发布已验证的关闭模式修订完成。

### 6.2 运维约束

1. **准备条件**　服务使用绝对路径 `RELAYMUX_PREPARED_DIR`。管理员单独保管目录写权限。获批后用 [prepare-m92.py](../../scripts/compute/prepare-m92.py) 先构建、再独立复核。归档用 `--archive <摘要>` 复核。RunPod 镜像方案首次用 `--baked`，复核用 `--baked --image-runtime <摘要>`。仅零新增下载的复核生成有效 v2 回执。回执绑定连接、账号凭据指纹、平台、区域、卷、引擎、清单、镜像与运行环境，15 分钟内用于新分配。旧回执不能复制续期。出现 `.running` 先核对原准备作业和费用。
2. **执行存储**　所有新计划均要求已有媒体 S3 兼容存储启用 HTTPS，包括文本试跑。固定桶和前缀，提供 `compute/executions/` 下的读、写、删除、可靠的缺失判定和写后立即可读。认领和结果要求 `If-None-Match: *`。网关签发[单次任务限定的操作权限](../../internal/ops/s3_execution.go)，Worker 仅持短期授权。试跑重复条件写并回读验证。未完成对账前不能切换存储根路径。终态对象在执行期限后保留 24 小时，再由轮询清理。
3. **期限与对账**　新托管图片任务及管理试跑共用 1,500 秒总预算，执行预留 30 秒给取回和对账。历史查询上限 660 秒，Modal 和 Pod 的 Worker 调用上限 720 秒，RunPod 负载均衡请求内上限 285 秒，均受剩余期限约束。不能把 536.39 秒的回放结果外推到负载均衡端点。同步文本继续沿用原请求限制。客户取消或超时后只对账迟到结果，既不改终态也不补扣。授权过期 60 秒后仍无认领、进度和结果才可按未执行收口。已认领却无终态时保持未决并阻止排空，需核查原执行，禁止换键重试或直接销毁。
4. **管理试跑**　`control_ready` 只允许试跑。`POST /api/v1/admin/compute/deployments/{id}/trial` 返回 202 时保存 `job_id`，向同一接口提交 `{"lookup":true,"job_id":"…"}` 查询原作业，无须重发提示词。部署详情的 `pending_executions` 列出未决操作。试跑必须取回并验证同修订的结果，发布事务另核对成功证据与未决作业。普通探活不提供发布凭证。

### 6.3 离线验证记录（2026-12-18）

- **故障与恢复**　先复现缺准备目录放行、6 秒等待超出 Goja 时限和非 HTTPS 存储预检误放行。修复后用本地 TLS 对象服务验证 4 秒及 6 秒延迟、原键重放、503 丢回包、租约失效、试跑恢复、首次媒体托管失败、取消与超时后迟到结果。6 秒组的 3 个客户请求各一笔用量，冻结归零。SDXL 保持非商业约束，非零客户扣款由已有多模态账本回归覆盖。
- **启动与平台**　[check-m91.py](../../scripts/compute/check-m91.py) 运行 2 项工作负载契约和 9 项准备检查。[check-m92.py](../../scripts/compute/check-m92.py) 13 项通过，含本地 Modal SDK 1.7.1、三种快照模式、引擎失联、10 路竞争一次认领、SSE、恢复归因和真实本地 `/ping` 状态变化。ComfyUI 历史查询用模拟时钟验证 26、31、116、481 和 536.39 秒时可持久化结果，661 秒触发超时，持久化失败时保留原始输出。13 个 M8 制品检查通过。使用缓存基础镜像离线构建 `prepared`，再由 [check-activation.py](../../scripts/compute/check-activation.py) 在 `--network=none` 下跑 10 个隔离容器，覆盖三个目标、两种引擎和适用的两种布局。使用小型测试文件和模拟运行环境，验证缺件、链接、损坏均阻断，完整文件可加载，外部下载调用为 0。
- **工程回归**　SQLite 与临时 PostgreSQL 16.16 新建、升级及恢复，25 个 Go 包、架构检查、Linux amd64 全量 `-race`、Windows/Linux amd64 的 `go vet` 和两条命令构建通过。前端八项检查通过，含 34 个 Playwright 用例。一次 Linux 竞态全量运行返回非零，截断日志未保留失败原因。单独复跑命令包以及随后两次保留完整日志的全量运行均通过。
- **尚未验证**　未构建带完整依赖的候选大镜像，未用真实云卷、真实对象服务或 GPU 测试。真实零回源、归零首单、快照捕获和直接恢复、FlashBoot 命中、缺卡、费用与账单均按第 5.2 节另批取证。第 1 节的三项实机缺口仍保留。

**离线复跑**　在仓库根目录使用已缓存的 Go 依赖、PostgreSQL 16、Python 3.11 基础镜像和本地 Python 测试环境（含 Modal 1.7.1、FastAPI、HTTPX）。保持两项实机开关关闭。跨平台构建、竞态与前端命令见 [AGENTS.md](../../AGENTS.md)。

```powershell
$env:RELAYMUX_M92_LIVE = "0"
$env:RELAYMUX_MODAL_LIVE = "0"
$env:GOPROXY = "off"
python -I -B -X utf8 scripts/compute/check-m91.py
python -I -B -X utf8 scripts/compute/check-m92.py
python -I -B -X utf8 scripts/compute/check-modal-artifacts.py
docker build --pull=false --network none --platform linux/amd64 --target prepared -t relaymux-m925-offline:prepared internal/compute/workloads
python -I -B -X utf8 scripts/compute/check-activation.py
```

### 6.4 Modal 单组自动验证

2026-12-19 首轮在 L4 上完成 A0 管理试跑，202 受理用时 2.567 秒，管理接口取回并校验 PNG 共 134.141 秒。首次确认归零用时 152.49 秒，分步启动采样脚本错过了 60 秒发单期。重新取证满 180 秒即停。相同截止时间的历史查询中，最近 3 分钟全为空值，从应用创建分钟查起可读到明确的零值。不能据此追认一次有效发单。B 未部署，快照收益、客户归零首单和零回源均待实测。

- [单组执行器](../../scripts/compute/modal_round.py)仅处理已部署的隔离站点。按原 job 查询试跑、检查同修订结果和账本、归零、核验平台调用、发布至测试白名单，随后按顺序调用[原有探针](../../scripts/compute/probe-m92.py)。B 须先有平台创建和同容器 `capture_ready`。先核完 A 的 5 次交付及排空回执才能开始 B。
- [平台取证](../../scripts/compute/modal_zero.py)串行查询两个函数的历史，要求相隔至少 5 秒两次空闲、最新完整分钟有明确零峰值，CLI 与 SDK 无冲突。发单前读取当前路由，再核验凭证。刷新沿用本次终态的 180 秒截止。第一个客户单后执行控制检查并重新核验，额外唤醒即停。发单后关联新容器、入队时间、执行句柄和日志。
- 实机入口默认禁用。独立看护负责预算、心跳、硬停和异常回收。操作者准备专用目录、只读核账所用的本地 `test.db`、部署与 CPU 回执、带当轮 `run` 的 `state.json` 和匹配 App ID 的 `heartbeat.json`。每组和每次请求各有一次性文件。遇到 `HALT` 或回包不确定，只对账并回收，不清除标记重新执行。目录内含私有标识，禁止入库。
- 离线执行 `python -I -B -X utf8 scripts/compute/check-modal-round.py`。增加 `--history <首轮脱敏证据.json>` 可再验证首次归零的观察对、长空闲时的空值和实测时间回放。测试使用本机回环 HTTP、临时 SQLite、模拟时钟和 SDK 消息，禁止访问云端。控制面与账单的真实行为仍须另批验证。

### 6.5 Modal 第二轮停测记录

第二轮沿用单实例对照。经两次定向授权，将 Docker 上下文检查与账户检查分开，并将阻塞异步观察连接的同步费用查询移至独立 CLI，限时 12 秒。两次处理都发生在首次试跑之前，保留原应用、时钟和预算。

A0 在 2.033 秒受理，126.418 秒完成管理取图复核。终态后 117.575 秒通过双函数归零检查。平台回传 Web 的两个类型字段均为 `CPU`、设备数为 0，Worker 为 1 张 L4。旧校验只接受 Web 的两个类型字段均为空，误报 `unexpected_gpu`。在发布和 A1 前停测，排空并回收，未部署 B。管理接口时间不能计作客户延迟。

停机后离线修正 Web 硬件判读，要求明确的 CPU 标记、零卡且无冲突，缺少证据时拒绝。按实测字段重建 SDK 消息后复核通过。包含首轮历史数据的单组检查 31/31、归零检查 7/7、Go 架构检查通过。没有重新发单，客户交付、快照创建与恢复以及按目的地验证零回源仍待实测。

### 6.6 Modal 归零后复用模型的独立验证

2026-12-19，方案 B。原 A/B 轮次和客户发布流程冻结。只使用一个未发布修订和第 6.2 节的管理试跑接口。首次从 `deployed/control_ready` 进入，成功后从 `healthy` 进入下一次。每单独立幂等键，丢 202 时用原键和 `lookup:true` 查询。已有 job 后只查原 job。保留唯一认领、结果持久化、未决排空保护及独立预算看护，不以观测失败触发重发。

- **恢复判据**　绑定同一构建、平台调用、容器、请求摘要及 PNG 摘要。子进程启动时随机化临时目录，复核 `/system_stats` 的启动参数、版本和 CUDA 设备。暂时不可达时最多探测 5 秒，身份冲突拒绝，重启与预热单列。按输出反向定位采样、解码和 checkpoint。在删除 history 前核对同一 prompt 的部署图、成功状态及缓存清单。加载节点命中且从输出至采样的依赖链未缓存，才有模型复用并重新生成的证据。缺项记 `unknown`。这不能证明全程显存驻留、零磁盘读取或零回源。
- **计时**　`activated` 绑定制品和容器，保留权重校验与运行时总耗时，归档复制校验、解包另记。引擎就绪、预热、后钩子复核、进程探测和任务出图各自计时。子区间不能重复计入总时长，试跑耗时不能计为客户交付。
- **预装镜像**　Modal ComfyUI 可另建修订，使用同一 Dockerfile 的 `comfyui` 目标，按镜像摘要固定。CPU 首次用 `--baked`，独立只读复核用 `--baked --image-runtime <运行时摘要>`。v2 回执、部署参数和远端重新导入只允许归档或预装二选一。保留完整文件哈希、只读 v2 挂载和 15 分钟回执。旧归档继续使用 `prepared` 目标及 `--archive`。镜像、适配器源码或布局变化须新建修订。
- **本次批准范围**　仅归档，CPU 预置及只读复核各一次，单 App、L4×1、0/0/1、并发 1、空闲 10 秒，GPU 快照开启，预热 256。B0 起用 512×512 四步图，seed 从 42 逐单递增。平台 `SNAPSHOT`、唯一完成及合格 PNG 后，用按 App ID 过滤的 CLI 与 SDK 双重确认自然归零。目标两单，仅再次明确捕获且其余核验合格可追加，最多四单。第一次有效恢复、任何失败或不确定均停，按本轮资源 ID 回收。上限 2.25 美元，1.80 美元停止新增，预留 0.45 美元。无发布、客户调用、保活或旧额度。预装镜像实测和完整对照另批。

### 6.7 Modal 第三轮归档快照实测

2026-12-19，按第 6.6 节运行。CPU 预置 213 秒，独立只读复核 31 秒，6,938,081,905 字节权重摘要一致，复核下载为 0。B 部署 30.3 秒达到 `control_ready`。B0 送入 seed 42，管理接口 2.031 秒返回 202。原 job、执行记录和平台句柄一一对应。首个启动错误出现在 POST 后 9.643 秒。

同一 App 的 12 个 L4 启动任务均在 `capture → activate → modal_volume_root` 抛出 `unexpected Modal volume mount`。仅有一次 Worker 调用，终态为 `TERMINATED`。12 个任务的快照行为均为 `UNSPECIFIED`。没有 `activated`、预热、生成、取图或完成记录。按本轮 App ID 停机并确认空容器清单，未发 B1，未测缩零后恢复或客户交付。异常停机后的空清单不计入自然归零。

原错误合并了路径、目录与挂载判断，平台日志不足以区分。停机后在断网 Linux 容器复现 [Python 同设备绑定挂载的识别限制](https://docs.python.org/3.11/library/os.path.html#os.path.ismount)。保留原路径白名单和挂载核验，仅在 `ismount` 未识别时补查[进程所在命名空间的挂载表](https://man7.org/linux/man-pages/man5/proc_pid_mountinfo.5.html)，要求唯一、只读、路径完全匹配。报错分开指明失败环节，不输出路径和凭据。此改动未在云端复验，未确认 R3 的具体失败分支。

使用小文件在断网容器验证了真实只读绑定挂载、平台链接、旧归档、新归档和预装布局。保留旧镜像的方法参数，旧探测器无法证明进程身份时记录 `engine_unknown`，恢复结论为 `unknown`。新镜像按版本显式传入阶段记录函数。下次部署需重建镜像、适配器和修订，重新做 CPU 预置、复核。平台报告启动异常时应即时查本轮 App 的日志，不能只等成功关联到容器的调用。

执行截止加 60 秒后按原 job 对账，唯一执行和试跑均为 `failed`。三种执行对象逐键返回 404，未决、客户任务、用量和冻结额均为 0。已停 App 的重复停止命令返回错误，网关经 `reconcile` 确认 `stopped`。本轮卷、Secret、代理令牌和私有镜像包已回收。按资源 ID 即时计量 $0.00462962，工作区增量 $0.01027722，扣款增量 $0。尾款待核实。

### 6.8 Modal 方案 B 改造与跨容器 GPU Snapshot 实测恢复（2026-12-19）

实机部署探针（`modal deploy` + Volume v2 + `enable_gpu_snapshot=True`）定位到 R3 失败根因：Modal gVisor 9p 将 `/__modal/volumes` 作为统一挂载点（`rw,nosuid`），卷目录 `/__modal/volumes/vo-*` 与父目录共享 `st_dev`（`os.path.ismount(root)` 为 `False`，且不单独出现在 `/proc/self/mountinfo`），只读由 9p 服务端以 `EROFS` 强制。提交 `bb8ba79` 落地三项方案 B 改造并通过离线回归（`check-m92.py` 15/15、`check-prepared.py` 23/23、`check-modal-artifacts.py` 13/13、`go test ./internal/archtest ./internal/compute ./internal/api` 全绿）：

1. **真实 9p 挂载校验**：替换失效的 `readonly_bind_mount()`，在保留白名单与防伪检查下接受 `/__modal/volumes` 父挂载同 `st_dev` 的只读卷，并在异常中输出无凭据诊断字段；
2. **稳定权重软链**：`activation.py` 在 `/rm-volume` 符号链接解析一致时以 `/rm-volume` 作为 checkpoint 软链前缀，避免跨容器恢复因底层卷目录变化断链；
3. **快速安全 `resume()`（`EXECUTION_TRACE_VERSION=2`）**：GPU 快照捕获与冷启动保留 100% 全量 SHA-256；当 `resume()` 检测到已存活引擎时先做 `stat` 校验（路径/非符号链接/精确字节数，`verify="stat"`），若探测通过即直通 `engine_retained`，仅当降级触发 `engine_restart` 时在重启 ComfyUI 前强制执行全量 SHA-256。

在隔离测试账号、单未发布修订（`L4×1, min=0, max=1, concurrency=1, idle=10s, snapshot_mode=gpu`）经真实网关二进制实测结果：

- **预装镜像 B0（`Dockerfile --target comfyui`，7.52 GB，`RM_IMAGE_RUNTIME`）**：Docker 构建 504.3 s、GHCR 推送 880.4 s、CPU 预置 241.2 s / 只读复核 56.9 s（下载 0 B）、部署至 `control_ready` 24.6 s。B0（seed 42）一次通过 9p 挂载校验，平台日志输出 `Creating GPU memory snapshot for Function.`，`activated` 65,796 ms（权重 SHA-256 23,971 ms + `/opt/runtime` 摘要 41,822 ms），`capture_ready` 102,769 ms，随后 `revalidated` **3 ms**（`verify="stat"`）、`engine_probe` 14 ms、`engine_retained` 55 ms、`generation` 3,613 ms（`checkpoint_cached=true, sampled=true, decoded=true`），POST→PNG 125,641 ms，512×512 PNG 验签通过。Modal SDK 1.7.1 对实验性 GPU 快照任务 protobuf 仍返回 `TASK_SNAPSHOT_BEHAVIOR_UNSPECIFIED`，旧脚本误判提前停机。工作区计量增量 $0.03096726（按 App 合计 $0.03402271），资源全部回收。
- **跨容器恢复闭环（`bb8ba79` `prepared` 镜像，B0 → 自然归零 → B1）**：同修订两次独立管理试跑完成完整跨容器恢复验证，未触发 B2/B3，工作区计量增量 $0.08029915（按 App 合计 $0.04959698），停机后独立复核活跃 App 0、容器 0、临时卷/Secret/Proxy/GHCR/R2 全部清零、原有共享卷未变动：

| 指标 | B0 · Capture（seed 42） | B1 · Restore（seed 43） |
| --- | ---: | ---: |
| 平台日志 | `Creating GPU memory snapshot for Function.` | `Restoring Function from memory snapshot.` |
| 容器 ID | `ta-01MA6MXN3ESKDT68HVFGX7GVYR` | `ta-01MA6N3RNWNRQ69M3813C68CBR`（归零后全新容器） |
| 自然归零确认 | 终态后 49.9 s（两次空清单间隔 5.1 s） | 恢复完成后停机回收 |
| POST → 202 | 2,250 ms | 2,610 ms |
| **POST → PNG 验证** | **146,281 ms** | **27,547 ms（-81.2%，5.31× 提速）** |
| `activated` / `capture_ready` | 85,243 ms / 119,236 ms | **跳过（0 ms）** |
| `revalidated` | 3 ms（`verify="stat"`） | **36 ms（`verify="stat"`）** |
| `engine_probe` / `engine_retained` | 15 ms / 55 ms | **302 ms / 346 ms（无重启）** |
| `generation` | 3,420 ms | **5,060 ms** |
| `checkpoint_cached` / `sampled` / `decoded` | `true / true / true` | **`true / true / true`** |
| PNG（512×512 SHA-256 前缀） | `13ddb2ef67196f70` | `35e71294b2d40cc5` |

以上已实证单修订归零后跨容器 GPU Snapshot 恢复及 ComfyUI 引擎/模型缓存复用。维持默认 `snapshot_mode=off`、不自动发布客户路由；后续若推进默认启用，仍需按第 5.2 节完成客户侧 A/B 样本、延迟分位与长期尾款核算。

## 7. RunPod Serverless 定案与跨云验收计划（T1，2026-12-19）

**决策**　先在 FlashBoot 关闭时比较两种加载路径，再固定胜出路径测 FlashBoot。优先候选为预装镜像，归档保留为基线与回退。T1 仅做离线验证，本节没有新增实机样本。沿用 `snapshot_mode=off`、`flashboot=OFF` 默认值。第 6.8 节证明的是管理试跑，客户路径另验。

### 7.1 镜像与加载

| 修订 | 固定输入与变化项 | 需要分离的成本 |
| --- | --- | --- |
| A · `prepared` | 约 129 MB 轻量镜像，只注入 `RM_ARCHIVE`。CPU 构建、独立复核并固定卷内归档 | 从 Global Volume 读取约 7–8 GB 的 runtime.tar，先完整复制并验证 SHA-256，再从同一临时文件解包 |
| B · `comfyui` | 同一 [Dockerfile](../../internal/compute/workloads/Dockerfile) 预装 /opt/runtime，只注入 `RM_IMAGE_RUNTIME`。CPU 用 `--baked` 构建回执并用 `--baked --image-runtime` 复核 | 去掉上述卷传输与解包，计入大镜像构建、推送、平台首次拉层与本地摘要校验。最多四线程读文件，仍按原路径排序依次折叠路径、零字节和完整文件摘要 |

两组均用本轮含 `7f58ff3` 及计时改动的镜像，绑定实际清单 @sha256。固定同一隔离账号、Global Volume、区域、ADA_24 池及实际 GPU 型号、0–1 Worker、并发 1、同一 idle_seconds、SDXL 清单与图。记录 CPU 复核下载 0 B、权重 6,938,081,905 B。GPU 全量复验权重与运行环境，断网运行，禁用 Cached Models。复核过期、同长度篡改、越界软链或配置回读不符立即阻断。

### 7.2 从归零到首张图

1. 用 [REST v2](https://api.runpod.io/v2/openapi.json) 按 ID 回读端点、Worker 和账户实时费率。在上一笔完单至少 idleTimeout + 5 秒后，间隔至少 5 秒取两组观察。running、initializing、throttled、unhealthy 与费率均为 0，端点版本、IDLE Worker 集合及 startedAt 一致。列表允许保留 IDLE 记录。归零证据 60 秒内发单。控制操作前后保持上述条件，独立看护期间没有 Worker 状态跃迁、startedAt 更新或新 boot_id。禁止用业务口轮询等待归零。缺卡、缺指标、热实例单列。
2. [Worker](../../internal/compute/workloads/prepared.py) 在加载前启动 8001 的 /ping，保持 204。激活、核实引擎与 CUDA、完成隔离 256×256 预热、解码 PNG 并清空预热队列、历史和文件，校验修订后才切 200。业务端口 8000。OFF 与 FlashBoot 首次冷启动样本须有此前未出现的 boot_id。按实际请求匹配同一 boot 的 activated、engine_ready、warmup_graph、warmup、ready_200、generation，核对启动落在发单窗口且同 boot 没有更早的出图。OFF 缺 activated 或复用旧 boot 时按热命中退出。仅 FLASHBOOT 的已知同一 Worker，在发单前已通过两次零费率归零观察、发单后 startedAt 严格前进到本次发单窗口，且沿用其已验证 boot_id 并匹配本次请求及出图哈希时，分类为 flashboot_resume。恢复样本保留真实出图耗时和 generation，不补写 activated 或 ready_200。首个 512×512、seed 42 请求须核对 checkpoint_cached、sampled、decoded 均为 true，并用 request_hash 和 png_sha256 关联交付。父子阶段不累加，不记录提示词、签名地址、凭据或原始平台日志。
3. [LOAD_BALANCER](https://docs.runpod.io/serverless/load-balancing/overview) 无可用 Worker 的冷等窗口按 120 秒控制，含调度与拉镜像。平台 initTimeout=600 秒不能延长接入等待。端点 timeout=300000 ms，Worker 单请求限制 285 秒，须在窗口内完成推理和持久交付。另记 POST→202、POST→PNG、释放时间及成本。超限或断连按原键对账，未决不换键，保留认领与结果证据。中途中止按第 7.3 节立即回收算力。超窗组合退出候选。
4. 在相同冷态下先按成功交付与上述窗口筛选，再比较 POST→PNG 和单次总成本，持平保留 A。固定胜出镜像、回执、卷、区域、卡型、idle_seconds、请求及并发，仅切换 `OFF` 与 `FLASHBOOT`，建独立修订并回读。首轮与再次自然归零唤醒分列。按平台直接证据分别标全冷、宿主缓存、FlashBoot 命中或未知。开关值、耗时和进程内缓存均不能证明命中。报告各组样本数、失败、阶段耗时、命中率和费用。证据不足保留未知，禁止据单样本升默认或推断分位数。

### 7.3 统一预算与执行顺序

2026-12-20 用户将 T2 累计硬上限从 $5.00 调至 $6.00。保留 $1.00 清理与尾款缓冲，共用 $5.00 停止线。下表约束各组的最大累计敞口，各组限额不能相加作为可用余额。第 7.5–7.7 节保留当时的上限和停发记录。原始余额、已结算挂钟和未决费用继续结转。

| 用途 | 上限（USD） | 放行条件 |
| --- | ---: | --- |
| RunPod 镜像及 FlashBoot 矩阵 | $2.85 | 串行试跑，预留空闲及失败等待费用 |
| Modal 客户交付 | $0.95 | 同修订捕获、自然归零后首次客户请求、媒体与账本 |
| 跨云正反切换与同参隔离 | $0.95 | 在途旧任务和新路由独立核验，禁止并行空烧 |
| 共用准备与杂费 | $2.45 | CPU、卷、R2、GHCR、存储与网络均入账，不给推理补额度 |
| 清理与延迟尾款 | $1.00 | 只能用于停止、回收和迟到费用 |

**总计 $6.00 硬上限，$5.00 停止新增工作。** 从第一项准备前采集隔离账号余额、计量、账单和资源 ID 基线。以整数微美元累计，取余额差、计量和保守预测的较高值，含未出账、已承诺费用与下一步最坏开销。不得重置基线或用余额回调抵销。到停止线、预测无法覆盖清理、缺隔离凭据、报价或独立监控失效均停发，启动回收。

**第 3 轮预算结转。** 按调用 ID 记录分组、平台、单笔预留、每秒费率与单调时钟起点。已结算挂钟累计只增不减。准入基数取三者的历史高水位，即各平台计量差之和加未出账、各组保守预测之和及各组挂钟结算之和。再加全部在途预留和拟发单预留，必须小于 $5.00，加上清理预测与 $1.00 中的较大值必须不超过 $6.00。每组取预测与已结算较大值，加本组在途及拟发单预留，不能超过该组上限。已超过预留时长的在途调用按更高的实际挂钟上界计入。

只有原单终态和两次归零取证完成后才能结转。跨云连续客户单可在验证终态后加算 idle_seconds。结转按挂钟秒数加 30 秒后乘每秒微美元，向上取整，原子替换该笔在途预留。同键重放不新增调用。最终续跑获准在两云算力和在途执行均结清、账单重新核对后以原基线累计净差加 $0.30 未出账余量对齐起始投影，原始基线与历轮保守记录完整保留。本轮新增挂钟和预算峰值维持单调，$5 停止线、$6 硬限额与 $1 清理缓冲照常生效。

- Modal 只对白名单发布。用 [平台取证](../../scripts/compute/modal_zero.py) 按任务 ID 匹配 INFO 消息。SDK 1.7.1 的 UNSPECIFIED 需平台创建与 capture_ready 同现，或平台恢复与 revalidated 同现且无激活或捕获。冲突记未知。[探针](../../scripts/compute/probe-m92.py) 另验新容器、引擎保留、采样、解码与交付哈希。实取 `/v1/media/` 并核对单次结算和冻结清零。
- 用相同输入连续发两个不同请求，核对独立输出、执行及媒体路径，再同键重放确认没有新增执行或扣费。Modal → RunPod → Modal 两个方向均须在旧任务已派发、尚未完成时替换路由。旧任务沿原修订交付，新任务走目标修订。仅 queued 无效。未遇新卡售罄时 `9a19b18` 仍记未验证。
- 中途失败立即排空并停止算力，独立确认两云活跃计算资源为零、费率 $0/hr、网关停监听。保留卷、镜像、配套授权及原请求证据，保存 ID、摘要和准备回执。续跑核对同账号、卷 ID 和固定摘要，只读验证必须下载 0 B。
- 全部完成或决定永久终止时按本轮资源 ID 做最终清理和独立回查。Modal 活跃 App、容器、临时卷、Secret、Proxy 令牌归零，原有共享卷保持原 ID。RunPod Endpoint、Pod、临时 Global Volume、Registry Auth 归零且费率 $0/hr。鉴权复查临时 GHCR 私有包 404，R2 测试前缀清空，回环网关停监听。不能用删除回执替代复查。未清项与延迟尾款保留待核实，跨云验收通过前不启动 M9.3。

### 7.4 T2 协调脚本与独立监控约定

[runpod_round.py](../../scripts/compute/runpod_round.py) 通过隔离网关串行激活预登记的 RunPod 草稿。独立控制进程负责选镜像、准备和回收。T2 在仓库外的空实验目录运行，网关使用该目录的独立 SQLite `test.db`，测试模型 `sdxl-acceptance` 须尚未发布。仅限获准直连，沿用第 6 节的准备、凭据隔离和排空要求。准备前启动独立计量与回收进程，实验结束前不得退出。缺少这个进程或任一必要凭据时禁止开跑。

- 入口要求 `RELAYMUX_M92_LIVE=1`、`--approved-isolated-test` 和 `--run m925-<8至40位小写字母、数字或短横线>` 同时成立。默认网关为 127.0.0.1:18979。环境注入 `RELAYMUX_PREPARE_EGRESS=direct`、互不相同的 `RUNPOD_API_KEY`（管理）和 `RUNPOD_INFERENCE_KEY`（推理）、Modal 1.7.1 隔离令牌和回环测试会话、CSRF、客户密钥。独立进程另行保管清理权限。禁止把凭据写入实验文件。
- `experiment.json` 固定 run、isolated、runpod_account（账号 ID 哈希）、modal_identity（令牌 ID 哈希）、blueprint、actual_gpu、baseline、settled_micro、reserve_micro、cases 和 resources。baseline 含 at（Unix 秒）、runpod_balance、modal_meter、modal_bill、other_meter。金额均为整数微美元。reserve_micro 和 rate_micro_per_sec 按 runpod、modal 分别设置。按本轮报价，RunPod 每秒至少 373 微美元，预留 600 秒初始化、闲置与 30 秒余量。Modal L4 含 CPU 和内存按每秒至少 250 微美元，按 750 秒执行与 900 秒启动中的较长者加闲置与 30 秒余量预留。闲置 10 秒时分别为 238,720 和 235,000 微美元。settled_micro 逐组继承此前挂钟和未决保守上界，缺项阻断。matrix 最多 5 个正式样本，另按端点独立预留初始化，modal 2 笔，cross 5 笔，两个在途请求分别占用预算。按最坏时长、闲置和报价算不出安全上界时停发。
- cases 绑定 deployment、artifact、revision、blueprint。Modal 需有未发布的 control_ready 修订、app、mode、version 和 functions（web、worker）。T2 对 B0、B1、B1 控制操作后的双零观察窗均为 300 秒，仍要求同一完整分钟显式双零、两次观测间隔至少 5 秒、发单前证据不超过 60 秒。独立 Modal 旧轮次仍用 180 秒。
- RunPod 为 archive 和 image 各登记初测、flash-、off- 三份不同草稿。复测 OFF 必须同制品，FLASHBOOT 只变开关。每次切换前确认端点清单为空且无下一页。协调器写入 `select-<case>.json`，控制进程选定固定摘要镜像和有效的 CPU 回执后，以 `selected-<case>.json` 回传一致的 run、deployment、artifact、revision。协调器预留初始化、通过网关部署、登记远端 ID，回读唯一端点和 control_ready。上一端点须先排空并按 ID 确认 404。比较两种 OFF 路径后，先测胜出布局的 FLASHBOOT 两次，最后用同制品的新 OFF 修订复测并保留给跨云切换。
- 初始 Worker 观察到符合 7.2 的稳定 IDLE 且实时费率为零即可进入正式首单。初始化独立预留，移除引导调用。每笔完单后从 idleTimeout + 5 秒开始观察，按原键收敛。
- A/B 首轮仅 lb_window、trial_timeout、worker_window 或 warm_worker 可退出冷启动候选并进入对账。用原幂等键只查不发，匹配作业、请求、制品、部署与修订，确认终态及归零后结转并记录 window_exceeded。仅有一组有效时保留该组，双失败、未决、漂移、预算或安全异常立即停发。协调脚本仅记录候选，最终选择还需复核冷态可比性与全部费用。Modal 用 seed 43 捕获，seed 42 验证客户恢复，避免命中同一采样结果。
- 独立进程原子刷新 `heartbeat.json`。每次校验 run、at 和 runpod_at（25 秒内）、modal_at（120 秒内）、armed、isolated、credentials_verified、cleanup_ready 和空 reason。两项平台时间未单列时取 at，仅限同步采样。Modal 账期汇总单独退避重试，不更新失败读取的时间戳。运行状态的单次只读超时丢弃未完成的观察对，仍使用原 300 秒截止点。附与 baseline 同名的现值、unbilled、cleanup、按 matrix/modal/cross/shared 分摊的累计 projected 和按平台计的单笔最坏增量 worst_next。wakeups 按端点 ID 累计 Worker 状态、身份、startedAt 与 boot_id 变化。worker_at 记录该端点观察时刻，boots 记录先前观察的 boot_id，须覆盖控制动作前后。active_claims 仅含已核实 R2 持久认领且无终态的请求哈希。outputs 按请求哈希关联端点哈希 endpoint、png_sha256 和 Worker 日志中的 output_hash。正式样本关联当前 Worker 的系统拉取区间或 FlashBoot 恢复记录。小于 1 秒的匹配拉取记宿主缓存，明确恢复记录记 FlashBoot 命中，未能关联时记 unknown。
- resources 按脚本 RESOURCES 列举本轮各类 ID 的 SHA-256。独立进程持续补记动态分配的容器等资源。成功或异常均以 `cleanup-request.json` 通知回收，异常另写 HALT。中途暂停传 compute_only=true，回执须核对已清的 App、容器、Endpoint 和 Pod，以及 retained 中的卷与包 ID 哈希，不能当作全清。若进程失联，监控须自行触发停发和排空。最终全量回查后提交 `cleanup.json`，含 run、at、independent、gateway_stopped、shared_volume_unchanged、rate_micro_hour、total_micro、各类已回查哈希 checked、剩余数 remaining、包哈希对应的 ghcr 状态码。协调脚本再查端点 404 与本机端口。240 秒无完整回执即失败，独立回收继续。禁止清掉 claim 后重跑。

本地 [RunPod 演练](../../scripts/compute/check-runpod-round.py) 和 [Modal 分类回放](../../scripts/compute/check-modal-classifier.py) 使用脱敏字段、模拟对端、回环 HTTP 和临时 SQLite，不产生实机验收结论。

收官轮可提交 phase=closing，只登记胜出预装镜像的 FLASHBOOT、OFF 与 Modal 修订。原始余额和计量基线继续沿用。保留已完成的镜像对照和 Modal 客户证据，跨云前仅执行新修订所需的管理试跑。两种 RunPod 配置保持同一镜像摘要和运行参数。恢复样本单列且核对新旧 startedAt，控制面前后仍须核对零费率与 Worker 变化。

### 7.5 T2 实机预检中止（2026-12-19）

**第 1 轮于北京时间 17:27 在访问云账号前停止。** 当时进程缺少 `MODAL_TOKEN_ID`、`MODAL_TOKEN_SECRET`、`RUNPOD_API_KEY` 和 `RUNPOD_INFERENCE_KEY`。未取得隔离 R2 HTTPS 桶、GHCR 私有包读写及删除权限的可验证配置。未借用本机其他登录态。脱敏预检记录保存在工作区 `.archive/m925-live-evidence/T2-preflight-20261219.json`。

- **费用与资源**　首轮云端请求、镜像推送和新建资源均为 0，新增操作支出 $0.00。未采集账号余额、计量或资源清单，前后差额、实时费率、共享卷状态、GHCR 404、R2 空前缀与远端零残留均未核验。不得将未采集项记为零。未启动实验网关，18979 端口无监听。
- **本地验证**　Docker 28.0.1 的 linux/amd64 引擎可用，Go 1.27.0 离线构建 Windows 网关成功，已移除临时二进制。`uv --offline` 与 Windows Python 启动器均未找到 Modal CPU 准备所需的 Python 3.11。协调器在任何远端查询前拦截缺失、不合格式或复用的 RunPod 管理与推理密钥。Go 架构和计算包、Modal 分类回放 3/3、RunPod 离线演练 16/16 通过。
- **实机待验**　RunPod 两种镜像与 FlashBoot 均无新样本，无法判定胜出路径或 120 秒和 285 秒窗口是否达标。Modal 未执行客户取图、恢复分类及结算核验。保留第 6.8 节管理试跑结论和默认 `snapshot_mode=off`、`flashboot=OFF`。

**第 2 轮在创建资源前停止，阻塞项改为预算预留。** 已找到本轮授权的隔离凭据。RunPod 管理密钥可查账号，推理密钥访问同一管理接口返回 403。GHCR 拉取、推送、删除权限分开核验。在断网、只读的本机控制容器中，Python 3.11.18 和 Modal 1.7.1 通过 23 项准备测试及归档、预装各两项 CPU 函数序列化回放。宿主机隔离进程补齐 `modal[api-proxy-support]==1.7.1` 后，SDK 与 CLI 计量一致。

本地构建 `linux/amd64` 的 `prepared`（129,428,882 B，约 3 秒）与 `comfyui`（7,518,353,011 B，约 423 秒）成功。两镜像各 10 个工作负载文件均与工作树一致。断网复核预装镜像内 28,582 个文件，四线程校验耗时 9,780 ms，摘要与串行算法一致。已移除本轮临时镜像标签。以上均为本机数据，未取得 GHCR 清单摘要或云端冷启动样本。

按 [RunPod 计费规则](https://docs.runpod.io/serverless/pricing)计入 Worker 冷启动。REST v2 目录返回 ADA_24 的 RTX 4090 标价 $1.34/小时。现有驱动允许初始化 600 秒，LB 冷等 120 秒不能保证 Worker 同时停计费。按第 2 轮当时固定、逐笔不返还的旧规则，用实时报价离线运行 `Budget.check()` 得到以下结果。

| 预留情景（仅 GPU） | 单笔微美元，向上取整 | 5 笔预留 | 分组上限 | 首次拒绝 |
| --- | ---: | ---: | ---: | ---: |
| 镜像与 FlashBoot，仅 600 秒初始化 | 223,334 | $1.116670 | $0.90 | 第 5 笔 |
| 双向切换与隔离，共用固定预留，按 600 秒初始化 | 223,334 | $1.116670 | $0.65 | 第 3 笔 |
| 同一跨云组，即使缩为 120 + 285 秒 | 150,750 | $0.753750 | $0.65 | 第 5 笔 |

跨云组实际计划 3 笔 RunPod 和 2 笔 Modal，同键重放不新增预留。表中两种跨云情景互斥。上述金额仅用于检查放行条件，不代表账单或运行时长。未启动实机轮次及其独立计量与回收进程，未推包或部署。需在保持 $2.40 停止线与 $0.60 回收缓冲的前提下，重新核定可强制执行的单笔上界及分组预留，再采基线。不得用历史平均耗时代替上界。

只读复核中 RunPod 余额 $9.3710912758、实时费率 $0/小时，Modal 计量 $0.52326545、已出账 $0，前后均无变化。GHCR 两个候选包鉴权查询均为 404，R2 两次只列举本轮独立前缀，结果均为空。R2 标准存储账户月累计操作数从 191,137 增至 191,211，含其他活动，不能将差额全部归给本轮。按[免费额度](https://developers.cloudflare.com/r2/platform/pricing/)估算本轮两次列举新增 $0，未取得独立结算单。未产生推理样本。脱敏记录见工作区 `.archive/m925-live-evidence/T2-preflight-20261219-r2.json`。

### 7.6 T2 第 3 轮实机记录（2026-12-19）

#### RunPod 控制面与 CPU 准备

使用一个临时 Global Volume、同一连接及 EU-RO-1 的 cpu5c（4 vCPU）。四个独立 CPU Pod 各只执行一次。两种私有 GHCR 清单均通过匿名 401、只读授权 200、标签与固定摘要及镜像配置摘要校验。表中秒数来自 CPU 准备命令，包含启动和回收，不能用作客户延迟。

| 路径 | 首次准备 / 下载 | 第二个 Pod 复核 / 下载 | 镜像清单 SHA-256 | 运行时 SHA-256 |
| --- | --- | --- | --- | --- |
| prepared 归档 | 276 s / 6,938,081,905 B | 79 s / 0 B | `5785a8281124a5fa6b90977934d229cf4204bb5695834aa59052e60d823ef4a2` | `c14dea0ca5a7c223915069f6ef4d30168363d29d4138f98345db9b5ee421658a` |
| comfyui 预装 | 226 s / 0 B | 55 s / 0 B | `87e2bb1163d4f0273e454ae8cd360c05e721b2ba17df13b1bcce1d74426e0ce4` | `3cd3dbe335db6194c58d691decc1c764c673aca446188e188d301f350ebc7a2f` |

预装路径复用了已就绪的权重。不能把两次首次准备相差的 50 秒归因于预装。三个 LOAD_BALANCER 端点均绑定 ADA_24、EU-RO-1、0–1 Worker、闲置 10 秒。归档 OFF、预装 OFF、预装 FLASHBOOT 分别用 5.05、5.07、5.58 秒达到 `control_ready`。REST v2 返回的卡型均为 RTX 4090。

**首单前归零未获证实。** 归档 OFF 的系统日志从拉取到下载完成约 4 秒。部署后未发推理，21 次列表观察跨 292.7 秒，同一 Worker 始终为 `IDLE`，`summary.total=1`。预装两个端点只观察到 `INITIALIZING`。即使费率为零，也不能把列表中的 Worker 算作已归零。此时 Modal 资产清单查询超时，触发排空回收。没有原试跑键或 GPU 推理，不能用 `window_exceeded` 略过发单前的归零检查。首图、预热、两项 LB 时限、控制面零唤醒和 FlashBoot 命中均未验证。暂保留 `flashboot=OFF`，尚无胜出镜像。下一轮先在无推理的独立端点验证两次间隔至少 5 秒的空列表，再启动对照。

#### Modal 实测

清单查询改用单次异步上下文内创建并关闭的客户端，复查临时卷已删除，原卷 ID 未变。沿用最初的计量基线、同一预装镜像摘要和分组累计，在独立前缀单测客户链路。控制容器使用 Python 3.11.18 和 Modal 1.7.1。两次均使用 L4、`snapshot_mode=gpu`、`idle_seconds=10`、最小容器数 0，各自独立部署，未跨修订拼接样本。

- 首次预置 / 只读复核 195 / 45 秒，复核下载 0 B。管理作业 103.9 秒完成，`UNSPECIFIED` 与同任务 `SNAPSHOT`、`capture_ready` 81,446 ms 联合判为 `created`。发布后首个客户 POST 未通过网关，未生成任务，客户用量和冻结均为 0。复查发现只有密钥允许该模型，账户等级的裸通配符不匹配白名单。停止后清理并独立复查。
- 复验使用单独的普通客户账户，账户等级和密钥都只允许 `sdxl-acceptance`。CPU 预置 / 复核 183 / 78 秒，复核下载 0 B。两云预装摘要一致。部署至 `control_ready` 25.5 秒，B0 管理作业 117.8 秒完成。B0 的 `capture_ready` 为 87,937 ms，protobuf 为 `UNSPECIFIED`，同任务平台标记 `SNAPSHOT`，判为 `created`。平台双函数零值与 CLI 空容器列表通过，间隔 5.119 秒的两次观察后，发布白名单模型并发起客户请求。

**B1 客户交付与账本通过。** 同修订、seed 42。POST `/v1/images/generations`、轮询 `/v1/tasks/{id}`、取回 `/v1/media/` 并完成 512×512 PNG 校验共 20.907 秒。PNG SHA-256 为 `df894c243c58c4ddb8ef9f76083daa5598150fb8e8a62f169a6e17f3bee12a06`。该客户任务仅有一条 HTTP 200 用量，零售价 0。用户与密钥各自的冻结从 1,000 微美元归零，冻结记录为 `settled`，账本两笔 −1,000 和 +1,000 相抵，余额保持 1,000,000 微美元。

**恢复分类与控制面分开验收。** 交付后 180 秒内，Web 与 GPU 没有同一个完整分钟的双零峰值，协调脚本以 `zero_timeout` 停发并回收。未执行 B1 后的控制面零唤醒对照。随后只读重查原调用、任务与日志，使用发单前已确认的 B0 归零记录、真实执行句柄及交付哈希运行原分类器。两次 Web 与 Worker 均换容器，B1 的 `UNSPECIFIED` 与同任务 `RESTORE`、`revalidated` 51 ms、`engine_probe` 153 ms、`engine_retained` 224 ms、`generation` 4,437 ms 一致，缓存、采样、解码均为真，判为 `direct_restore`。不把事后归因视为整轮通过。默认仍为 `snapshot_mode=off`。

#### 计量与独立回收

从首次预检到北京时间 21:09:59 的独立快照，RunPod 余额 $9.3710912758 → $9.2695705776，差额 $0.1015206982。创建 CPU Pod 前已出现 $0.077615 扣款，同期五类小时账单无记录，归属待核，预算全计。[Global Volume 请求按日计费](https://docs.runpod.io/storage/globalvolume/overview)，尚无该笔费用的独立归因。Modal 计量 $0.52326545 → $0.59351123，增量 $0.07024578，已出账仍为 $0。两云可见净差 $0.1717664782，过程计量高水位向上取整 $0.181767。R2 Standard 账户月请求数 191,214 → 191,467，含其他活动。GHCR 与 R2 未取得独立结算单，不能将可见净差当最终费用。

所有尝试共用原基线。共享组含未出账预留的累计上界 $0.320396，剩余 $0.079604。按本轮为一次新卷及存储网络预留的 $0.13，重建整套矩阵将超过 $0.40 分组上限。停止新增工作，未动用 $0.60 清理缓冲补贴推理。监控的最高总敞口 $0.912917，低于 $2.40 停止线。

三个 RunPod 端点均已排空停止，逐 ID 复查 404。Pod、临时 Global Volume、Registry Auth 及网络卷均为 0，实时费率 $0/小时。Modal 活跃应用、任务、临时卷、Secret、Proxy 令牌均为 0，原有共享卷 ID 哈希未变。各临时 GHCR 包鉴权复查 404，已使用的 R2 独立前缀均为空，回环端口停监听。上传中断、客户端超时及恢复后的只读复核均保留在工作区脱敏证据 `.archive/m925-live-evidence/T2-live-20261219-r3.json`。

### 7.7 T2 续跑与保卷暂停（2026-12-20）

**Modal 单修订客户交付与控制面零唤醒通过。RunPod 未取得归零首单，尚无镜像或 FlashBoot 胜者。** 验收 A 保持未通过，M9.3 未启动。脱敏证据在工作区 `.archive/m925-live-evidence/T2-live-20261220-r4.json`，沿用第 7.6 节之前的首次计量基线。下文时间为北京时间。

#### 旧卷核验与复用

上轮 `m925-8692aa75fd03` 曾报清卷异常。独立清单复查时已无该临时卷，只剩原共享卷且 ID 哈希不变，未重复删除。两云算力为零，RunPod 费率 $0/小时，旧包均为 404，旧测试前缀为空。原引导单到期加 60 秒后核对原键，端点与认领、进度、结果均为 404，未补发。

续跑 `m925-ddf2aaffa561` 复用同一 RunPod Global Volume、Modal v2 临时卷和两个私有包。镜像清单摘要与第 7.6 节相同，匿名 401、只读授权 200。新卷归档摘要为 `bea2c2e33101aeea283dc19837ae0f13257a4447f1bcaba4d77918585bebaf1b`，两云预装运行时摘要相同。每份准备回执绑定 6,938,081,905 B 权重。下表为 CPU 命令用时，三次续跑均只读复核，九次下载量均为 0 B。

| 目标 | 首次准备 / 复核（秒） | 续跑 2（秒） | 续跑 3（秒） | 续跑 4（秒） |
| --- | ---: | ---: | ---: | ---: |
| RunPod 归档 | 275 / 79 | 97 | 172 | 248 |
| RunPod 预装 | 226 / 45 | 234 | 53 | 275 |
| Modal 预装 | 268 / 40 | 41 | 45 | 43 |

#### Modal 客户及控制面

为独立验证上轮超时项，最后一次先做 Modal，再测 RunPod 预装路径。L4 单修订、0/0/1、闲置 10 秒，显式启用 GPU 快照，SDK 1.7.1 两次均报 `UNSPECIFIED`。

| 步骤 | 交付及任务证据 | 观察起点至双零取证 / 两次观测间隔 |
| --- | --- | --- |
| B0 管理试跑 | 108.598 s。平台 `SNAPSHOT`，`capture_ready` 83,572 ms，判定 `created` | 155.967 s / 5.130 s |
| B1 白名单客户 | 29.242 s。平台 `RESTORE`，新容器无重新激活或捕获，`revalidated` 512 ms、引擎探测 139 ms、保留 187 ms、生成 4,338 ms。判定 `direct_restore` | 210.999 s / 5.116 s |
| B1 后控制操作 | 媒体哈希一致。Web 与 Worker 调用数各保持 2，容器集合与终止时间不变，零新增唤醒 | 112.505 s / 5.124 s |

前两组从交付后的观察起点计时，第三组从控制读取完成计时。每组均在 300 秒内取到 Web 和 Worker 同一完整分钟的零峰值。前一次续跑虽在 26.100 秒交付，控制观察中断，未计作通过。延迟账期汇总单独重试，允许 120 秒陈旧期，本地心跳和 RunPod 余额、实时费率仍要求 25 秒内更新。

客户通过 `POST /v1/images/generations`、任务轮询和 `/v1/media/` 取得 512×512 PNG。测试零售价为 0。原路由只有一条用量（HTTP 200、收费 0），用户与密钥冻结归零，账本 −1,000 和 +1,000 微美元相抵，余额仍为 1,000,000 微美元。

#### RunPod 初始化与失败边界

两次引导均为 EU-RO-1、ADA_24、RTX 4090、0–1 Worker、闲置 10 秒、`flashboot=OFF`。下表来自不同轮次的初始 Worker，均未先证实空列表，不能作受控冷启动对比。平台拉取区间不代表客户端首单耗时。

| 初始 Worker | 拉取至下载完成 | 权重校验 | 运行时 | 激活合计 | 引擎启动 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 旧归档 | 5 s | 37.104 s | 校验 37.928 s，解包 10.941 s | 86.003 s | 8.049 s |
| 续跑 4 预装 | 268 s | 59.503 s | 摘要 26.942 s | 86.447 s | 13.094 s |

本轮归档尝试先遇计量读取超时，后遇初始 Worker 长驻 IDLE、没有应用启动证据。预装端点经历 THROTTLED 和 IDLE，引导后出现引擎就绪日志，约 150 秒后应用启动超时。与 [Worker 的 256×256 预热截止时间](../../internal/compute/workloads/relaymux_worker.py) 相符，未获得 `warmup_graph`、`ready_200`、认领或出图证据。缺少预热图内部耗时，不能断言是权重加载或 GPU 性能所致。未验证 120 秒冷等、285 秒处理窗、控制面零唤醒或 FlashBoot 命中。保持 `snapshot_mode=off`、`flashboot=OFF`。

#### 预算停发与两级回收

独立看护观察到最高敞口 $3.984560。仅按每笔预留起点至端点确认删除的挂钟加 30 秒，初始化与引导分别计 $0.252944 和 $0.124457。即使只取续跑前结转、B0/B1 结转和上述两项，合计已达 $3.788296。再预留一次 RunPod 初始化至少达到 **$4.027016**，尚未加新 CPU 准备，已越过 $4.00 停止线。这里给出的是准入下界，未释放未决预留，未重置累计值，未动用 $1.00 清理缓冲。

2026-12-20 01:37:39 复查，RunPod 余额 $9.3710912758 → $8.8049875591，差额 $0.5661037167。Modal CLI 与 SDK 一致，计量 $0.52326545 → $0.68405952，增量 $0.16079407，已出账 $0。两云累计可见净差 **$0.7268977867**，计量高水位向上取整 $0.726898。R2 账户月请求数 191,214 → 191,851，含其他活动。尚无本轮独立 R2、GHCR 结算单，保留的卷可能继续产生存储费。上述净差不能作为最终总费用。

- **算力已清。** 01:16:07 确认预装端点删除。01:37:08 已过原引导单截止时间 64 秒，原键对应的端点、认领、进度、结果均为 404，判为到期未认领。保留原 SQLite `dispatch` 记录，不补发、不当作正常终态。三次 RunPod 部署均逐 ID 复查 404，Endpoint、Pod、Modal 活跃 App 和任务均为 0，RunPod 实时费率 $0/小时，回环网关停监听。
- **续跑资产保留。** RunPod Global Volume 和 Registry Auth 各 1，Modal 临时卷 1、Secret 5、Proxy 令牌 4，共享卷 ID 未变。两个 GHCR 包授权查询均为 200，R2 本轮独立前缀 14 个对象，其中最后一次续跑 7 个。资源 ID、固定摘要和准备回执保存在隔离目录，续跑前必须重新核验归属。整轮完成或明确终止后再全清，并独立复查 GHCR 404 和 R2 空前缀。

### 7.8 RunPod 预热修复与续跑（2026-12-20）

RunPod ComfyUI 激活时，在校验权重的同一遍顺序读取中，将已核对的字节写入容器私有的 `/tmp` 目录。checkpoint 链接只在全部校验通过后建立，失败时移除落盘副本。Modal 仍沿用原有挂载与快照恢复路径。轻量 prepared 及预装 comfyui 使用相同校验逻辑，准备清单与预装运行时摘要不变。

预热记录提交、队列与 ComfyUI 节点切换耗时，包含 checkpoint、采样与解码。只记录固定枚举与计时。节点进度依赖 [ComfyUI WebSocket 事件](https://docs.comfy.org/development/comfyui-server/comms_messages)，历史与队列用于判断待处理和完成。150 秒预热时限、健康检查与保守预算准入照旧执行。断网容器已复核 checkpoint 可读且源卷修改不会改变本地副本。两种镜像实机胜负由归零首单的完整时间窗和可比证据决定。

本轮复用权重卷与准备回执，不重复单独执行已验收的 Modal 客户闭环。保留首次两云余额与计量基线，以及上轮独立看护较高的投影。准入沿用 $3.876794 已结转保守基数，照常另计新准备、在途预留和清理缓冲。

#### 实测结果

使用原 Global Volume 与 Modal v2 卷核验新镜像，RunPod 归档、预装和 Modal 的 CPU 复核分别为 118、268、158 秒，三次下载均为 0 B。新旧镜像分别保留在私有包。新包通过匿名 401、授权 200 和清单摘要固定。Modal 新修订只到达控制就绪，沿用第 7.7 节已通过的客户闭环证据。

RunPod EU-RO-1 的 RTX 4090 轻量归档 OFF 初始引导通过。权重校验及落盘 32.271 秒，运行时校验与解包合计 49.403 秒，激活合计 81.684 秒，引擎就绪 9.048 秒。预热节点观测中 checkpoint 2.228 秒、采样 2.094 秒、解码 0.097 秒，预热合计 5.137 秒。启动至 `ready_200` 为 96.366 秒，管理引导 110.965 秒交付 PNG。验证从容器本地副本加载后，归档引导未复现此前的预热超时。该引导开始前没有归零证据。

**归零取证仍阻断。** 配置回读为 0–1 Worker、闲置 10 秒。引导后 190 秒观察窗内共 26 次成功读取，列表持续返回两个未标为陈旧的 `IDLE` Worker，期间实时费率已归零。保留双空列表要求。端点触发 `zero_timeout` 后清除算力，没有发正式冷单。镜像对比、FlashBoot、跨云切换和 `7f58ff3` 仍待验证。`9a19b18` 未触发整租售罄条件。

独立回查 RunPod 端点均为 404，Endpoint、Pod、Modal 活跃 App 和任务均为 0，RunPod 费率 $0/小时，回环网关停监听。保留 RunPod Global Volume 和 Registry Auth 各 1，Modal 临时卷 1、Secret 6、Proxy 令牌 5，原共享卷不变。两代四个 GHCR 包授权查询均为 200，R2 本轮前缀共 17 个对象。正式验收或永久结束后执行全量清理。

累计保守敞口峰值 $4.467781。两云可见净差 $0.7418429793，RunPod 余额 $9.3710912758 → $8.7900423665，Modal 计量 $0.52326545 → $0.68405952，已出账 $0。R2、GHCR、在存卷及延迟尾款尚未最终结算。脱敏证据见工作区 `.archive/m925-live-evidence/T2-live-20261220-r5.json`。`acceptance_A=false`、`allow_M93=false`。

### 7.9 T2 最后一轮对照与回收（2026-12-20）

复用上轮的两张固定摘要私有镜像及原 RunPod、Modal 临时卷。归档、预装及 Modal 三项回执复核分别耗时 224、259、41 秒。FlashBoot 前刷新预装回执耗时 283 秒。四次下载量均为 0 B。两云观测净差按原始基线计 $0.786387，添加 $0.30 未出账余量后起始投影 $1.086387。沿用 $5 停止线、$6 硬上限和 $1 清理缓冲。

旧轮两个 IDLE 条目的脱敏回放通过，两次观测间隔 10.315 秒。实机也取得带 IDLE 条目的零费率观察，只有随后的新 boot_id 和完整出图链才计为容器冷启动。以下时长保留三位小数。

| 布局及开关 | 容器 ready_200（秒） | 发单至就绪（秒） | 管理首图（秒） | 预热（秒） | 结论 |
| --- | ---: | ---: | ---: | ---: | --- |
| 轻量归档 OFF | 136.457 | 超窗 | 完成 | 5.124 | 超过 120 秒窗口。原单对账结清后退出候选 |
| 预装 OFF | 110.747 | 114.120 | 124.106 | 4.190 | 唯一合格布局，控制面零唤醒通过 |
| 预装 FLASHBOOT 首次 | 78.315 | 85.945 | 97.814 | 7.496 | 合格，控制面零唤醒通过，命中状态未知 |
| 预装 FLASHBOOT 复测 | — | — | 完成 | — | 缺少全新启动证明，按热命中拒绝列入冷样本 |

归档校验及解包耗时 71.447 秒，权重校验及落盘耗时 51.382 秒。预装 OFF 的本地运行时校验仅 3.392 秒，权重校验和落盘耗时 94.715 秒。发单前的平台日志显示预装 OFF 镜像拉取为 175 秒，归档和 FLASHBOOT 首次的拉取起止落在同一整秒。这些拉取记录发生于前置观察之前，没有并入首图延迟。首个 FLASHBOOT 样本缺明确恢复标记，性能差异不归因于 FlashBoot 命中。默认仍为 snapshot_mode=off、flashboot=OFF。

第二次 FLASHBOOT 发单前，两次平台观察均为零活动、零费率且 IDLE 集合一致。原单最终完成，冷启动校验报 warm_worker。说明这类平台观察足以作为发单前条件，容器冷启动仍须由请求对应的启动链独立证明。本轮在复测处中止，4 条执行均为 completed。未进入 OFF 复测、跨云双向在途切换和 7f58ff3 实机重放。9a19b18 未触发售罄条件。acceptance_A=false，allow_M93=false。

独立回查确认 7 个已用端点均为 404，两云算力为零，RunPod 实时费率 $0/小时，本地网关停监听。原共享卷哈希未变。中止按两级规则保留 RunPod Global Volume 和 Registry Auth 各 1，Modal 临时卷 1、Secret 7、Proxy 令牌 6，两代共 4 个授权可见的私有包及 R2 本轮前缀 29 个对象。全量清理留在最终完成或明确终止时执行。

累计保守敞口峰值 $1.952153。RunPod 余额 $9.3710912758 → $8.5660666332，Modal 计量 $0.52326545 → $0.69405952。两云可见净差 $0.9758187126，Modal 已出账 $0。R2、GHCR、在存卷和延迟费用尚未最终结算。脱敏证据见工作区 `.archive/m925-live-evidence/T2-live-20261220-r6.json`。

### 7.10 T2 跨云收官与独立清理（2026-12-20）

**T2 实机闭环通过。** 续跑复用现有两张已固定摘要的私有镜像，以及 RunPod Global Volume 和 Modal v2 临时卷。三段续跑各完成两次 CPU 只读复核，权重下载均为 0 B。保留第 7.7 节 Modal 客户交付与控制面零唤醒证据，跨云阶段仅为新修订补一次发布前管理试跑。

| RunPod 预装镜像样本 | 发单至就绪（秒） | 发单至首图（秒） | 证据 |
| --- | ---: | ---: | --- |
| FLASHBOOT 首次冷启动 | 71.094 | 83.190 | 新 boot_id 与完整启动链，控制面零唤醒 |
| FLASHBOOT 二次唤醒 | — | 24.251 | 同一 Worker 和 boot_id，startedAt 从 04:29:27.902Z 前进到 04:32:04.954Z，两次前置观测均为零费率。仅记录 generation，缓存、重新采样和解码均通过 |
| OFF 新修订复测 | 75.607 | 85.149 | 新 boot_id 与完整启动链，控制面零唤醒 |

归档 OFF 在第 7.9 节的启动时间 136.457 秒超过窗口，使用预装镜像作为本工作负载的部署候选。FLASHBOOT 可供这个工作负载显式开启后复验恢复延迟，保留默认 `snapshot_mode=off` 和 `flashboot=OFF`。首轮冷启动与二次恢复分开比较。两轮管理首单用 seed 42，恢复复测用 seed 44，确保保留 checkpoint 后重新采样。此前同 seed 的两张 PNG 与各自产生日志哈希一致，但压缩像素内容相同，拒绝计入恢复证据并保留失败记录。

| 在途切换 | 旧修订出图（秒） | 新修订出图（秒） |
| --- | ---: | ---: |
| Modal → RunPod | 29.110 | 93.449 |
| RunPod → Modal | 54.216 | 20.198 |

两次切换前后均取到旧任务已派发且尚未完成的证据。反向切换直接核对原键的持久认领存在且终态结果尚未写入。旧单沿原修订交付，新单走新修订，客户均经 `/v1/media/` 取回 PNG。`7f58ff3` 同参两单的请求、输出和媒体路径独立，同键重放返回原任务及原图且没有新增执行、用量或扣费。五笔客户任务对应五条唯一用量，用户和密钥冻结归零，账本平衡。`9a19b18` 未触发整租售罄条件。

累计可见净差 **$1.2342017186**。RunPod 余额 $9.3710912758 → $8.3477324072，Modal 计量 $0.52326545 → $0.73410830，已出账 $0。保守敞口峰值 **$3.762994**，低于 $5 停止线，$6 硬上限及 $1 清理缓冲不变。一次 RunPod 余额读取超时触发保卷停机，后续只完成剩余 OFF 和跨云项目。余额及费率允许在原 25 秒时效内重试，失败读数不刷新时间戳。Modal 延迟汇总仍使用 120 秒窗口。最终结算与延迟尾款另计。

最终清理删去所有测试算力、两个临时卷、RunPod Registry Auth、Modal 的 10 个临时 Secret 和 8 个 Proxy 令牌，以及两代 4 个 GHCR 私有包。R2 全部测试前缀删除 67 个对象。恢复清理使用 SDK 按已核验 ID 移除 CLI 未删掉的 Proxy 令牌。另启只读检查确认 10 个已登记的 RunPod 测试端点均为 404，RunPod Pod、Global Volume 和 Registry Auth 为 0，费率为 $0/小时，Modal 活跃 App、任务、临时卷、Secret 和 Proxy 令牌为 0。原共享卷 ID 哈希未变。GHCR 包及版本均为 404，R2 前缀为 0 对象，回环网关无监听。证据按先后封存于工作区 `.archive/m925-live-evidence/T2-live-20261220-r7.json` 至 `T2-live-20261220-r9.json`。最终记录 `acceptance_A=true`、`allow_M93=true`、`final_cleanup=true`，提交 CTO 复审。

## 8. M9.3 多阶段冷启动约束

H3 Lite、Highspeed、Pro 最少 96 GiB。Serverless 批准配置为最小 Worker 0、缓冲 0、并发 Worker 上限 1、空闲退出 2 秒。默认 `snapshot_mode=off`、`flashboot=OFF`。CUDA 分配器在显式启用 Modal 快照时固定 `expandable_segments:False`。构建与远端启动都核对档位，用户输入无法改写档位。控制面只读观察保留零唤醒要求。

GPU 启动只读挂载中的离线权重，校验后复制至本地，输入、输出与权重路径分离。Modal 适配器设置卷的只读 ACL。RunPod 由启动器按只读用途访问 Global Volume，平台挂载权限隔离待核验。H3 先生成原生视频并写完中间对象，CPU 编排器确认该阶段原 GPU 租约已经释放后才调度 FlashVSR+。专用 Pod 判定需要原分配释放回执和独立复查。第三批离线门禁覆盖拒绝未知档位、禁止保活、快照分配器和释放门槛。各目标实测应同时记录制品写完、GPU 确认释放、下一阶段分配和首次媒体交付时间。[兼容性矩阵与实机验收](m9-multi-cloud-compute.md#20-m93-三批兼容性矩阵2026-12-20)

## 附录 A · H3 不主动保活的历史依据

以下为原稿保留的 Wanflux 聚合样本、历史单价与配置。只用于确定实验假设，不代表本轮 RelayMux 计量或当前报价。

Wanflux 线上 `compute.db` 中，H3 的三个 Modal 端点都已配置保活窗口，最小实例数均为 0。对应蓝图的 `gpu_snapshot_enabled` 均为 0。[RelayMux 的 M8 制品清单](../../internal/compute/artifacts/modal/catalog.json)也保留了这三档关闭快照的配置。最小实例数为 0 允许最终归零，最后一单完成后仍可能产生空闲费用。

| H3 档位 | 线上空闲窗口 | 单实例空闲满窗口的估算成本 |
| --- | ---: | ---: |
| Lite | 60 秒 | ¥0.49 |
| Highspeed | 90 秒 | ¥0.73 |
| Pro | 120 秒 | ¥0.97 |

按原稿采用的 [Modal 单价](https://modal.com/pricing)和历史配置，RTX PRO 6000、6 核 CPU、48 GiB 内存每秒合计约 `0.000942 + 6 × 0.0000131 + 48 × 0.00000222 = 0.00112716` 美元。以 1 美元兑 7.2 元作估算，**H3 Lite 生成 56 秒约 ¥0.45，随后空闲 60 秒约 ¥0.49。单是空闲就可能比生成更贵。** 若连续空闲 300 秒，费用约 ¥2.43。

线上记录能确认保活配置，但缺少逐实例释放时间和逐单账单，无法确认每单的实际空闲费用。[Modal 缩容规则](https://modal.com/docs/guide/cold-start)允许提前回收，保留 GPU 期间仍可计费。归零前的空闲费用和持续存在的存储费用都要计入成本。

### 线上请求间隔与耗时

2026-12-02 至 2026-12-18（UTC），Wanflux 的 `mm_tasks` 与 `mm_usage_logs` 按任务 ID 关联得到 45 条成功任务，H3 主端点 39 条、Lite 6 条，均为 480p 或 768p。剔除 1 条上报生成时间为零的记录后，按同一端点本次提交距此前任务最晚完成的时间分组。

| 请求间隔 | 样本 | 总耗时中位数 | 生成之外的耗时中位数 | 额外耗时 ≥ 60 秒 |
| --- | ---: | ---: | ---: | ---: |
| 0–60 秒 | 9 | 75.2 秒 | 6.5 秒 | 0/9 |
| 超过 180 秒 | 11 | 174.4 秒 | 110.3 秒 | 11/11 |

其余 24 条包括 22 条与先前任务重叠、1 条间隔在两组之间、1 条缺少前序时间。12 月 18 日三条 Lite 任务均生成 5 秒的 768p 视频，上报生成时间 55.9–57.4 秒，额外耗时 103.2–110.3 秒。

逐单计算 `duration_ms / 1000 − gpu_seconds` 后再取中位数。差值包含排队、启动、预处理、轮询和媒体托管等时间。Wanflux 的 H3 模板会上报 `cold_start_seconds`，但这 45 条任务和用量记录中均未保留该字段。**长间隔与额外等待有关，110.3 秒不能直接当作 GPU 启动或快照恢复时间。** 历史样本跨版本，缺少逐次容器归零和快照命中证据。

### 引擎启动与快照恢复

Wanflux 早期基准记录了从共享卷加载权重并在线量化耗时 162.2 秒，同宿主机文件缓存命中时为 43.5 秒。后来引入 4-bit 文本编码器等优化，上线前复测的 Pro 和 Highspeed 启动分别为 **78.093 秒和 76.595 秒**，峰值显存约 66.2 GiB。这些是不同配置的历史启动样本，不能推算 Lite 的快照收益。

[H3 引擎启动逻辑](../../internal/compute/artifacts/modal/minimax_h3/05_master_audio_output.py)会在恢复后检查 SGLang 子进程，失联时重新启动。只计恢复钩子自身耗时会漏掉平台加载快照的时间。应区分成功恢复、重新拉起引擎和完整冷启动，并验证首个真实任务。

### M8 兼容边界

下表记录后续新修订需要验证的差异。M9.2.5 不修改已固定摘要的 H3 脚本。

| 位置 | 现状 | 对冷启动或正确性的影响 | 后续适配方向 |
| --- | --- | --- | --- |
| [minimax_h3/01_runtime.py](../../internal/compute/artifacts/modal/minimax_h3/01_runtime.py#L458-L470) | `_TIER_RUNTIME_ENV` 未回填 `RELAYMUX_GPU_SNAPSHOT` 与 `RELAYMUX_GPU`，可对照 [YuE2 的快照开关透传](../../internal/compute/artifacts/modal/yue2_music/01_runtime.py#L239) | 远端重新导入模块时，如未收到部署端开关，`ENABLE_GPU_SNAPSHOT` 将回退为 `false`，使 [post_snapshot_restore](../../internal/compute/artifacts/modal/minimax_h3/05_master_audio_output.py#L153-L156) 静默跳过 `reload()` 与 SGLang 存活检查 | 显式传递非敏感配置并验证远端值与部署计划相符。凭据不写入镜像 |
| [minimax_h3/01_runtime.py](../../internal/compute/artifacts/modal/minimax_h3/01_runtime.py#L510)、[04_build_sglang_serve_cmd.py](../../internal/compute/artifacts/modal/minimax_h3/04_build_sglang_serve_cmd.py#L156) | 硬编码 `PYTORCH_CUDA_ALLOC_CONF=expandable_segments:True` | Wanflux 曾因这一分配器配置导致 GPU 快照失败，H3 需验证主进程与子进程 | 参照 [ace_step_15/01_runtime.py](../../internal/compute/artifacts/modal/ace_step_15/01_runtime.py#L261-L271)，开快照时改为 `expandable_segments:False` |
| [minimax_h3/01_runtime.py](../../internal/compute/artifacts/modal/minimax_h3/01_runtime.py#L252)、[05_master_audio_output.py](../../internal/compute/artifacts/modal/minimax_h3/05_master_audio_output.py#L122-L129) | 未设 `HF_HUB_OFFLINE=1`。缺文件时仍调用 `_ensure_weights_and_hybrid_ready()`。可写 `weights_vol` 混放输入输出 | 与新修订禁止 GPU 回源的规则冲突。权重与临时产物未隔离 | GPU 镜像固化离线环境变量，缺文件直接阻断。权重卷改只读，输入输出移至独立存储 |

## 附录 B · 历史故障与回归参考

以下保留原稿从 Wanflux `c6591bd` 和 RelayMux M9.2 提炼的经验。适用范围以第 2 节为准。资源规格、框架差异及多阶段任务经验须按新环境验证，不引入外部运行时代码、凭据、状态文件或客户数据。

### A. Modal 快照与 CUDA 运行时

| 历史现象（证据） | 根因 | 对应回归或候选措施 |
| --- | --- | --- |
| 开启 GPU 快照失败，或切 `cudaMallocAsync` 后 `nano-vllm` 崩溃（`ace_step_15.py:261-271`、`flashvsr_video_upscale.py:144-153`） | `cuCheckpoint` 不支持 `expandable_segments:True` 的虚拟内存段。`nano-vllm` CUDA Graph 在 `cudaMallocAsync` 下异常 | 开 GPU 快照时严禁 `expandable_segments:True`。含 CUDA Graph 的引擎优先用 `expandable_segments:False`（原生缓存分配器） |
| 关闭 GPU 快照开关后容器在 `snap=True` 阶段报找不到 GPU（`aa1563a`） | `enable_memory_snapshot` 与 `@modal.enter(snap=...)` 写死为 `True`，未与 `ENABLE_GPU_SNAPSHOT` 联动 | 从同一个模式配置派生内存快照、GPU 快照与初始化钩子。仅开 CPU 快照时，CUDA 加载留在 `snap=False` |
| 本地部署传了 `PROXY_AUTH` 等环境变量，远端容器未生效或找不到 `sglang` 命令（`67edae0`、`c47d017`） | Modal 远端容器会重新导入模块，不继承部署机 shell 环境。`from_registry` 镜像需显式保留 `PATH` | 非敏感开关可写入 `image.env(...)`，凭据由平台单独注入。第三方基础镜像显式声明完整 `PATH` |
| 开了 GPU 快照但首单仍慢，呈现“假快照”（`d7023dc`、`flashvsr_video_upscale.py:1127`、`lokarts_cv_onnx.py:638`、`ace_step_15.py:1643-1666`） | 框架在首次推理时才惰性物化权重、编译 Triton 核函数或建图。未预热导致快照里是空壳 | 仅在 GPU 快照模式下于 `snap=True` 内执行模型支持的最小 GPU 预热，并在 `finally` 清理临时张量与 `torch.cuda.empty_cache()`。如 ACE-Step 的 `~44s` Tokenizer/FSM 放 `snap=True`，不兼容快照的 `nano-vllm` CUDA Graph 后移 `snap=False` |
| 多进程引擎（AR + DiT/DAV）出现 CUDA IPC 阻塞与显存翻倍（`minimax_music3.py:22-24`） | Modal seccomp 拦截 `pidfd_getfd` CUDA IPC，且多进程各持一份 CUDA 上下文 | 单卡推理优先合入单进程。确需子进程时避免跨进程 CUDA IPC 并在 `snap=False` 复验存活 |

### B. Web 入口、并发与空闲开销

| 历史现象（证据） | 根因 | 对应回归或候选措施 |
| --- | --- | --- |
| Modal FastAPI 接口返回 422。`async` 路由并发卡死（`f07b005`、`111c6fc`） | `from __future__ import annotations` 干扰 Modal FastAPI 的 `Request` 注入。`async def` 内同步调用 `.remote()` 阻塞事件循环 | Modal ASGI 入口禁用引发解析失败的延迟注解，按调用类型使用异步 SDK 方法。大 JSON/base64 直接用 `Response(content=json.dumps(...))`，PNG 编码用 `compress_level=1` 替代 `optimize=True`（`d7023dc`） |
| CPU 网关响应慢，或探活导致 GPU 无法归零（`d7023dc`、`minimax-h3-3tier-spec-and-cost.md:26`） | `0.25 CPU / 256 MiB` 网关过小。探活直打 GPU 容器 | 历史 CPU 受理层参考规格 `1 CPU / 1 GiB`，专责 `/health` 与轮询，并强制开启 Edge Proxy Auth |
| 多阶段流水线（如 H3 768p → 超分）两张 GPU 同时计费空烧（`minimax-h3-3tier-spec-and-cost.md:162`） | 在第一张 GPU 容器内调用 `.remote()`/`.spawn()` 并阻塞等待第二张 GPU | 严禁在 GPU Worker 内串联等待另一 GPU Worker。由纯 CPU 编排函数（无 `gpu=`）等前序释放后再启动后续，并加静态单测门禁 |
| 长音频/视频被固定超时误杀，或卡死后空烧至容器 `timeout`（`7192415`） | 固定 180s 超时不随输出时长缩放。缺少进程内硬熔断与心跳 | 按输入时长动态计算硬熔断超时，与网关超时和 Modal `timeout` 对齐，并输出周期性 `flush=True` 阶段/显存/RSS 心跳 |

### C. 存储、内存口径与供应链

| 历史现象（证据） | 根因 | 对应回归或候选措施 |
| --- | --- | --- |
| CPU 下载完后下游合并/推理找不到文件，或 GPU 侧悄悄联网拉取 Depth ONNX（`c47d017`、`48fa2d7`、`b91f8b2`） | 写入 Volume 后未在阶段边界 `commit()`。第三方库存在隐式运行时下载 | CPU 准备每组完成后显式 `commit()`。GPU 侧固化 `HF_HUB_OFFLINE=1` 与 `TRANSFORMERS_OFFLINE=1`，并将隐式辅助权重纳入统一清单 |
| 按 RSS 误判 OOM 或过度分配 CPU/RAM，以及低显存 offload 报错（`b904413`、`0a367f5`、`111c6fc`） | RSS 与容器内存压力的口径不同。H3 Pro 启动 RSS 峰值 89.68 GiB，`host_anon` 为 23.83 GiB。H3 从 `16c/112G` 降至 `6c/48G` 容器秒费降 **19.5%**。`diffusers` 的 `enable_model_cpu_offload` 只 hook `forward()` 不 hook `generate()` | 联合核对容器内存峰值、匿名内存、文件缓存和 OOM 事件，账单按 GPU + CPU + RAM 三项叠加计算。大模型加 `low_cpu_mem_usage=True`，调用 `generate()` 前显式触发 offload hook |
| 大权重同步到 S3/R2 出现 OOM、分片合并超时或断连整批失败（`be03b4b`、`b6b5371`、`5dc6179`） | 分片上传缓冲占满内存、缺 TCP keepalive、`CompleteMultipartUpload` 固定短超时 | 后续实现 R2/S3 同步时使用流式上传（`UNSIGNED-PAYLOAD`）、TCP keepalive、自适应合并超时、指数退避重试、单文件隔离与增量账本，按小文件优先 |
| 镜像依赖漂移导致无故重建或失败（`6821df1`） | `git+https://` 与未锁版本 `git clone` 随上游变动 | 所有外部仓库依赖锁定 40 位 commit SHA 并由自动化棘轮检查 |

### D. 路由守卫、部署对账与控制面

| 历史现象（证据） | 根因 | 对应回归或候选措施 |
| --- | --- | --- |
| 唯一自建 Serverless 模型因冷启动成本尖峰被毛利守卫硬锁 7 天（`c6591bd`） | 守卫只看 `cost7d > billed7d`，未区分“有多条备用线路”与“唯一自建算力线路” | 新增冷启动成本指标只用于观测告警，由人工评审调价或下线。不得借此绕过既有毛利保护 |
| 部署完成时并发轮询写入重复端点。RelayMux 侧出现 Python 版本不匹配与 GBK 编码崩溃（Wanflux `6476d18`，RelayMux [M9 实施记录](m9-multi-cloud-compute.md#10-验收-a-首轮实测) `68f39bc`、`3879ee5`） | 先做慢网络探活再写终态。`serialized=True` 要求控制端与镜像 Python 次版本一致。Windows GBK 管道输出 `U+2713` 抛 `UnicodeEncodeError` | 终态持久化与清理临时状态必须先于慢网络探活。保持控制端 Python 3.11 校验与 Runner 固定 UTF-8 JSON 管道，响应缺失一律先对账 |

**资料定位**　原始选型稿 `gpu-serverless-architecture.md` 第 1、3–7 节。采用权重与计算分离、平台内预分发和启动期加载。定时保活、缺卡自动切流与常驻降本不在本阶段范围内。Wanflux 历史资料见 `minimax_h3_modal_benchmark_and_lokarts_spec_20261203.md`、`docs/minimax-h3-3tier-spec-and-cost.md` 和 `data/minimax-h3-ablation-videos/prelaunch/prelaunch_check_results.json`。
