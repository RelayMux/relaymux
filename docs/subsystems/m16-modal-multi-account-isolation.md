# M16 规格 · 多 Modal 账号反关联隔离与后台账号归属闭环

**状态：** 本地实施并完成全套离线与 Playwright 门禁验收（\$0.00 云端费用）。
**模块：** Mod 0 `store`/`domain`（L0）· Mod 2 `catalog`（L2）· Mod 9 `compute`（L4）· Admin API/UI（L5）。
**依赖：** [M8](m8-managed-compute.md)、[M9](m9-multi-cloud-compute.md)、M1 出网代理池。实现为 Clean-Room 原创代码；只参考同机第一方 Wanflux 的 `compute_accounts` 与 runner 经验，运行时不依赖 Wanflux，也不耦合 Sub2API。

## 1. 问题与已核实的现状

| 跨账号关联特征 | 现状（已读代码确认） |
|---|---|
| 同一代理 / 出口 IP | `compute_connections.proxy_id` 可以被多个 Modal 账号共用。删除代理时连接被 `ON DELETE SET NULL` 静默置空。 |
| 主机名 | Modal CLI gRPC 请求带真实宿主机名（`x-modal-node`），所有账号相同。 |
| 资源命名 | `rm-<slug>`、`rm-auth-*`、`relaymux-shared-models`、`rm-flashvsr-video`、`<app>-edge`、portable `rm-<hash24>`。临时目录 `rm_modal_`。 |
| 归属断链 | 托管 Provider 只复制连接当时的 `proxy_id`/`egress_mode`。连接改了代理，Provider 不会跟着改。手工建的 `*.modal.run` Provider 没有记录它属于哪个账号。 |
| 制品硬编码 | 14 个制品中 `comfyui_workflow` 与 `vllm_serverless` 写死 `VOLUME_NAME`，其余 12 个读取 `RELAYMUX_SHARED_VOLUME`。13 个 M8 制品已由 `TestM9PreserveM8Release` 锁定。 |

## 2. Schema 迁移与存量回填（`0014_m16_modal_isolation.sql`，SQLite 与 PostgreSQL 成对）

```sql
ALTER TABLE compute_connections ADD COLUMN synthetic_hostname TEXT NOT NULL DEFAULT '';
ALTER TABLE compute_connections ADD COLUMN namespace_prefix   TEXT NOT NULL DEFAULT '';
ALTER TABLE compute_connections ADD COLUMN last_egress_ip     TEXT NOT NULL DEFAULT '';
ALTER TABLE compute_deployments ADD COLUMN resource_namespace TEXT NOT NULL DEFAULT '';  -- 见决策 D1
ALTER TABLE providers ADD COLUMN compute_connection_id TEXT REFERENCES compute_connections(id) ON DELETE SET NULL;
CREATE INDEX idx_providers_compute_conn ON providers(compute_connection_id);
CREATE UNIQUE INDEX ux_cc_modal_ns   ON compute_connections(namespace_prefix)   WHERE driver='modal' AND namespace_prefix <> '';
CREATE UNIQUE INDEX ux_cc_modal_host ON compute_connections(synthetic_hostname) WHERE driver='modal' AND synthetic_hostname <> '';
UPDATE providers SET compute_connection_id = (SELECT d.connection_id FROM compute_deployments d
  WHERE d.published_provider_id = providers.id LIMIT 1) WHERE compute_connection_id IS NULL;   -- 托管 Provider 回填归属
```

- **随机值回填放在 Go 中执行，并保证幂等。** 启动时运行 `store.EnsureModalIsolationDefaults`，用 `crypto/rand` 为空值的 Modal 连接生成 `namespace_prefix = m<6位[a-z0-9]>` 和中性的 `synthetic_hostname`，并跳过已占用值和真实主机名。这样迁移 SQL 保持方言无关，也不会在随机值碰撞时失败。
- **D1 · 远端资源命名按部署快照（新增 `compute_deployments.resource_namespace`）。** 每个部署创建时，把连接当时的 `namespace_prefix` 快照下来；存量行保持 `''`，表示 legacy。命名派生只读快照，因此在后台修改 `namespace_prefix`、存量部署的 reconcile/stop/重部署都不会改动已有远端 App、Secret 或 Volume。这是本规格在需求之外**唯一新增的一列**，用于满足“不破坏已有远端 App”。
- **D2 · 1:1 代理独占由应用层在事务内校验，不建 DB 唯一索引。** 存量数据里可能已有共用代理的情况，建唯一索引会导致迁移直接失败。Admin 会列出存量冲突，运维修正后才能保存。

