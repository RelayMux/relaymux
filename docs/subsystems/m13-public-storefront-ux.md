# M13 · 公开产品门面重构、子导航交互动效与订阅套餐模块开关实施规格

**状态：本地已完成，待最终确认 · 基线：`main@33ea037`（M12 已完成） · 零 DDL 迁移（Zero-Migration） · 云端实测费用 `$0.00`**

M12 已完成 OpenRouter 2026 双色语义 Token（默认 Dark Ink `#03080a` + Volt `#c8ff00`，Light Cloud `#fcfcfe` + Grape `#7624f4`）与 Radix UI + TanStack Table 底座替换。但公开面向用户的门面仍停留在旧“文档工具壳”结构：`/` 直接堆叠纯文字 Hero 与原始模型列表、顶部导航缺少分组子菜单与登录态感知、底部只有 1 行文字、动效几乎为空，且订阅套餐没有独立的后台启停开关。

本规格书深度参考 [openrouter.ai](https://openrouter.ai/)（2026）的产品首页信息架构、分层子导航、页脚体系与微交互动效，并严格遵循 RelayMux **白标商业网关**底线（绝不暴露上游供应商/路由/成本、绝不编造虚假客户 Logo 或用户数，所有数据均来自本实例真实公开接口），完成以下 4 项核心交付：
1. **公开路由与独立首页**：将 `/` 打造为 6 段高转化产品门面首页，将全量模型广场拆至 `/models`、开发者文档拆至 `/docs`、实时服务状态与测速拆至 `/status`；
2. **分层顶部导航、子导航与 4 列开发者页脚**：对标 OpenRouter 的公告条 + `56px` 顶栏 + 带图标/实时计数的分组下拉子菜单 + 登录态自适应 CTA + 完整 4 列页脚（含可选零迁移 `footer_links`）；
3. **OpenRouter 级交互与轻量动效体系**：Hero 多模型轨道星座中枢动效、「Use your agent」一键复制 Agent 接入提示词、滑动 Tab 指示线、模型横向对比、滚动入场与高可用故障转移演示，全量兼容 `prefers-reduced-motion`；
4. **订阅套餐独立模块开关（`portal_modules.plans`）**：公开导航彻底移出套餐入口，套餐仅在用户工作台（Portal）内展示，并支持站长在 Admin 后台一键关闭整个订阅套餐模块以纯按量（Pay-As-You-Go）模式运营。

全程遵循 [ARCHITECTURE.md](../ARCHITECTURE.md) L0–L5 DAG、`<= 600 LOC` 生产文件棘轮、白标物理隔离、EN/ZH 100% i18n 对齐与零外链 CDN，不新增 DDL 迁移，不改动伴生仓库 `paymux`。

---

## 0. 公开门面路由重构与兼容性约定

在 [web/src/lib/router.ts](../../web/src/lib/router.ts) 的 `docs` 公开表面下拆分清晰的一级路由（全部打入独立 `chunk-docs`，与 `admin` 物理隔离）：

| 路由 | 对应视图 | 说明与兼容策略 |
| :--- | :--- | :--- |
| **`/`** | **产品门面首页（`StorefrontHome`）** | 6 段高转化叙事首页（Hero 轨道中枢 + 生态兼容条 + 热门模型预览 + 能力交互区 + 3 步上手 + FAQ/CTA） |
| **`/models`** | **全量模型广场（`DocsCatalogSection` + 对比）** | 支持 URL 参数直达 `?modality=llm|image|video|audio|embedding|rerank`、`?view=list|table`、`?compare=1`；承接左侧 `240px` 手风琴筛选与实时 24h 指标 |
| **`/docs`** & `/docs/quickstart` | **开发者文档中心（`DocsQuickstartSection`）** | 3 步上手、4 协议代码矩阵、多模态异步与媒体托管、客户端一键配置（`#client-config`）、`/llms.txt` / `/openapi.json` / `/mcp`（`#mcp`） |
| **`/status`** | **服务状态与节点测速（`DocsStatusSection`）** | 直连既有 `GET /api/v1/public/status`（全局状态 + 模型可用性列表）与 [DocsLatencyTester.tsx](../../web/src/apps/docs/DocsLatencyTester.tsx)（`#latency`） |
| **`/docs/plans`**（历史书签兼容） | 自动平滑跳转 | 若 `portal_modules.plans && portal_modules.billing` 开启则跳转 `/portal/billing`，否则跳转 `/models`；**公开导航与页脚不再展示独立套餐入口** |

---

## 1. 模块一：订阅套餐独立开关与可选 Footer 外链（Zero-Migration）

### 1.1 后端扩展（`L0 domain/store` + `L5 api`，100% 向后兼容）
1. **订阅套餐模块开关（[internal/domain/m5_console.go](../../internal/domain/m5_console.go)）**：
   - 在 `PortalModulesConfig` 与 `PortalModulesPatch` 中新增：
     ```go
     Plans bool  `json:"plans"` // 默认 true（兼容旧数据），设为 false 时关闭面向用户的套餐展示与购买
     ```
   - 因为 `loadConsoleConfig` 先初始化 `domain.DefaultConsoleConfig()` 再反序列化 JSON，旧库中未包含 `"plans"` 键的存量记录自动回落为 `true`，零破坏。
   - **当 `console_config.portal_modules.plans == false` 时的后端行为**：
     - `GET /api/v1/public/console-config` 原样透出 `portal_modules.plans: false`；
     - `GET /api/v1/public/plans` 返回 `200 OK`、`{"currency": ..., "plans_enabled": false, "data": []}`（向后兼容结构，不返回待售套餐）；
     - `GET /llms.txt` 与 `POST /mcp`（`list_plans`）在 `plans == false` 时跳过或返回空套餐列表；
     - `POST /api/v1/portal/orders` 若 `kind == "plan"` 返回 `403 Forbidden`（`code: "plans_disabled"`），钱包充值 `kind == "topup"` 正常可用；
     - 既有已购未过期订阅的余额扣除与到期结算逻辑（`internal/ledger` / `internal/subscription`）**不受影响**，防止正在使用存量套餐的用户突然断服。
2. **可选页脚合规/支持链接（`ConsoleConfig.FooterLinks`，Zero-Migration）**：
   - 在 `ConsoleConfig` / `ConsoleConfigPatch` 中新增可选指针字段 `FooterLinks *FooterLinksConfig`：
     ```go
     type FooterLinksConfig struct {
         TermsURL     string `json:"terms_url,omitempty"`
         PrivacyURL   string `json:"privacy_url,omitempty"`
         SupportURL   string `json:"support_url,omitempty"`
         CommunityURL string `json:"community_url,omitempty"`
     }
     ```
   - 校验规则：每个非空 URL 必须通过严格 `http://` 或 `https://`（不含空白/凭据/控制字符、`<= 512` 字符）校验，允许空串清空；通过 `GET /api/v1/public/console-config` 透出 `footer_links`；前端仅渲染非空项，绝不产生死链。

### 1.2 Admin 与 Portal 联动
- **Admin（[ConsoleModulesPanel.tsx](../../web/src/apps/admin/ConsoleModulesPanel.tsx) & [ConsoleResourcesPanel.tsx](../../web/src/apps/admin/ConsoleResourcesPanel.tsx)）**：
  - 在「Portal 模块开关」列表中新增 **`订阅套餐（plans）`** 勾选框与提示文案（关闭后用户工作台隐藏套餐选购，进入纯按量模式）；
  - 在「公开门面资源」中增加可选的 4 个页脚链接配置项（服务条款 / 隐私政策 / 支持工单 / 社区或 GitHub）；
  - 在 `BillingOpsView` 的套餐管理区顶部，当 `plans == false` 时显示一条温和的提示徽标（「用户端套餐模块当前已关闭，可在系统设置 → 控制台模块开启」），避免管理员困惑。
- **Portal（[PortalApp.tsx](../../web/src/apps/portal/PortalApp.tsx)、[PortalOverviewSection.tsx](../../web/src/apps/portal/PortalOverviewSection.tsx)、[PortalBillingSection.tsx](../../web/src/apps/portal/PortalBillingSection.tsx)、[portal-workspace.ts](../../web/src/apps/portal/portal-workspace.ts)）**：
  - `loadPortalWorkspace` 仅在 `pm.billing && pm.plans` 时拉取 `/api/v1/public/plans`；
  - 当 `pm.plans === false` 且用户当前无存量生效订阅（`activeSub == null`）时：
    - `PortalOverviewSection` **完全隐藏**「当前套餐 / 暂无生效套餐 / 管理套餐」整张面板；
    - 侧栏底部账号卡片隐藏「无生效套餐」副标题；
    - `PortalBillingSection` **隐藏**「可选订阅套餐」购买网格与「订阅历史」面板，仅保留干净的 **兑换码充值 + 钱包余额充值 + 订单记录**；
  - 若 `pm.plans === false` 但该用户仍有历史未过期订阅（`activeSub != null`），总览仅展示剩余 5h/7d 配额进度条与到期日（不显示「管理/购买套餐」按钮），确保老用户知情权平滑过渡。

---

## 2. 模块二：顶部导航、分组子导航与 4 列开发者页脚（对标 OpenRouter）

### 2.1 顶部可关闭公开公告条（Notice Banner）
- 复刻 OpenRouter 顶部的极薄公告条（高度 `40px`），直连既有 `GET /api/v1/public/announcements`，仅取最新 1 条置顶或高优生效公告展示；
- 公告关闭状态由 [announcement-dismiss.ts](../../web/src/lib/announcement-dismiss.ts) 共享。公开门面与 Portal 使用同一版本指纹，管理员更新公告后自动重新提醒，已关闭的公告条不占位。

### 2.2 统一 `56px` 顶栏与登录态感知（[DocsHeader.tsx](../../web/src/apps/docs/DocsHeader.tsx)）
- 粘性置顶（`sticky top-0 z-30`），常态与画布同色 + `1px` 底边；页面垂直滚动超过 `24px` 时平滑切换为半透明磨砂（`bg-bg/85 backdrop-blur-md`）；
- **左区**：品牌 Logo + 名称（点回 `/`）+ **`⌘K` 全局搜索胶囊**（宽 `200–240px`、高 `32px`、`rounded-md`、`bg-input-bg`、`border-border`，右侧独立 `⌘` `K` 键帽）；
- **中区（精简 4 项，不含套餐）**：
  1. **`Models ⌄`**（分组下拉菜单）
  2. **`Developers ⌄`**（分组下拉菜单）
  3. **`Playground`**（仅 `portal_modules.playground === true` 时显示，直达 `/portal/playground`）
  4. **`Status`**（直达 `/status`，附带实时状态微圆点）
- **右区**：语言切换（EN/ZH）+ 主题切换（Dark/Light）+ **登录态自适应 CTA**（挂载时复用 `fetchSession()` 请求 `GET /api/v1/auth/session`）：
  - **已登录**：单颗高反差主色按钮 **`Dashboard`**（跳 `/portal`；若 `user.role === "admin"` 在旁或个人菜单提供直达 `/admin`）；
  - **未登录**：次按钮 `Sign in`（跳 `/portal`）+ 主色按钮（若 `registration_enabled === true` 显示 `Sign up` 跳 `/portal/register`，否则显示 `Get API Key` 跳 `/portal`）。

### 2.3 子导航下拉菜单规范（精准对标 OpenRouter 排版，严守白标零供应商）
容器样式：`min-w-[248px] rounded-xl border border-border-strong bg-card p-1.5 shadow-floating`；打开时触发词亮起 `text-primary` 且 `ChevronDown` 顺滑旋转 `180°`；每项为 `h-10 rounded-lg px-3 flex items-center justify-between gap-4 hover:bg-hover`（左 `16px` Lucide 图标 + 标题，右 `tabular-nums` 灰字实时计数或类型微标）：

- **`Models ⌄` 子导航**：
  - `All models` — 右侧实时显示 `{models.length}`（跳 `/models`）
  - 分割线（**按本实例实际已发布的模态动态展示，数量为 0 的模态自动隐藏**）：
    - `Text & Reasoning` — 右侧实时数（跳 `/models?modality=LLM`）
    - `Image` — 右侧实时数（跳 `/models?modality=Image`）
    - `Video` — 右侧实时数（跳 `/models?modality=Video`）
    - `Audio & Speech` — 右侧实时数（跳 `/models?modality=Audio`）
    - `Embeddings` — 右侧实时数（跳 `/models?modality=Embedding`）
    - `Rerank` — 右侧实时数（跳 `/models?modality=Rerank`）
  - 分割线：
    - `Compare models`（跳 `/models?compare=1`，开启模型对比模式）
    - `Pricing table`（跳 `/models?view=table`，以紧凑表格视图看全量按量单价）
  - *白标红线*：**严禁出现 `Providers` 或上游渠道数条目**。

- **`Developers ⌄` 子导航**：
  - `Quickstart`（跳 `/docs`）
  - `Client setup` — 右侧微标 `SDK / IDE`（跳 `/docs#client-config`）
  - `API operations` — 右侧微标 `Track A/B`（跳 `/docs#operations`）
  - 分割线（AI 原生发现端点）：
    - `llms.txt` — 右侧微标 `Markdown`（新标签打开 `/llms.txt`）
    - `OpenAPI 3.1` — 右侧微标 `JSON`（新标签打开 `/openapi.json`）
    - `MCP Discovery` — 右侧微标 `JSON-RPC`（跳 `/docs#mcp`）
    - `Endpoint latency`（跳 `/status#latency`）

### 2.4 4 列专业开发者页脚（`StorefrontFooter.tsx`）
桌面端 `grid-cols-12`（品牌占 4 列，3 组导航占 8 列），移动端折叠为清爽双列：
1. **品牌与状态列**：BrandMark + `brand.subtitle` + **实时状态胶囊**（直连 `/api/v1/public/status`：绿点 `All systems operational` / 琥珀点 `System degraded`，点击跳 `/status`）+ 语言/明暗主题快捷切换；
2. **Product 列**：`Models`（`/models`）· `Compare models`（`/models?compare=1`）· `Playground`（模块开启时显示）· `API Keys`（`/portal/keys`）· `Dashboard & Billing`（`/portal/billing`）；
3. **Developers 列**：`Quickstart`（`/docs`）· `Client setup`（`/docs#client-config`）· `OpenAPI 3.1`（`/openapi.json`）· `llms.txt`（`/llms.txt`）· `MCP Server`（`/docs#mcp`）· `Status & Latency`（`/status`）；
4. **Resources 列**：`FAQ`（仅当 `faq_items.length > 0` 时显示，跳 `/#faq`）+ 后台 `footer_links` 中实际配置了 URL 的项（`Terms of Service` / `Privacy Policy` / `Support` / `Community`，未配置则自动省略，零死链）；
5. **底部版权条（`border-t border-border`）**：左 `© {year} {brand.brandName}`，右保持商业许可控制的 `data-testid="agpl-attribution"`（`!brand.hideAttribution` 时显示 `Powered by RelayMux`）。

---

## 3. 模块三：首页主体 6 段叙事流（`/` · `StorefrontHome`）

首页不再直接倾倒完整搜索表格，而是以 6 段高节奏、全由本实例真实数据驱动的叙事完成认知转化：

1. **Section 1 · Hero 首屏（全宽氛围画布 + 左右双栏）**
   - **左栏**：实时状态微胶囊（`● Operational`）+ 高反差大标题（`48–64px` Bold，双语本地化）+ `brand.description` + 双 CTA：
     - 主按钮（主色填充）：**`Get API key`**（跳 `/portal/keys`）
     - 次按钮（透明微边 + 复制图标）：**`Use your agent`**（点击弹出精简 Popover，提供 3 项一键复制：① AI Agent 接入提示词（含本站点 `/llms.txt` 与 `/mcp` 端点）、② MCP JSON 配置片段、③ Gateway Base URL，复制后即时绿勾反馈）
     - 底部 3 项真实核心数字（`tabular-nums`）：`{modelCount}` models · `4` protocols · `{modalityCount}` modalities（全部动态计算，零硬编码假数）。
   - **右栏（`HeroConstellation.tsx`）**：复刻 OpenRouter 首页的多模型路由星座中枢视觉——中心为带微光金属/玻璃边缘的品牌徽标核心，外围 3 条微倾椭圆轨道分布多模态能力节点簇（Text / Reasoning / Image / Video / Audio / Embeddings / Tools），带慢速公转微粒、随机贝塞尔曲线路由脉冲与鼠标柔和视差。
2. **Section 2 · 生态兼容条（白标安全信任条）**
   - 居中单行极简字标：`OpenAI SDK` · `Anthropic SDK` · `Gemini SDK` · `Claude Code` · `Cursor` · `Cline` · `OpenCode` · `MCP`；
   - 点击任意项直达 `/docs#client-config` 并通过 URL hash/query 自动激活对应配置标签。
3. **Section 3 · 「一个 API，覆盖全模态」热门模型实时预览（对标 OpenRouter 首页下半区）**
   - 标题 + 右上 `Discover models →`（跳 `/models`）；
   - 水平模态 Tab（仅列有模型的模态，带实时数量角标与**平滑滑动 2px 主色底线**）；
   - `grid-cols-1 md:grid-cols-2 lg:grid-cols-3` 展示该模态前 6 个模型紧凑卡（图标/系列首标 + 模型名 + `model_id` + 零售单价 + 24h 匿名延迟/Sparkline）；点击直接拉出 `DocsModelDrawer` 详情抽屉。
4. **Section 4 · 三大核心能力交互展示（全部映射 RelayMux 真实网关能力）**
   - **卡片组 A（双栏）· 一套密钥，四协议原生互通**：左文右互动代码窗，支持实时切换 `OpenAI Chat` / `Anthropic Messages` / `Google Gemini` / `Async Video`，高亮仅需替换 `baseURL` 与 `apiKey`（自动代入真实 `brand.apiBaseUrl` 与首个可用模型 ID），支持一键复制；
   - **卡片组 B（双栏）· 自动故障转移与稳定低延迟**：左文右轻量 SVG/CSS 实时状态可视化（演示请求进入网关 → 某节点模拟波动/限流变琥珀色 → `150ms` 内无感切至备用绿节点完成响应并标示 TTFT，全程白标无任何供应商名称）；
   - **卡片组 C（3 栏 Bento）· 开发者级透明与安全**：
     1. *透明按量与缓存折扣*（精确微单位计费、Prompt Cache 命中立省、按 Token/张/秒清晰透明）；
     2. *虚拟 API Key 细粒度安全*（单 Key 独立预算上限、模型白名单、IP/CIDR 限制与有效期）；
     3. *异步多模态与签名媒体托管*（6 态任务生命周期、短期签名直链 `/v1/media/{id}` 与签名 Webhook）。
5. **Section 5 · 3 步快速上手 + 客户端速配预览**
   - 精炼呈现「① 创建虚拟 Key → ② 替换 Base URL → ③ 开始调用」，内置 `Claude Code / Cursor / cURL` 精简切换代码块与 `完整文档 →` 链接。
6. **Section 6 · FAQ（条件展示）+ 底部通栏转化 CTA 卡**
   - 仅当 `faq_items.length > 0` 时渲染折叠 FAQ（`id="faq"`）；
   - 底部通栏 `rounded-xl border border-border bg-card` CTA 卡（主标「`One API key, {N} models.`」+ 副标 + `Get API key` 主按钮 + `Explore docs` 次按钮）。

---

## 4. 模块四：交互细节、模型对比与轻量动效体系

### 4.1 关键交互补齐
1. **导航下拉意图延迟（`NavDropdown.tsx`）**：桌面端支持 Hover 打开（`80ms` 进入确认、`140ms` 离开防抖，鼠标斜移到菜单不会意外闪退）+ Click 切换 + 完整 `Escape` / 方向键无障碍键盘导航；移动端 `< 768px` 收纳进右侧全高 `Drawer` 折叠导航。
2. **增强版 `⌘K` 全局命令面板**：除页面与模型外，支持按模态筛选快捷跳转、客户端配置直达、打开 `/llms.txt` 与 `/openapi.json`、一键切换明暗主题与中英文，模型项右侧附带模态微标与单价。
3. **模型横向对比（`/models` · `ModelCompareDrawer.tsx`）**：
   - 在模型列表卡与表格行提供轻巧的「对比」切换按钮（最多选 `4` 个模型）；
   - 选中 `>= 2` 个（或通过 `/models?compare=1` 进入）时，页面底部浮现紧凑对比胶囊条，点击弹出横排对比表（计费模式、输入/输出/单次零售价、模态流向、实时 24h 平均延迟/TPS、支持能力与快速复制 ID）。
4. **`ModelCatalog` URL 参数同步**：扩展 [model-catalog.tsx](../../web/src/components/ui/model-catalog.tsx) 支持可选的受控/初始 `modality` 与 `view`（`list | table`），使导航下拉与首页跳转精准落到对应过滤态并可分享书签。

### 4.2 动效规范（`web/src/styles/motion.css` + 轻量原语，60fps GPU 合成、零 3D 重包）

| 动效模块 | 视觉细节与曲线参数 | 性能与无障碍兜底 |
| :--- | :--- | :--- |
| **Hero 星座轨道中枢** | 纯 SVG + Canvas 2D（`<= 250 LOC`，零 Three.js）：3 层倾斜椭圆轨道 `45s–80s` 缓慢公转 + 周期性主色微光脉冲沿曲线汇聚/发散 + 鼠标 `±6px` 阻尼视差 | `document.hidden` 暂停 `requestAnimationFrame`；`prefers-reduced-motion: reduce` 下静止渲染为精致静态构图 |
| **顶栏磨砂与子菜单** | 滚动 `> 24px` 过渡 `backdrop-filter: blur(12px)`（`200ms`）；下拉菜单 `opacity 0→1` + `translateY(-4px→0)` + `scale(.98→1)`（`150ms cubic-bezier(.22,1,.36,1)`） | 仅动画 `transform` 与 `opacity`，零布局抖动 |
| **Tab 滑动指示线** | 水平模态 Tab 与协议 Tab 底部 `2px` 主色高亮条随激活项位置平滑平移缩放（`200ms cubic-bezier(.22,1,.36,1)`） | `ResizeObserver` 自适应宽窄变化与字体加载 |
| **卡片悬浮与微光反馈** | 卡片 hover 边框从 `8%` 提亮至 `18%` + 内部极淡径向微光（`opacity <= 0.08`，`pointer-events: none`）；主按钮按压 `active:scale-[0.98]`（`80ms`） | 亮色/暗色分别校准低对比透明度，不刺眼 |
| **滚动入场渐显** | 轻量 `useScrollReveal`（`IntersectionObserver` `once: true`）：`opacity 0→1` + `translateY(14px→0)`，`380ms cubic-bezier(.22,1,.36,1)`，子卡 `40ms` stagger | **首屏 Hero 绝不延迟**（立即可见保证 LCP）；弱动效模式下直接可见 |
| **故障转移可视化** | 纯 SVG + CSS keyframes 轻量循环状态机（请求流入 → 模拟降级琥珀态 → 切备绿态完成响应） | 仅操作 `stroke-dashoffset` / `opacity`，零主线程计算 |

---

## 5. 验收测试计划与放行门禁

### 5.1 后端单元测试（`internal/domain/` + `internal/store/` + `internal/api/`）
1. **`portal_modules.plans` 开关**：
   - 默认值为 `true`（存量 JSON 缺省字段反序列化仍为 `true`）；
   - 关闭后 `GET /api/v1/public/plans` 返回空列表与 `plans_enabled: false`、`/llms.txt` 与 `/mcp` 不暴露套餐、`POST /api/v1/portal/orders` 购买套餐返回 `403 plans_disabled`，但 `kind="topup"` 钱包充值与存量有效订阅结算仍正常；
2. **`footer_links` 校验与透出**：
   - 合法 `http(s)://` 保存与清空（传空对象/空串清除）；非法协议（`javascript:`、带凭据 URL、超长）被拒且不破坏同事务其他配置；
3. **白标防火墙零泄漏**：扩展 `whitelabel_firewall_test.go` 覆盖新增字段，确保 `docs`/`portal`/`public` 响应与前端非 Admin 分包零供应商/成本/路由泄露；
4. **Go 静态与全量单测**：`GOOS=linux`/`windows CGO_ENABLED=0 go vet ./...` + `go test -count=1 ./...`（含 `internal/archtest` DAG 与 `<= 600 LOC`）。

### 5.2 前端静态门禁与 Playwright 3 视口 E2E
1. 全量 7 项前端门禁：`typecheck`、`lint`、`test:eslint-rules`、`check:loc`（每文件 `<= 600 LOC`）、`check:i18n`（100% EN/ZH 对齐）、`build`、`check:whitelabel`（零白标泄漏）；
2. 新增 `web/e2e/m13-storefront-plans-toggle.spec.ts` 并同步更新既有受路由调整影响的 E2E 用例：
   - **首页与导航**：`/` 渲染 6 段首页（Hero 轨道中枢 + `Use your agent` 复制弹窗 + 生态兼容条 + 模态热门预览 + 能力交互卡 + 4 列 Footer 与实时状态点）；顶栏无独立 `Plans/Pricing` 入口；Hover/点击 `Models ⌄` 与 `Developers ⌄` 下拉正确显示图标与实时计数并深链跳转 `/models?modality=...`、`/docs#client-config`、`/status`；已登录态顶栏切换为 `Dashboard`；
   - **模型对比**：`/models` 选择 2 个模型弹出对比条与横排对比视图；
   - **套餐模块开关**：Admin 关闭 `portal_modules.plans` → 刷新 Portal 总览隐藏「当前套餐」面板、账单页隐藏套餐购买卡片、钱包充值与兑换码仍正常工作 → 重新开启后恢复展示；
   - **3 视口 + 双主题 + 弱动效**：Desktop Dark（默认）、Desktop Light、Mobile `390x844` 零控制台报错、零横向溢出，验证 `agpl-attribution` 完整保留。

---

## 6. 建议实施批次

1. **Batch A（后端零迁移配置与开关）**：`PortalModulesConfig.Plans` + `ConsoleConfig.FooterLinks` + `store`/`api`/`discovery` 联动 + Go 单测 + Admin `ConsoleModulesPanel` / `ConsoleResourcesPanel` 开关配置 UI + Portal 套餐按开关显隐。
2. **Batch B（公开门面外壳：公告条 + 顶栏子导航 + 4 列页脚 + `/status` 与路由拆分）**：`DocsHeader` 下拉子导航与登录态感知、`StorefrontFooter`、共享 `announcement-dismiss.ts`、`DocsStatusSection`、`ModelCatalog` URL 同步与 `ModelCompareDrawer`。
3. **Batch C（`/` 6 段产品首页 + Hero 轨道星座中枢 + 动效体系）**：`StorefrontHome`、`HeroConstellation`、`UseYourAgentPopover`、生态兼容条、全模态预览（滑动指示线）、4 协议代码对照 & 故障转移可视化、`motion.css` 与滚动渐显。
4. **收口**：全量 Go/Web/Playwright 3 视口 E2E 回归 + 刷新本地体验环境 `http://127.0.0.1:8080` + 文档状态更新 + 仅本地提交（**严禁 `git push`**），等你最终确认。

## 7. 本地验收记录（2026-12-21）

| 检查 | 结果 |
| :--- | :--- |
| Go | Linux/amd64 与 Windows/amd64 的 `CGO_ENABLED=0 go vet ./...` 通过，`go test -count=1 ./...` 全量通过，含架构、LOC 与白标防火墙检查。 |
| 前端 | `typecheck`、`lint`、`test:eslint-rules`、`check:loc`、`check:i18n`、`build` 与 `check:whitelabel` 通过。门面 112 个词条全部双语对齐。独立 `chunk-docs` 为 250.32 kB，gzip 77.66 kB。Vite 保留 vendor 与 VChart 的大分包提示。 |
| Playwright | 通过嵌入式二进制运行 Chromium 全量套件，84/84 通过。桌面 1440×900 深浅两主题，移动 390×844 同样覆盖两主题。6 个 M13 用例覆盖首页、剪贴板、导航、对比、套餐与页脚配置、共享公告和弱动效，断言无控制台或页面错误、无横向溢出。 |
| 本地体验 | `127.0.0.1:8080` 使用版本 `0.0.0-m13-local`。`/health`、`/`、`/models`、`/docs`、`/status` 均返回 HTTP 200，入口 JS、CSS 与 `chunk-docs` 的 HTTP 内容 SHA-256 与本次构建一致。体验实例使用现有 SQLite 演示库的一致性快照，`PRAGMA quick_check` 通过，原库文件指纹保持一致。演示快照当前没有已公开模型，模型展示由隔离数据库中的 Playwright 用例验证。 |
| 范围 | 零 DDL 迁移、零新增依赖，云端费用 `$0.00`。付款回归使用本机结账桩，兑换码在隔离 SQLite 中实际入账。 |
