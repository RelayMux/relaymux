# M11 · 旧 UI 约束解绑、零门槛首启向导与后台一键升级实施规格

**本地已完成，待人工确认 · 基线 `main@aa3c7ca` · 零 DDL 迁移 · 云端实测费用 `$0.00`**

本规格书定义 **M11** 里程碑的完整实施范围，按执行顺序分为三部分：
1. **M11-0 前置解绑（必须最先落地）**：彻底移除仓库内阻挡新 UI（M11 新页面与 M12 OpenRouter/Radix 底座重构）的旧 Arco Design 视觉约束与脚本；
2. **M11-A 零门槛开箱初始化**：自动持久化 `RELAYMUX_SECRET_KEY` + 参考 New API 生产实践的 `/setup` 网页端首启向导（零命令行、防并发双注册、支持可选 `RELAYMUX_SETUP_TOKEN` 硬锁）；
3. **M11-B 后台一键升级（类 Sub2API）**：统一版本检查 + `deploy/install.sh` 与 `systemd` 原生原子升级/回滚 + Docker Compose 零特权引导与可选 `--profile updater` 隔离辅助容器。

全程严格遵循 [ARCHITECTURE.md](../ARCHITECTURE.md) 10 模块 L0–L5 单向 DAG、`<= 600 LOC` 生产文件棘轮、[code-standards.md](../code-standards.md) Clean-Room 版权红线、白标物理隔离与 `$0.00` 云端费用红线，不修改伴生仓库 `paymux`，不新增任何 SQLite / PostgreSQL DDL 迁移。

---

## 0. 前置阶段（M11-0）：完整移除旧 Arco / UI 硬约束（必须先于功能开发）

当前仓库在文档、ESLint 插件、CSS 棘轮脚本与 CI 中把 UI 强锁在 Arco Design Pro 上，且**明确禁止导入 `@radix-ui/*`、禁止硬编码色值/透明度/投影/渐变与非 Arco 语义类名**。若不先解绑，M11 的新页面与 M12 的 OpenRouter 风格 + Radix UI 重构将被静态门禁直接拦截。

### 0.1 必须解除/更新的文件精确清单