## 3. 代理独占与级联同步状态机（`store`，L0）

1. **Modal 连接创建/更新**（同一事务）：
   - `proxy_id` 已被其他 Modal 连接占用时，返回 `ErrConflict: proxy in use by Modal connection "<name>"`。
   - 代理协议是 `https` 时，返回 `ErrInvalidConfig`。`socks5` 已在入库时规范为 `socks5h`。
   - 校验 `namespace_prefix`/`synthetic_hostname` 的正则（`^[a-z0-9][a-z0-9-]{2,62}$`）、全局唯一性，并禁止等于 `os.Hostname()` 的完整名或短名。
   - 如果 `proxy_id` 或 `egress_mode` 发生变化，就在**同一事务**中执行 `UPDATE providers SET proxy_id, egress_mode WHERE compute_connection_id = conn.ID`，同时清空 `last_egress_ip`，提交后执行 `invalidateHot(hotProvider, hotRoutes, hotProxy)`。
2. **Provider 创建/更新**：
   - **D3 · 继承并锁定。** 设置了 `compute_connection_id` 时，服务端总是用连接的 `egress_mode`/`proxy_id` 覆盖请求里的值。连接是唯一真相源，UI 中这两个字段只读。
   - **孤儿守卫。** `base_url` 主机是 `*.modal.run` 或 `*.modal.com`，且既没有绑定连接，也不是 `proxy_required` 加已启用代理时，返回 `ErrInvalidConfig`，提示绑定所属 Modal 连接。
   - 允许把现网直连的 Modal Provider（如 `minimax-h3`）绑定到已有连接，绑定后自动继承代理。托管 Provider 现有的禁止编辑限制保持不变；它们的归属由发布流程和迁移回填写入。
3. **代理停用与删除**：被 Modal 连接或 `proxy_required` Provider 引用时，`DeleteProxy` 以及 `UpdateProxy` 的 enabled 从 true 改为 false 都返回 `409 Conflict`，并列出全部引用对象。不再静默置空。已禁用的代理仍可编辑和绑定，保持 M1 测试语义。
4. **`*.modal.*` 判定** 放在 `domain` 的 `IsManagedComputeHost(baseURL)` 中，由 store 校验和 L5 富化共用。它只做治理判断，不进入路由或协议分支，所以不算 `switch(vendor)`。

## 4. 数据面 Fail-Closed（`catalog.ResolveProxy`，L2）

Provider 读取时 LEFT JOIN 所属连接，取出 `enabled`、`egress_mode`、`proxy_id`，结果随 Provider 热缓存，连接变更时一并失效。已绑定连接的 Provider 在以下情况一律返回 `ErrEgressBlocked`，绝不降级到宿主机直连：连接被禁用或已删除（外键置空后视为孤儿，由 Admin 告警）；连接为 `proxy_required` 但代理缺失或被禁用；Provider 与连接的代理不一致（漂移）。所有数据面路径（dataplane、rerank、multimodal submit/poll/execution、探活）都已经统一经过 `ResolveProxy`，只需改这一处。

## 5. Runner 与驱动反关联（`modal_isolation.go` 新文件；runner 升至 1.3.0）

- **命名真相源在 Go。** `modalResourceNames(conn, dep)`：`resource_namespace` 为空时使用 legacy 名称，与现状逐字节一致；否则使用 `<ns>-<slug>`、`<ns>-auth-<app>`（截断到 62 个字符以内）、`<ns>-models`、`<ns>-flashvsr-video`、`<ns>-edge-<sha(app)[:8]>`（60 个字符以内）。portable 构建的新部署使用 `<ns>-<hash[:20]>`，旧部署保持 `rm-<hash24>`。runner 只负责校验正则；非 legacy 名称中出现 `rm-` 或 `relaymux` 时直接拒绝。
- **新部署的 `app_name` 强制带 `<ns>-` 前缀。** API 层不再默认生成 `rm-<slug>`；不带前缀的新 Modal 部署返回 400。
- **runner 改造。**
  - 临时目录改为 `mkdtemp(prefix="py_")`。
  - 所有 modal 子进程统一经过 `wrap_modal_argv`，包括 `verify_reference` 和 proxy-token 调用。Linux euid 为 0 且存在 `unshare` 时，用 `unshare --uts -- sh -c 'hostname "$1" && shift && exec "$@"' _ <host> argv...` 包装；其他情况合并注入 `MODAL_OVERRIDE_HEADERS={"x-modal-node":"<host>"}`。
  - `RELAYMUX_APP_NAME`、`RELAYMUX_AUTH_SECRET_NAME`、`RELAYMUX_SHARED_VOLUME`、`RELAYMUX_FLASHVSR_APP_NAME` 同时写入本地 env 和远端认证 Secret，旧的 11 个读取 env 的制品因此在远端也生效。
  - `HF_TOKEN` 只取连接凭据，增加测试证明宿主机环境变量不会透传。
