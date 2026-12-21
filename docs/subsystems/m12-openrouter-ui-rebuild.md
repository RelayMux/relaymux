# M12 · OpenRouter 极客风格设计系统与去 Arco 底座重构实施规格

**状态：本地实施与验收完成，待人工最终确认 · 前置：M11（含 M11-0） · 零 DDL 迁移 · 云端实测费用 `$0.00`**

本规格书定义 **M12** 前端视觉与底层组件库全面升级方案：以实测提取的 [openrouter.ai](https://openrouter.ai/)（2026）高反差极客设计系统为蓝本，将全站重构为 **默认 Dark（Ink `#03080a` + Volt `#c8ff00`）+ 完整 Light（Cloud `#fcfcfe` + Grape `#7624f4`）** 双主题语义 Token 体系，并按 **方案 B** 彻底移除 `@arco-design/web-react`、`@visactor/vchart-arco-theme` 与 React 19 手动补丁，升级为 **Tailwind CSS v4 + Radix UI + TanStack Table + React Day Picker v9** 现代化底座。

全程严格保持三面物理分包隔离（`docs` / `portal` / `admin`）、白标防火墙零泄漏、100% EN/ZH i18n 对齐、`<= 600 LOC` 生产文件上限与零外链字体 CDN。

---

## 0. 核心决策与不变量

1. **默认主题改为 Dark（全站统一）**：
   - 修复 [internal/brand/ssr.go](../../internal/brand/ssr.go#L97) 中强制 `/` 与 `/docs` 默认为 `light` 的历史逻辑；
   - 新默认规则：首次访问（无 `?theme=` 且无 `localStorage["relaymux-theme"]`）一律跟随 `BrandConfig.DefaultTheme`（系统默认为 **`dark`**）；所有页面右上角均提供一键切换 `Dark ↔ Light`，即时无闪烁生效并持久化。
2. **高反差极客默认风格 + 无损白标覆盖**：
   - 未配置自定义域名时（`host === "default"`），呈现 OpenRouter 同款高反差极客色板（Dark: Ink + Volt；Light: Cloud + Grape）；
   - 配置自定义域名白标时，`BrandConfig.AccentDark / AccentLight` 实时覆写 `--primary` 及其派生 8% 柔底/微边/聚焦色，并通过 SSR 零 FOUC 注入 `<style id="brand-tokens">`，同时自动计算高对比度 `--primary-foreground`（亮色按钮配深墨字，深色按钮配纯白字）。
3. **彻底告别 Arco Design 与 React 19 补丁债**：
   - M12 结束时，`web/package.json` 不再包含 `@arco-design/web-react` 与 `@visactor/vchart-arco-theme`，彻底删除 `web/patches/@arco-design__web-react@2.66.20.patch` 与 `arco-provider.tsx`；
   - 所有第三方无样式原语（`radix-ui`、`@tanstack/react-table`、`react-day-picker`）统一封装在 `web/src/components/ui/` 中，业务页面只消费 `@/components/ui` 与 `@/components/shell`。

---

## 1. OpenRouter 2026 设计系统与完整 Token 规范（实测提取）

### 1.1 双主题语义色板（`web/src/styles/tokens.css`）

核心视觉差异：**摒弃传统后台的灰壳、实色粗边框与大面积阴影，改用纯墨/云白净底 + 前景色低透明度（3%–14% Alpha）微边与微悬浮层**。

| 语义角色 | CSS 变量 | Dark（默认 · Ink + Volt） | Light（配套 · Cloud + Grape） | 用途说明 |
| :--- | :--- | :--- | :--- | :--- |
| **主画布** | `--bg` | `#03080a` | `#fcfcfe` | 全站背景、顶栏与主工作区统一净底（取消 Two-Tone 灰壳） |
| **一级卡片/侧栏** | `--card` / `--sidebar` | `#080d0f` | `#ffffff` | 卡片、模型行、弹层、侧边栏底色 |
| **下沉/输入/代码块** | `--surface` / `--input-bg` | `#111618` / `rgba(252,252,254,0.04)` | `#f5f6f8` / `#ffffff` | 输入框、代码块、表格头、内嵌指标条 |
| **二级悬浮面** | `--surface-2` | `#1b2022` | `#edeef2` | 激活胶囊、深层嵌套徽章 |
| **微悬浮 / 选中态** | `--hover` / `--selected` | `rgba(252,252,254,0.05)` / `rgba(252,252,254,0.08)` | `rgba(3,8,10,0.03)` / `rgba(3,8,10,0.06)` | 行悬浮、菜单悬浮、芯片底色 |
| **微边 / 强边** | `--border` / `--border-strong` | `rgba(252,252,254,0.08)` / `rgba(252,252,254,0.16)` | `rgba(3,8,10,0.08)` / `rgba(3,8,10,0.16)` | 1px 极细分割线与交互态边框 |
| **文字三阶** | `--fg` / `--fg-2` / `--fg-3` | `#fcfcfe` / `#9fa1a3` / `#707375` | `#03080a` / `#505456` / `#8f9193` | 主标题与正文字 / 次级说明 / 元信息与占位符 |
| **主品牌强调色** | `--primary` / `--primary-fg` | `#c8ff00` / `#03080a` | `#7624f4` / `#fcfcfe` | 主 CTA 按钮、激活 Tab 指示线、选中锚点（白标域名可覆写） |
| **主色柔底/柔边** | `--primary-soft` / `--primary-border` | `color-mix(in srgb, var(--primary) 8%, transparent)` / `14%` | 同左 | 侧栏选中态、当前导航胶囊、主色微标签 |
| **成功状态** | `--positive` / `--positive-bg` / `--positive-fg` | `#00bf6f` / `#00bf6f14` / `#34dfaa` | `#00bf6f` / `#00bf6f14` / `#007544` | 健康节点、盈利毛利、成功请求 |
| **警告状态** | `--warning` / `--warning-bg` / `--warning-fg` | `#e5a000` / `#e5a00014` / `#ffab00` | `#e5a000` / `#e5a00014` / `#8a6000` | 降级、限流、待处理 |
| **危险状态** | `--negative` / `--negative-bg` / `--negative-fg` | `#ff2d55` / `#ff2d5514` / `#ff2d55` | `#ff2d55` / `#ff2d5514` / `#bf0024` | 熔断、错误、负毛利拦截、删除确认 |
| **信息状态** | `--info` / `--info-bg` / `--info-fg` | `#035ade` / `#035ade14` / `#4d8dff` | `#035ade` / `#035ade14` / `#0352c9` | 提示条、外部文档链接、新功能角标 |

### 1.2 字体排印、圆角、阴影与动效 Token
- **本地自托管字体（零外链 CDN）**：
  - 安装 `@fontsource-variable/plus-jakarta-sans`（UI 正文与标题）并沿用 `@fontsource-variable/jetbrains-mono`（代码、模型 ID、API Key、金额与指标）；
  - **关键排印细节**：UI 正文默认字重 **`450`**（`--font-weight-body: 450`，深色屏比 `400` 锐利清晰，不发虚）；Hero/大标题使用 `700` + `letter-spacing: -0.03em`（中文 `html[lang="zh-CN"]` 自动归零负字距防粘连）；
  - `body` 全局启用 `font-variant-numeric: tabular-nums`；中文回落系统无衬线（`"PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Noto Sans SC", sans-serif`）。
- **字号比例**：`12px`（Meta/Label/Badge） / `14px`（Body/Button/Nav，行高 `1.55`） / `16px`（Section Heading） / `20px`（Page Title） / `24px`（KPI Display） / `48–64px`（Docs Hero）。
- **圆角阶梯**：`--radius-sm: 4px`（微徽标/键帽）、`--radius-md: 6px`（按钮、输入框、导航项）、`--radius-lg: 8px`（下拉、气泡、小弹窗）、`--radius-xl: 12px`（卡片、模型行、表格外框）、`--radius-sheet: 24px`（大抽屉/弹层）。
- **阴影与焦点环**：
  - 常态卡片**零阴影**（`shadow: none`），仅 Modal/Popover/CommandPalette 使用深邃弥散投影（Dark: `0 20px 48px rgba(0,0,0,0.6), 0 0 0 1px rgba(252,252,254,0.12)`）；
  - **双层柔焦 Focus Ring**：`0 0 0 1px rgba(var(--fg-rgb), 0.30), 0 0 0 4px rgba(var(--fg-rgb), 0.06)`，键盘导航清晰且不刺眼。
- **动效系统**：`--duration-micro: 80ms`（按钮/Tab 切换）、`--duration-quick: 150ms`（悬浮/弹层）、`--duration-drawer: 240ms`（抽屉滑入 `cubic-bezier(.32, .72, 0, 1)`），主按钮按压微缩 `active:scale-[0.98]`，全面尊重 `prefers-reduced-motion`。

### 1.3 Go 后端 Brand SSR 同步改造（`internal/domain/brand.go` & `internal/brand/ssr.go`）
- `DefaultAccentDark` 更新为 `"#C8FF00"`，`DefaultAccentLight` 更新为 `"#7624F4"`，`DefaultTheme` 保持 `ThemeDark`；
- [internal/brand/ssr.go](../../internal/brand/ssr.go#L97) 移除 `(path==="/"||path.indexOf("/docs")===0)?"light"` 强制浅色分支，统一按 `?theme=` > `localStorage["relaymux-theme"]` > `brand.defaultTheme`（默认 `dark`）解析，实现全站零 FOUC 暗黑首屏；
- `<style id="brand-tokens">` 改写为注入 `--primary` 与自动对比度 `--primary-fg`（不再写入 `--arcoblue-6`）。

---

## 2. 新底层组件栈选型与封装边界（彻底去 Arco）

### 2.1 依赖变更清单（全部 MIT 协议，原生兼容 React 19）
- **新增**：
  - `radix-ui`（2025/2026 官方单一元包，按需 tree-shake：`Dialog`、`Popover`、`DropdownMenu`、`Select`、`Tabs`、`Tooltip`、`Accordion`、`Checkbox`、`Switch`、`RadioGroup`、`Slider`）
  - `@tanstack/react-table`（驱动 `DataTable<T>`，支持排序、列显隐、固定列与分页）
  - `react-day-picker` v9（原生 React 19 日期范围选择器）
  - `@fontsource-variable/plus-jakarta-sans`（本地字体，零 CDN）
- **保留**：`react@19`、`tailwindcss@4`、`clsx`、`tailwind-merge`、`lucide-react`、`@visactor/react-vchart`（换自研 OpenRouter Dark/Light 主题 JSON）。
- **移除（M12.3 完成时清理）**：
  - `@arco-design/web-react`
  - `@visactor/vchart-arco-theme`
  - `web/patches/@arco-design__web-react@2.66.20.patch`

### 2.2 `web/src/components/ui/` 原语替换对照表

| 既有组件 / Arco 透传 | 新实现底座 | 兼容策略 |
| :--- | :--- | :--- |
| `Button` / `Input` / `TextArea` / `Badge` / `StatusDot` / `Panel` / `KpiCard` | 纯语义 HTML + Tailwind v4 + `tokens.css` | 保持既有 Props 签名，新增 OpenRouter 风格变体（`primary` 高反差 Volt/Grape、`secondary` 透明微边、`ghost`） |
| `Modal` / `Drawer` / `CommandPalette` | `radix-ui` `Dialog`（含焦点陷阱、ESC 关闭、遮罩模糊） | 抽屉保持左右/移动端底部滑入与 `24px` 顶部圆角；`⌘K` 面板支持方向键/回车/搜索高亮 |
| `Select` / `Dropdown` / `NotificationPopover` / `Tooltip` | `radix-ui` `Select` / `DropdownMenu` / `Popover` / `Tooltip` | 保持 `role="listbox"` + `role="option"` 标准 ARIA 语义，平滑兼容 E2E |
| `Tabs` / `Accordion` / `Checkbox` / `Radio` / `Switch` / `Slider` | `radix-ui` 对应原语 | 水平 Tab 采用底线 2px 高亮 + 计数角标；左侧手风琴无边框折叠 |
| `DataTable<T>` | `@tanstack/react-table` + 语义 `<table>` | 保留 `ColumnDef<T>`、`DataTableSort`、列切换与分页对外签名，数十个 Admin 页零逻辑重写 |
| `DateRangePicker` | `radix-ui` `Popover` + `react-day-picker` v9 | 保留时间区间快捷预设与 `onChange` 签名 |
| `Alert` / `EmptyState` / `SkeletonBar` / `Toast` / `Pagination` / `Progress` | 轻量原生 + Tailwind v4（零外部依赖） | 统一 8% 浅底语义色与微边样式 |
| 业务层旧透传 `Space` / `Grid` / `Form` / `Typography` | 替换为标准 Tailwind `flex/gap`、`grid`、语义 `<form>` 与 `<Field>` 包装器 | M12.2–M12.3 分表面清理，零残留 |

---

## 3. 三大界面 OpenRouter 风格重构蓝图

### 3.1 统一顶部与导航（去掉厚重 Two-Tone 灰壳）
- **统一 `56px` 顶栏**：与主画布同色（`#03080a` Dark / `#fcfcfe` Light）+ 底部 `1px solid var(--border)`；
- **标志性 `⌘K` 全局搜索触发器**：紧贴品牌 Logo 右侧（`192px–240px` 宽、`32px` 高、4% 浅底 + 8% 微边 + 右侧独立 `⌘` `K` 键帽），一键搜模型、文档、页面与快捷操作；
- **可关闭顶部公告条**：极薄 `40px–44px` 居中条，支持按版本指纹关闭并与小铃铛联动（完整继承 M10.2 状态逻辑）。

### 3.2 Docs 公开门面（对标 OpenRouter `/` & `/models`）
- **Hero 区**：左对齐高反差大标题（`48–60px`，紧字距）+ 简洁副标题 + **Volt/Grape 主 CTA（「获取 API Key」）+ 透明微边次按钮（「快速接入」）** + 3 列实时数字指标（`tabular-nums`，可用模型数 / 支持协议数 / 多模态能力）；
- **模型目录（核心卖点，对标 OpenRouter `/models`）**：
  - **左 `240px` 无边框手风琴筛选栏**（移动端自动收纳进左侧 Drawer）：按输入/输出模态、上下文长度、价格区间、模型系列/标签折叠筛选；
  - **顶部单行控制条 + 水平模态 Tab**：搜索框 + 排序下拉 + **`List / Table` 视图一键切换**；下方水平模态 Tab（`All | Text N | Image N | Video N | Audio N | Embeddings N`），选中项底部 2px 主色高亮；
  - **通栏 `12px` 圆角模型卡（List 视图）**：首行「厂商标识 + 模型名 + 模态流向微标（如 `T → T` / `T+Img → T`）+ 右侧延迟/状态」，次行 2 行截断简介，底行 `tabular-nums` 规格与单价（如 `128K context · $0.10/M input · $0.40/M output` 或单次/按秒价格）；点击弹出 `24px` 圆角详情抽屉含一键复制 cURL / SDK 代码；
- **Quickstart & Plans**：代码卡采用 `#111618` 深沉底 + 8% 微边 + 语言 Tab + 一键复制反馈。

### 3.3 Portal 开发者工作台（对标 OpenRouter 开发者体验）
- 复用 Docs 同一套暗黑极客语言与模型广场组件（严格白标隔离，绝不出现供应商/成本术语）；
- **侧栏轻量无框化**：`220px` 可折叠侧栏与主画布仅隔 `1px solid var(--border)`，选中菜单项采用 8% 主色微底 + 主色文字（参考 OpenRouter `/rankings` 左侧锚点）；
- **总览 / 用量 / 账单 / API Keys / Playground**：
  - 指标卡去掉“灰底套白框”，改用单层 `#080d0f` 卡片 + `1px` 微边 + 大号 `tabular-nums` 数字；
  - 图表采用 OpenRouter `/rankings` 风格：极淡水平虚线网格、右上角紧凑胶囊切换（时间窗/维度）、无外层套娃边框；
  - API Key 列表与一次明文弹窗、任务中心媒体画廊、多轮 Playground 全部统一微边暗黑质感。

### 3.4 Admin 运营驾驶舱（高密度但不窒息）
- **去重框化与留白呼吸**：取消“外灰壳 + 内白页 + 面板套卡片”三层嵌套，改用统一 `#03080a` 画布 + `#080d0f` 单层面板 + `24px` 区块留白；
- **仪表盘 & 毛利分析**：采用无边框 KPI 条 + 清晰 VChart 暗黑/亮色双主题图 + 紧凑单行筛选栏；
- **13 个管理页统一升级**：日志、模型/路由、供应商/代理、用户/层级、账单/套餐、插件/任务、托管算力、护栏规则与审核端点池、运维审计/系统升级、系统设置全部迁移至 Radix 抽屉/弹窗 + TanStack `DataTable`；状态点与毛利健康徽标采用 OpenRouter 8% 浅底高对比语义色。

---

## 4. 四阶段安全实施路线（渐进迁移，步步可验收）

| 阶段 | 核心交付 | 独立验收门禁 |
| :--- | :--- | :--- |
| **M12.1 · Token、SSR 默认 Dark 与新原语底座** | 落地 `tokens.css`（Ink+Volt Dark & Cloud+Grape Light）、`Plus Jakarta Sans` 本地字体、更新 `internal/domain/brand.go` 与 `internal/brand/ssr.go`（默认 Dark + `--primary` 注入）、安装 `radix-ui` / `@tanstack/react-table` / `react-day-picker` 并构建完整新 `web/src/components/ui/` 原语层与 OpenRouter VChart 主题 | Go `internal/brand` 单测更新全绿；前端 `typecheck` / `lint` / `build` / `check:loc` 全绿；既有页面零破坏 |
| **M12.2 · 对外门面重构（Docs + Portal，Dark 首发）** | 用新原语与 OpenRouter 布局重构 `web/src/apps/docs/*`、`web/src/apps/portal/*`、`AuthGate` 与 M11 `SetupWizard`；实现左筛选手风琴、模态 Tab 计数、`List/Table` 切换与通栏模型卡 | **人工本地肉眼验收节点（Dark 默认 + Light 切换 + 移动端）**；`check:whitelabel`、`check:i18n`、Docs/Portal E2E 全绿 |
| **M12.3 · Admin 驾驶舱换血 + 彻底卸载 Arco** | 将 `AppShell`、`DataTable` 与 Admin 13 个视图全量切到新原语，清理 `Space/Grid/Form/Alert` 与所有 `*-arco-*` 类名；卸载 `@arco-design/web-react`、`@visactor/vchart-arco-theme` 并删除 `web/patches/` 与 `arco-provider.tsx` | 仓库 `grep "@arco-design"` 为 `0`；`pnpm install --frozen-lockfile` + `build` 体积对比记录；全量 13 个 Admin 页功能回归通过 |
| **M12.4 · 全量回归与 Playwright 桌面、移动端收口** | 刷新 `web/e2e/*` 断言（验证默认首屏 Dark、一键切换 Light、Desktop `1440x900` 与 Mobile `390x844` 均覆盖 Dark/Light、零横向溢出、零控制台报错）；刷新本地体验环境 `http://127.0.0.1:8080`；更新 [docs/DESIGN.md](../DESIGN.md) 与 [docs/ROADMAP.md](../ROADMAP.md) | Go 双平台 `vet` + 全量 `go test` + 前端全部静态门禁 + 全量 Playwright 两种视口、两种主题 E2E 全绿；仅本地提交，等人工最终确认后再推送 GitHub |

---

## 5. 明确非目标

- 不改动任何后端数据面协议（Track A / Track B）、计费账本（`internal/ledger`）、护栏引擎或托管算力逻辑；
- 不新增任何 SQLite / PostgreSQL DDL 迁移；
- 不引入任何外链字体 CDN（Google Fonts 等）或第三方 GPL/AGPL 前端包；
- 不修改伴生仓库 `paymux`。

## 6. 本地验收记录

本地阶段提交依次为 M12.1 `4965832`、M12.2 `9218e18` 和 M12.3 `5b668d7`。M12.4 补齐真实二进制回归并更新体验服务。

| 门禁 | 实测结果 |
| --- | --- |
| Go | Linux 和 Windows `amd64` 的 `CGO_ENABLED=0 go vet ./...` 通过。全量 `go test -count=1 ./...` 通过，包含 Brand SSR、架构 DAG/LOC 和白标防火墙。 |
| Go 格式 | Windows 工作树的原样 `gofmt -l internal cmd` 报告 175 个由 `core.autocrlf=true` 转换的 CRLF 文件。对 360 个 Git 追踪的 Go 文件以原始 LF 字节重新执行同一检查，输出为空。 |
| 前端 | `install --frozen-lockfile`、`typecheck`、`lint`（零警告）、`test:eslint-rules`（43 项）、`check:loc`（最高 564/600 LOC）、`check:i18n`（EN/ZH 键 100% 对齐）、`build`、`check:whitelabel` 全部通过。构建后的三个业务入口保留独立分包，扫描未发现白标术语泄漏。 |
| Playwright | 使用嵌入最新 `web/dist` 的 `CGO_ENABLED=0` Windows 二进制，Chromium 桌面 `1440×900` 与移动端 `390×844` 均覆盖 Dark 和 Light，76/76 通过。烟测覆盖默认 Dark、主题切换与持久化、命名域在应用脚本执行前覆盖主色和前景色、搜索、筛选抽屉焦点恢复、模态计数、List/Table、零横向溢出和零控制台或页面错误。 |
| 本地体验 | 旧进程收到定向控制台退出事件后退出，新二进制继续使用原 SQLite 演示库，`quick_check` 通过。`127.0.0.1:8080/health`、`/docs` 和新版嵌入资源返回 200，Docs HTML 显示默认 Dark 和 Volt。 |

### 去 Arco 构建体积

每格为原始字节 / gzip 字节。CSS 汇总各产物的压缩前后大小。

| 产物 | M12.3 迁移前 | M12.3 迁移后 | M12.4 验收构建 |
| --- | ---: | ---: | ---: |
| `chunk-vendor` | 772251/233153 | 606022/185233 | 606022/185233 |
| `chunk-docs` | 197774/60417 | 197610/60392 | 197919/60106 |
| `chunk-portal` | 180880/48663 | 180769/48609 | 180785/48620 |
| `chunk-admin` | 458978/123847 | 455801/124171 | 455801/124173 |
| `chunk-setup` | 15231/5377 | 15231/5377 | 15231/5378 |
| `chunk-vischart` | 2100963/569862 | 2100963/569863 | 2100963/569863 |
| `CSS` | 626239/80210 | 67881/17085 | 67881/17085 |

最终构建仍报告 vendor 和 VChart 超过 Vite 默认体积提示阈值。目录仅显示公共 API 提供的简介、上下文和模态元数据，缺省时使用可用的目录分类或展示未知值。