| 文件路径 | 现状阻挡点 | M11-0 调整动作 |
| :--- | :--- | :--- |
| [AGENTS.md](../../AGENTS.md#L9) & [L21](../../AGENTS.md#L21) | 第 9 行与红线 #5 强制要求“Arco Design Pro is the only visual system”“no raw page colors, gradients, UI emojis, Inter/serif, or Radix” | 改为仅保留 **`<= 600 LOC`** 与 **白标物理隔离（`docs`/`portal` 严禁引用 `admin` 与供应商/成本词汇）** 红线；删除所有“仅限 Arco”“禁止 Radix/渐变/阴影/非 Arco token”约束，指向新视觉演进方向（[m12-openrouter-ui-rebuild.md](m12-openrouter-ui-rebuild.md)） |
| [docs/DESIGN.md](../DESIGN.md) | 全文锁死 Arco Design Pro 2.0 / 火山引擎风格与 `check-arco-ratchet.mjs` | 重写为过渡期最小视觉宪法：宣布 Arco 视觉规范已废弃（由 M12 OpenRouter Dark-Default + Light 语义 Token 与 Radix UI 取代），仅保留白标隔离、无障碍与 `tabular-nums` 原则 |
| [docs/code-standards.md](../code-standards.md#L94-L110) | Section 4 强制要求 Arco Token、禁止 Radix、强依赖 `relaymux-design-rules.mjs` | 保留 4.1 三面物理隔离（白标扫描）、4.4 数字等宽对齐、4.5 i18n 100% 键对齐；删除“强制 Arco Token / 禁止 Radix / 禁止渐变阴影”条款 |
| [docs/ARCHITECTURE.md](../ARCHITECTURE.md#L34) | Mod 7 `console` 栏写死 `Arco Design Pro` | 更新为 `React 19 + Tailwind v4 + Semantic Design Tokens`（不锁定具体第三方重型 UI 套件） |
| [web/eslint.config.js](../../web/eslint.config.js#L29-L46) | 启用 `no-hardcoded-colors`、`no-banned-visuals`、`no-legacy-relaymux-tokens`、`no-raw-third-party-primitives` 四条阻断规则 | **移除**这 4 条旧 UI 视觉阻断规则；**完整保留** `no-restricted-imports`（第 48–69 行，强制 `docs`/`portal`/`components`/`lib` 禁止 import `apps/admin` 的白标隔离红线） |
| [web/eslint/relaymux-design-rules.mjs](../../web/eslint/relaymux-design-rules.mjs) | 内置 `BANNED_UI_PACKAGES` 禁用 `@radix-ui/*`，封杀非 Arco 类名/色值/阴影/渐变 | 移除整个旧 Arco 规则插件文件（或清空为仅保留空壳并从 `eslint.config.js` 卸载） |
| [web/scripts/test-eslint-rules.mjs](../../web/scripts/test-eslint-rules.mjs) | 校验上述 4 条旧 Arco ESLint 规则（被 CI `.github/workflows/test.yml` 调用） | 精简重构为**白标物理隔离规则自测**（验证 `docs`/`portal`/`components`/`lib` 导入 `@/apps/admin/*` 被 `no-restricted-imports` 拦截，正常导入放行），确保 CI 中 `pnpm run test:eslint-rules` 继续运行且全绿 |
| [web/scripts/check-arco-ratchet.mjs](../../web/scripts/check-arco-ratchet.mjs) & [web/package.json](../../web/package.json#L11) | `pnpm run lint` 末尾串行执行 `node scripts/check-arco-ratchet.mjs`，阻断任何新 CSS 变量、十六进制/rgba/hsl/oklch 色值与样式覆写 | 删除 `web/scripts/check-arco-ratchet.mjs`，将 `web/package.json` 的 `lint` 简化为 `"eslint . --max-warnings 0"` |
| [docs/ROADMAP.md](../ROADMAP.md#L21) | M7 仍标记为进行中的 Arco 重构 | 标注 M7 为已被 M12 取代（Superseded by M12），登记 M11 与 M12 里程碑条目 |

### 0.2 绝对不可移除的既有工程红线（Keep Intact）
- **白标隔离防火墙**：`web/eslint.config.js` 的 `no-restricted-imports`、`pnpm run check:whitelabel` 与 Go `whitelabel_firewall_test.go` 100% 保留；
- **架构与体积棘轮**：`internal/archtest/ratchet_test.go`（L0–L5 DAG + `<= 600 LOC`）与 `pnpm run check:loc` 100% 保留；
- **国际化一致**：`pnpm run check:i18n`（100% EN/ZH 键对齐）100% 保留；
- **CODEOWNERS 人工审核**：本阶段改动触及 `AGENTS.md`、`docs/code-standards.md`、`docs/ROADMAP.md`，仅做本地提交，不自动推送 `origin/main`。

---

## 1. 模块一（M11-A）：自动密钥持久化与零门槛 `/setup` 首启向导

### 1.1 目标与安全边界（参考 New API 生产实践 + 企业护栏）
- **痛点**：目前 [cmd/server/main.go](../../cmd/server/main.go#L142-L162) 在生产模式缺少 `RELAYMUX_SECRET_KEY` 会直接崩溃退出，且管理员必须手改 `.env` 填 `RELAYMUX_ADMIN_EMAIL/PASSWORD` 并在登录后回 VPS 删除。
- **目标**：用户跑完 `docker compose up -d` 或 `install.sh` 后，**零命令行操作**，直接打开浏览器完成管理员创建与基础配置即可开跑。
- **融合 New API 经验的安全边界**：
  1. **默认零门槛（对齐 New API）**：部署后首次访问 `/admin`、`/portal` 或 `/setup`，检测到系统尚未初始化（`users` 表为空），直接弹出 Web 安装向导填写管理员邮箱与强密码并自动登录；
  2. **原子排他防竞态**：提交初始化在数据库事务内再次核验 `CountUsers(ctx) == 0`，且完成后将内存 `atomic.Bool` 永久锁定为 `initialized = true`，`/setup` 永久不可二次调用（返回 `409 Conflict` / `already_initialized`）；
  3. **未初始化期间锁死外围入口**：在 `needs_setup == true` 时，数据面 `/v1/*` 与普通用户自助注册均返回明确拒绝（`503 setup_required`），防止半初始化实例被滥用；
  4. **生产可选硬锁（消除公网抢注窗口）**：若部署者在 `.env` 或环境中配置了 `RELAYMUX_SETUP_TOKEN=<secret>`，则 `/setup` 必须提交匹配的 `setup_token`（常量时间比对 + IP 限流）方能初始化；未配置时保持零门槛直填（同时 `docker-compose.yml` 默认绑定 `127.0.0.1:8080`，文档提示公网部署后立即完成向导）；
  5. **完全向后兼容**：继续支持 `RELAYMUX_ADMIN_EMAIL` + `RELAYMUX_ADMIN_PASSWORD` 静默引导（CI、自动化部署与既有 E2E 零破坏）。

### 1.2 自动持久化 `RELAYMUX_SECRET_KEY`（`cmd/server/main.go`）
密钥解析优先级（仅在未显式设置 `RELAYMUX_SECRET_KEY` 时介入）：
1. 若 `RELAYMUX_SECRET_KEY` 非空：严格沿用既有校验（生产环境 `>= 32` 字节且禁止使用开发回落密钥）；
2. 若 `RELAYMUX_SECRET_KEY` 为空且 `RELAYMUX_ENV == "production"`：
   - 推导持久化密钥文件路径：优先 `RELAYMUX_SECRET_KEY_FILE`；否则当 SQLite 时取 `filepath.Join(filepath.Dir(DBDSN), ".relaymux.key")`，PostgreSQL 时取 `/data/.relaymux.key`（仅当目录可写）；
   - **若密钥文件已存在**：读取并去空白校验长度 `>= 32` 字节后启用；
   - **若密钥文件不存在**：先探查目标数据库是否为空（无用户且无已存加密设置行）；
     - 仅当数据库确认为全新空实例时，使用 `crypto/rand` 生成 32 字节（64 位 hex）密钥，以 `0600` 权限原子写入临时文件并 `os.Rename` 落盘，同时在启动日志打印醒目警告提醒备份密钥路径；
     - **若数据库非空但既无环境变量又无密钥文件**：必须 fail-fast 报错退出，严禁生成新密钥覆盖导致既有加密配置/TOTP 无法解密！

### 1.3 后端接口与存储设计（`L0 store` + `L1 auth` + `L5 api`，Zero-Migration）
- **`L0 store`**：复用既有 `CountUsers(ctx)`、`CreateUser`、`UpsertBrand`、`SaveSettingsAtomic`、`RecordSecurityAudit`；新增单一事务方法 `InitializeFirstAdmin(ctx, user, optionalBrand, optionalBaseCurrency, optionalRegistrationEnabled)` 确保「检查 `COUNT(*) == 0` → 插入首个 `RoleAdmin` → 可选写入基础品牌/币种/注册开关 → 记录 `auth.setup.completed` 审计日志」全原子执行，冲突时返回 `domain.ErrConflict`。
- **`L1 auth`**：`Service.CompleteInitialSetup(ctx, input)` 强制校验：
  - 合法邮箱格式；
  - 管理员密码长度 `>= 10` 字符（且禁止纯空白或常见弱口令如 `123456` / `password` / `admin123`）；
  - 调用 `store.InitializeFirstAdmin` 创建账号后立即复用 `Login` 逻辑签发 HttpOnly Session Cookie + CSRF Token。
- **`L5 api`**（挂在现有 `Server`，受 `authActionLimiter` 保护）：
  - `GET /api/v1/public/setup/status`（`Cache-Control: no-store`）：
    ```json
    {
      "needs_setup": true,
      "requires_token": false,
      "secret_key_auto_generated": true
    }
    ```
    *白标安全*：绝不暴露文件路径、密钥内容、数据库 DSN 或任何内部实现细节；`needs_setup` 变为 `false` 后仅返回 `{"needs_setup":false,"requires_token":false}`。
  - `POST /api/v1/public/setup/initialize`：
    - 请求体：`{ "email", "password", "setup_token"?, "brand_name"?, "base_currency"?, "registration_enabled"? }`
    - 校验：已初始化 → `409 already_initialized`；需 token 但不匹配 → `403 invalid_setup_token`（记安全审计）；密码不合规 → `400`；
    - 成功返回 `201 Created` 并设置 `relaymux_session` Cookie + `{ "user", "csrf_token", "expires_at" }`。

### 1.4 前端 `/setup` 首启向导（`web/src/apps/setup/` 或 `web/src/components/shell/SetupWizard.tsx`）
- **路由拦截**：在 [web/src/App.tsx](../../web/src/App.tsx) / [AdminApp.tsx](../../web/src/apps/admin/AdminApp.tsx) / [PortalApp.tsx](../../web/src/apps/portal/PortalApp.tsx) 启动检查会话时并行调用 `GET /api/v1/public/setup/status`；
  - 当 `needs_setup === true` 时，访问 `/admin*`、`/portal*` 或 `/setup` 自动进入居中极简向导页；
  - 当 `needs_setup === false` 时，访问 `/setup` 自动跳转 `/admin/dashboard`（已登录）或 `/admin` 登录页。
- **3 步精简体验（30 秒走完）**：
  - **Step 1（必填 · 创建超级管理员）**：管理员邮箱、密码（实时强度提示 + 显示/隐藏）、确认密码；若 `requires_token === true` 显示 Setup Token 输入框（并支持从 URL `?token=...` 自动预填且立即 `history.replaceState` 擦除地址栏 query）；提交后直接获得管理员登录态；
  - **Step 2（可选 · 跳过即默认）**：站点品牌名、基础币种（`USD` / `CNY`）、是否开放用户自助注册（默认关闭）；若自动生成了密钥，展示一行提醒备份数据卷内的 `.relaymux.key`；
  - **Step 3（可选 · 安全加固）**：一键调用现有 `/api/v1/admin/auth/totp/setup` 展示二维码/密钥供绑定 2FA，或点「暂不开启，进入控制台」直接进入 `/admin/dashboard`。

---

## 2. 模块二（M11-B）：后台一键升级系统（类 Sub2API，双形态感知）

### 2.1 部署形态感知与安全架构原则
RelayMux 发布流水线（[.github/workflows/release.yml](../../.github/workflows/release.yml) 与 [.github/workflows/docker.yml](../../.github/workflows/docker.yml)）已稳定产出 `linux/amd64` + `linux/arm64` 静态单二进制（附 `checksums.txt`）以及多架构 GHCR 容器镜像。后台一键升级必须尊重两种运行环境的根本边界：
- **裸机二进制 + `systemd`**：支持**真·后台一键升级 + 自动回滚**（与 Sub2API 体验完全一致）；
- **Docker 容器**：严禁破坏主网关的 `read_only: true` + `nonroot (65532)` + `no-new-privileges` 安全红线，**绝不将 `/var/run/docker.sock` 挂进主 `relaymux` 容器**。提供「默认零特权模式（自动备份 + 一键复制精准升级命令）」与「可选 `--profile updater` 隔离极简辅助容器（后台同样一键点升级）」双模式。

### 2.2 统一版本检查层（`L0 ops` + `L5 api`）
新增 `internal/ops/updater.go`（位于 `L0 ops`，仅依赖 `L0 domain/store/egress`，严格遵守 DAG）：
- **配置项**（环境变量，均有合理默认）：
  - `RELAYMUX_UPDATE_REPO`（默认 `RelayMux/relaymux`）；
  - `RELAYMUX_UPDATE_API_BASE`（默认 `https://api.github.com`，允许配置镜像反代或测试 mock）；
  - `RELAYMUX_UPDATE_PROXY_ID` 或复用 Admin Settings 中的系统代理选项（解决国内 VPS 直连 GitHub 超时）；
  - `RELAYMUX_UPDATER_ENDPOINT` & `RELAYMUX_UPDATER_SECRET`（可选，仅启用 Docker `--profile updater` 时由 Compose 注入内网地址与共享 HMAC 密钥）。
- **运行模式自动识别**：
  - `binary_systemd`：Linux 非容器环境，当前可执行文件路径可写（或父目录可写）且检测到 `systemd` 托管（如 `INVOCATION_ID` 存在或 `RELAYMUX_ALLOW_SELF_UPDATE=1`）；
  - `docker_updater`：配置了 `RELAYMUX_UPDATER_ENDPOINT` + `RELAYMUX_UPDATER_SECRET` 且 `/health` 连通；
  - `docker_manual`：容器只读根文件系统（如 `/.dockerenv` 存在或二进制路径不可写）且未启用 updater；
  - `dev`：`version == "dev"`（可检查更新、默认禁用破坏性替换，防止误覆写本地开发二进制）。
- **API 契约（全部要求 `requireAdmin` + CSRF）**：
  - `GET /api/v1/admin/ops/update/status`（可选 `?refresh=1` 强制刷新，默认 30 分钟内存缓存）：
    返回 `current_version`、`current_commit`、`latest_version`、`has_update`、`release_url`、`published_at`、`release_notes`、`deploy_mode`、`can_one_click_upgrade`、`can_rollback`（是否存在有效的 `relaymux.prev`）、`has_new_migrations`（按 Release Notes/标签提示）、`active_job`（若正在升级中）。
  - `POST /api/v1/admin/ops/update/apply`：
    - 请求体：`{ "target_version": "0.5.0", "totp_code"?: "123456", "skip_backup"?: false }`；
    - 安全前置：若当前管理员开启了 TOTP 2FA，**强制校验一次实时 6 位 TOTP 验证码**；进程内全局互斥锁（防止并发触发两次升级）；立即写 `ops.upgrade.started` 审计日志；
    - 返回 `202 Accepted` + 升级任务 ID 与阶段状态。
  - `GET /api/v1/admin/ops/update/job`：轮询当前升级进度（`backing_up` → `downloading` → `verifying` → `preflight` → `swapping` → `restarting` → `completed` / `failed`）。
  - `POST /api/v1/admin/ops/update/rollback`：在 `binary_systemd` 模式且存在有效 `relaymux.prev` 时（同样需 TOTP 二次确认），将上一版二进制原子换回并触发优雅重启。

### 2.3 形态 A：裸机 `deploy/install.sh` + `systemd` 原子升级与自愈回滚
1. **官方一键部署脚本 `deploy/install.sh`**（全新原创，Clean-Room）：
   - 自动识别 `linux/amd64` 或 `linux/arm64`，从 GitHub Releases 下载最新 `relaymux-linux-<arch>` 与 `checksums.txt` 并强制 `sha256sum -c`；
   - 创建专用低权限系统用户 `relaymux`，目录布局：
     - `/opt/relaymux/bin/relaymux`（归属 `relaymux:relaymux`，支持自替换与 `relaymux.prev` 留存）
     - `/var/lib/relaymux/`（数据目录，存放 `relaymux.db`、`.relaymux.key`、`backups/`）
     - `/etc/relaymux/relaymux.env`（`0600`）
   - 写入 `/etc/systemd/system/relaymux.service`（`Restart=always`、`RestartSec=2`、`TimeoutStopSec=35`、`EnvironmentFile=/etc/relaymux/relaymux.env`），并附带极简健康守卫脚本 `/opt/relaymux/bin/health-guard.sh`（若升级标记 `.upgrade-pending` 存在且新进程 30 秒内未通过 `relaymux healthcheck`，自动将 `relaymux.prev` 换回重启！）；
   - 安装结束输出清晰访问地址（`http://<ip>:8080/setup`）与 `systemctl` 常用命令。
2. **后台一键升级 6 步安全流水线（`internal/ops/self_update.go`）**：
   1. **强制升级前备份**：SQLite 驱动默认执行原子 `VACUUM INTO` 备份到本地 `<dataDir>/backups/pre-upgrade-<oldVer>-<ts>.db`（若已配置 `backup_s3`，同步调用既有 `BackupService.RunBackup`）；
   2. **受控下载**：通过 `internal/egress`（严格 HTTPS + 域名白名单 + SSRF 防护 + 可选代理）下载 `relaymux-linux-<arch>` 与 `checksums.txt` 到同挂载点临时目录（确保 `os.Rename` 同文件系统原子操作）；
   3. **完整性强校验**：解析 `checksums.txt` 计算下载文件真实 SHA-256，不匹配立刻删除临时文件并终止；
   4. **沙箱预检**：`chmod 0755` 后执行 `<staged> version`（5 秒超时），验证二进制可在当前内核/架构正常运行且输出包含目标版本号；
   5. **留存旧版 + 原子替换**：复制当前可执行文件到 `relaymux.prev`（带版本元数据 `.prev-meta.json`），写入 `.upgrade-pending` 标记，随后 `os.Rename(staged, execPath)` 原子切换；
   6. **优雅排空与重启**：等待响应写回（~300ms）后向自身发 `SIGTERM`，触发 [cmd/server/main.go](../../cmd/server/main.go#L266-L271) 既有优雅停机（排空在途 SSE 流），退出后由 `systemd` 在 2 秒内拉起新版本；新版本健康启动后清除 `.upgrade-pending` 标记。

### 2.4 形态 B：Docker Compose 零特权引导 + 可选 `--profile updater` 隔离助手
- **默认模式（`docker_manual`，零新增容器/权限）**：
  - 后台可检查更新、浏览 Release Notes、一键触发升级前备份，并展示带好目标版本号的精准升级命令一键复制：
    ```bash
    RELAYMUX_IMAGE=ghcr.io/relaymux/relaymux:<target_version> docker compose pull relaymux && docker compose up -d --no-build relaymux
    ```
- **可选一键升级模式（`docker_updater` · `--profile updater`）**：
  - 新增极简独立 Go 服务 `cmd/updater`（`<= 400 LOC`，静态编译，独立 Dockerfile 阶段或复刻轻量镜像），在 [docker-compose.yml](../../docker-compose.yml) 中以 `profiles: ["updater"]` 注册：
    - 仅监听私有网桥 `relaymux_net`（不对外暴露任何宿主机端口）；
    - 仅接受带 `X-Updater-Timestamp` + `X-Updater-Signature`（HMAC-SHA256，防重放 60s 窗）的请求；
    - **硬编码白名单约束**：只允许操作带指定标签/名称的单个 `relaymux` 容器、只允许拉取 `^ghcr\.io/relaymux/relaymux:(v?\d+\.\d+\.\d+(-[a-zA-Z0-9.]+)?)$` 格式镜像、保留原容器 Env/Volume/Network/SecurityOpt/ReadOnly 配置重建容器并在 30 秒内探活，探活失败自动用原镜像 Digest 切回！
    - 主网关 `relaymux` 依然保持 100% `read_only: true`、`nonroot (65532)`、**零 `docker.sock` 挂载**。

### 2.5 Admin 前端入口（`web/src/apps/admin/`）
- 在侧栏底部/状态区展示当前版本号；当 `has_update === true` 时显示醒目小圆点提示，点击直达 `Ops & Audit → 系统升级` 标签；
- 升级面板展示：当前版本 / 最新版本、运行形态徽标（`Systemd 原生` / `Docker Updater` / `Docker 手动`）、Release Notes、升级前备份勾选、一键升级按钮、实时步骤进度条（并在重启期间自动轮询 `/health` 直到新版本恢复后刷新页面），以及在存在 `relaymux.prev` 时提供「回滚到上一版本」操作。

---

## 3. 验收测试计划与放行门禁

### 3.1 M11-0 验证
- `AGENTS.md`、`docs/DESIGN.md`、`docs/code-standards.md`、`docs/ARCHITECTURE.md` 无遗留“仅限 Arco / 禁止 Radix”阻断条款；
- `web/scripts/check-arco-ratchet.mjs` 已移除，`pnpm run lint`、`pnpm run test:eslint-rules`（验证白标导入隔离仍生效）、`pnpm run check:whitelabel`、`pnpm run check:i18n`、`pnpm run check:loc`、`pnpm run build` 全绿。

### 3.2 后端单元测试（`internal/store/` + `internal/auth/` + `internal/ops/` + `internal/api/` + `cmd/server/` + `cmd/updater/`）
1. **自动密钥持久化**：空库自动生成 `0600` `.relaymux.key` 并二次重启复用；已有用户/加密数据但缺失密钥时坚决 fail-fast 拒绝启动；显式 `RELAYMUX_SECRET_KEY` 始终优先；
2. **`/setup` 初始化状态机**：
   - 空库 `needs_setup == true`，未初始化前 `/v1/*`、`/v1beta/*` 和 `POST /api/v1/auth/register` 返回 `503 setup_required`。
   - 并发 10 协程同时 POST `/api/v1/public/setup/initialize`，**严格仅 1 个成功（201）其余 9 个返回 409**；
   - 完成后 `needs_setup` 永久 `false`，二次调用 409；
   - 配置 `RELAYMUX_SETUP_TOKEN` 时错令牌 403 + 审计日志，正确令牌 201；
   - `RELAYMUX_ADMIN_EMAIL/PASSWORD` 静默引导 100% 向后兼容；
3. **升级检测与原子升级**：
   - mock GitHub Releases（含代理模式与超时降级）、版本号 SemVer 比较、缓存与强制刷新；
   - `self_update` 在 `t.TempDir()` 用真实可执行桩测试：SHA-256 校验失败拒绝替换、预检失败拒绝替换、成功时先备份 SQLite → 写入 `prev` → 原子替换 → 回滚恢复原文件；
   - `cmd/updater` HMAC 验签、重放拒绝、非法镜像名（注入/非白名单仓库）100% 拦截；
   - 已开 TOTP 的管理员触发升级或回滚时，缺少验证码或验证码无效均返回 `401`。
4. **跨平台门禁**：`GOOS=linux`/`windows CGO_ENABLED=0 go vet ./...`、全量 `go test -count=1 ./...`（含 `archtest` DAG 与 `<= 600 LOC`）。

### 3.3 Playwright E2E
- 新增 `web/e2e/m11-setup-upgrade.spec.ts`：
  - 启动无预设管理员的干净 RelayMux 二进制 → 访问 `/admin` 自动落入 `/setup` → 完成管理员创建与可选配置 → 自动登录进入 `/admin/dashboard` → 再访问 `/setup` 自动跳离；
  - 在 Admin `Ops & Audit → 系统升级` 面对接 mock Release API 验证版本提示、Release Notes 展示与升级状态面板；
  - 既有全量 Playwright E2E 零回归。

---

## 4. 实施批次与交付红线

1. **Batch 0（M11-0 解绑）**：解除旧 Arco UI 约束（文档 + ESLint + 移除 `check-arco-ratchet.mjs` + 更新隔离自测）并验证全量门禁全绿；
2. **Batch A（M11-A 首启闭环）**：自动密钥持久化 + `/setup` 后端原子接口与测试 + 前端 3 步安装向导；
3. **Batch B（M11-B 升级引擎）**：统一版本检查 + `systemd` 原子自升级/回滚 + `deploy/install.sh` + `cmd/updater` & Compose `--profile updater` + Admin 升级 UI + [docs/DEPLOYMENT.md](../DEPLOYMENT.md) 更新；
4. **收口**：全量 Go/Web/E2E 门禁 + 仅做本地提交（**严禁 `git push`**），等待人工验收确认。

## 5. 本地验收记录

- 全量 `CGO_ENABLED=0 go test -count=1 ./...` 通过，包含架构与文件行数门禁、首管并发、密钥持久化、升级校验、回滚和 updater 白名单测试。Linux 和 Windows 的 amd64 `go vet ./...` 均通过。
- 前端 typecheck、lint、ESLint 规则自测、LOC、EN/ZH 键对齐、构建和白标打包扫描均通过。
- 全量 Playwright 72 项通过。新增 M11 用例在 1440×900 与 390×844 的浅色和深色模式下验证生产模式二进制首启、持久化密钥、向导自动登录、重复访问跳离、版本红点、发布说明和强制检查更新。四种组合均通过，沿途未出现浏览器错误或横向溢出。
- 管理后台通过本地模拟响应验证了备份与勾选项、命令复制、TOTP 输入、一键升级、回滚和目标版本恢复后刷新。部署与恢复步骤记录在 [部署手册](../DEPLOYMENT.md)。