- **出口 IP。** `verify_connection` 在 `proxy_required` 下复用已校验的 SOCKS5h/HTTP CONNECT 隧道，只用 stdlib TLS 访问 `egress_ip_probe_url`（默认 `https://api.ipify.org`，测试可注入），不存在直连回退。direct 模式按直连探测。探测失败只记录 `egress_ip_error`，不判定连接失败。
- **碰撞协议。** 校验成功后写入 `last_egress_ip`，再扫描其他已启用 Modal 连接；IP 相同时，在 job `result_json` 中返回 `ip_collision_warning: {egress_ip, accounts:[{id,name}]}`。`service.go` 只把结果段替换为一次调用，行数净减少，保持 ≤ 600。

## 6. 制品 `-v2` 与 M8 锁兼容

新增两个目录 `comfyui_workflow_v2/` 和 `vllm_serverless_v2/`，复制 v1 后只做两处改动：改为 `os.environ.get("RELAYMUX_SHARED_VOLUME", ...)`，并在 `runtime_names` 中透传该变量。在 `catalog.json` 中新增两条带显式 `artifact_id`（`art-modal-<slug>-v2`）的条目，版本为 `1.1.0`；没有该字段的条目继续按 `-v1` 推导。13 个 M8 制品的源码和 runtime JSON 都不改动，`TestM9PreserveM8Release` 只把豁免名单从 `sheetsage2` 扩展为一个显式的后 M8 名单。部署抽屉按制品名分组，默认只显示最新版本，旧的 `-v1` 收进“显示旧版”并标注“已被 v2 取代”。

## 7. 发布与 Admin API 契约（只在 `/api/v1/admin/*` 下，不返回任何凭据）

- 发布流程的 `upsertManagedProvider` 写入 `ComputeConnectionID`。新 Provider 命名为 `managed-<conn>-<slug>-r<rev>`，经过安全截断；已有 Provider 按 `PublishedProviderID` 复用，名称不变。
- `connections[]` 新增 `proxy_name`、`proxy_protocol`、`deployment_count`、`provider_count`、`ip_collision_accounts[]`、`proxy_conflict_with`。
- `deployments[]` 新增 `connection_name`、`connection_namespace`、`connection_egress_mode`、`proxy_name`。
- `proxies[]` 新增 `bound_connection_id`、`bound_connection_name`。
- `providers[]` 与 `models/{id}/routes[]` 的 Provider 视图新增 `compute_connection_id`、`compute_connection_name`、`compute_connection_namespace`、`proxy_name`、`is_orphan_modal`、`provider_host`。路由视图额外带 `provider_name`。
- 富化由 store 一次聚合查询生成，L5 包一层视图结构体。`domain` 结构体只新增可持久化字段。

## 8. 后台 6 处 UI 与 LOC 拆分（EN/ZH 新增 `en-m16.ts`/`zh-m16.ts`）

| # | 改动 | 拆分方案 |
|---|---|---|
| 1 | `Select` 有 label 时外层 `Field` 用块级 `flex w-full`，无 label 时保持 `inline-flex`。工具栏中 `w-[150px]` 的行内用法不受影响。 | `form-controls.tsx` 改 1 行 |
| 2 | 连接抽屉：选择代理后自动切到 `proxy_required`；已占用代理和 https 代理禁用并标注原因；可编辑命名空间与虚拟主机名（留空则自动生成）。连接表新增命名空间、主机名、代理、出口 IP（碰撞时显示徽标）、部署/路由数。 | 新建 `ComputeConnectionsTable.tsx` 与 `computeOwnership.ts` |
| 3 | 部署抽屉：目标账号置顶，选项显示 `名称 · ns · 代理/IP`，无匹配连接时显示空态。切换账号或脚本时联动生成唯一 slug（冲突时加 `-<ns>`）和 `<ns>-` 前缀的 app 名。 | 联动逻辑放入 `computeOwnership.ts` |
| 4 | 部署列表新增“所属账号”列：连接名、ns、出口模式。 | 新建 `ComputeDeploymentsTable.tsx`，`ComputeView` 行数下降 |
| 5 | `ProxiesPanel` 新增占用账号列；`ProvidersView` 新增所属账号、代理名和孤儿徽标；`ProviderFormDrawer` 新增连接选择器，绑定后锁定代理字段。 | 新建 `ProviderOwnershipBadge.tsx`，三处共用 |
| 6 | `ModelRoutesTable` 显示账号徽标（含 ns）和代理名，孤儿路由显示 host 和“未隔离”；`RouteFormPanel` 的 Provider 选项显示 `[账号 · 代理]`。 | 复用徽标组件和 label helper，`RouteFormPanel` 净增 ≤ 3 行 |

## 9. Non-Goals

不做 `disable_presigned_offload`，只补一条契约测试，证明托管插件不会下发 `output_upload_urls`。不做 Modal 额度校准或账单抓取。不改 `paymux`，不改 `docs`/`portal`/`setup` 白标面，不改名正在运行的 Modal App。不为 Modal 之外的驱动引入命名空间或主机名隔离。M9 prepared volume 名由运维按账号自行准备，不在本期范围内。

## 10. 验收（无云端 GPU 费用）

- **Go：**
  - 1:1 冲突、https 拒绝、409 列出引用、级联同事务并清缓存；
  - 孤儿与禁用连接 Fail-Closed，且直连 0 命中；
  - 命名派生的 legacy 与新规则、快照不随 ns 修改漂移；
  - mock CLI 下断言 `MODAL_OVERRIDE_HEADERS`、`py_` 目录、Secret 包含 4 个变量、`HF_TOKEN` 不透传；
  - 经假 CONNECT 代理取得 `egress_ip`，同 IP 碰撞返回告警；
  - `unshare` 的 argv 包装（Python 内 monkeypatch 断言）；
  - `TestM9PreserveM8Release` 零漂移；`output_upload_urls` 契约测试；路由富化字段测试。
- **离线：** 运行 `check-modal-artifacts.py`，覆盖两个 `-v2` 制品，断言卷名来自 env。
- **全套门禁：** `gofmt`、双平台 `vet`、`go test ./...`、前端 7 项检查。
- **Playwright 截图：** 第 8 节中列出的 5 个视图。

## 11. 验收记录（2026-12-24，\$0.00 云端费用）

- **结构边界与 LOC**：`internal/compute` 拆为平台无关 `isolation.go` 与适配器文件 `modal_isolation_driver.go`，满足 `TestM9ComputeBoundary`、`TestInternalPackageDAG` 与 `TestProductionFileLOCLimit`（后端与 Python runner 均 ≤ 600 LOC，runner 574 LOC，`service.go` 587 LOC；前端 288 个生产文件最大 565/600 LOC）。
- **机械回归测试**：
  - `internal/store/m16_isolation_test.go`：代理 1:1 独占冲突、Modal 拒 `https://`、删/停被引用代理返回 409 并列举引用对象、改连接代理同事务级联更新 Provider 并清热缓存、绑定后防漂移、孤儿 `*.modal.run` 守卫与一键归属、启动幂等回填、`0014` 双引擎迁移对齐；
  - `internal/compute/m16_isolation_test.go`：`py_` 临时目录、`unshare --uts` / `MODAL_OVERRIDE_HEADERS` 覆写 `x-modal-node`、宿主机 `HF_TOKEN` 零泄露、4 个命名空间变量同步至远端 Secret、经代理探测 `egress_ip` 与同 IP 碰撞告警；
  - `internal/compute/m8_pins_test.go` & `artifacts_test.go`：13 个 M8 制品零漂移，新增 `comfyui-workflow-starter-v2` 与 `vllm-serverless-llm-v2`；
  - `internal/pluginrt/m16_managed_contract_test.go`：6 个托管插件（含 `managed.js` 体系与 `managed-transcription`）绝不下发 `output_upload_urls`；
  - `internal/api/m16_ownership_test.go`：禁用连接/禁用代理 Fail-Closed 503 且 0 直连命中、5 处 Admin API 富化字段与零凭据泄露、`POST deployments` Modal 前缀守卫、`PUT connections` `proxy_id: null` 清空。
- **离线脚本与浏览器实测**：`check-modal-artifacts.py` 16/16 通过（验证两个 `-v2` 制品读取 `RELAYMUX_SHARED_VOLUME`）；前端 7 项门禁全绿；单二进制 Playwright 实测 `m8-compute.spec.ts` + `m16-modal-isolation.spec.ts` 全绿并完成 5 组视图截图核验。

