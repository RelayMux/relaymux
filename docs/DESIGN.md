# Design System: RelayMux

RelayMux adopts **Arco Design Pro 2.0** tuned to ByteDance's modern cloud console aesthetic (modeled after Volcengine Ark): high visual restraint, two-tone shell separation, crisp bordered `32px` single-row controls, neutral dark KPI typography, uncluttered tables, and calm VChart visualizations. All visual rules below are **globally encoded** in `web/src/styles/index.css`, `web/src/components/ui/controls.css`, and shared `web/src/components/ui/*` + `web/src/components/charts/*` primitives so every existing and future page inherits them automatically.

References: [Arco Design Pro 2.0](https://github.com/arco-design/arco-design-pro), [Figma community design resource](https://www.figma.com/design/polpdxPGyLsqxgs40KR54y/Arco-Design-Pro-2.0-%E8%AE%BE%E8%AE%A1%E8%B5%84%E6%BA%90--Community-?node-id=236-30024), [Arco React component reference](https://github.com/arco-design/arco-design-skill/tree/main/skills/arco-design), and [M7 scope and acceptance plan](subsystems/m7-arco.md).

## 1. Global visual architecture (Encoded in Shared Layer)

- **CSS Cascade Layer Order (`web/src/styles/index.css`)**: Always keep `@layer theme, base, arco, components, utilities, relaymux-base;`. `@layer arco` MUST precede `@layer utilities` so Tailwind layout utilities on Arco components work reliably without inline-style hacks.
- **Two-Tone Shell & Surface Hierarchy (`AppShell`, `controls.css`, `ProCard`, `Panel`)**:
  - **Outer chrome (Topbar + Sidebar)**: soft cool-grey `--color-fill-1` (`#F7F8FA` light) / `--color-bg-1` (`#17171A` dark); sidebar menu items are transparent with a crisp `--color-bg-2` rounded active pill.
  - **Main Workspace**: crisp `--color-bg-2` (`#FFFFFF` light / `#232324` dark) rounded content sheet (`rounded-tl-[12px]`, subtle hairline edge) separating navigation chrome from data.
  - **Content Blocks**: KPI/summary clusters use borderless tinted sub-surfaces (`bg-arco-fill-1`, `rounded-arco-large` = `8px`); charts, forms, and tables use clean `--color-bg-2` cards with `8px` radius and subtle `1px solid var(--color-border-1)`. Never nest bordered cards inside bordered cards.
- **Crisp Bordered Form Controls (`controls.css`)**: Inputs, selects, textareas, and date pickers use `--color-bg-2` background with a clean `1px solid var(--color-border-2)` hairline border and `4px` radius (`--border-radius-medium`)—never sea-of-grey borderless blocks. Segmented toggles use a compact `--color-fill-2` track with a crisp `--color-bg-2` active thumb.

## 2. Information density, typography & color restraint

- **Neutral Dark KPI Discipline (`KpiCard`, `MetricStrip`)**: Large KPI values (`24px`, `font-weight: 600`, tabular numerals) ALWAYS render in neutral `--color-text-1` (`#1D2129` light). Never color large KPI figures with rainbow green/blue/orange palettes. Pair hero KPI cards with soft tinted `36px` rounded icon badges (`KpiCard`) and concise comparative subtitles (e.g. 24h vs 7d) as visual anchors; keep operational health as a compact status pill beside the header rather than occupying hero KPI space.
- **Single-Row `32px` Filter Bars & Native Date Ranges**: Place primary time presets (segmented control), key status/search controls, native Arco `<DateRangePicker />` (never raw browser `<input type="date">` controls), and refresh/reset actions on one compact `32px`-aligned toolbar row. Collapse secondary filter fields behind a toggleable "Filters" strip (auto-expanded when any secondary filter is active) so tables stay immediately visible above the fold.
- **Clean Hierarchy without Line Clutter (`PanelHeader`, `PageHeader`)**: Separate card titles from bodies through spacing (`px-5 pt-4 pb-1`), not full-width divider lines. Omit verbose explanatory subtitles below page headings when the heading and breadcrumb are self-evident.
- **Type & Readability**: Self-contained local sans stack with CJK fallback + `antialiased` smoothing; JetBrains Mono + `tabular-nums` strictly for numbers, IDs, endpoints, secrets, and code; no font CDN; minimum label size `12px`.

## 3. Tables & Charts discipline

- **Product-Grade Tables (`DataTable`, `controls.css`)**:
  - `40px` soft `--color-fill-1` headers (`13px`, medium), `48px` comfortable rows (`padding: 12px 16px`), horizontal hairline rules only.
  - **Typography rhythm over raw database dumps**: Render primary identifiers (e.g. model name) in crisp sans-serif Medium with secondary IDs tucked beneath in muted `12px` text; use `tabular-nums` sans-serif for numbers/amounts instead of setting entire tables in monospace. Use calm status dots (`StatusDot`) instead of heavy solid color blocks.
  - **Auto-hide empty/small table chrome**: Place row counts on the left and compact page-size + column toggles on the right; omit instructional boilerplate ("Click a row for detail", "Sort applies to current page"). Hide toolbar chrome on empty tables, omit column toggles on compact `<= 6`-column tables, and only mark high-value numeric/time columns as sortable.
  - Keep a safe scroll container on narrow screens only when rows exist (`scroll` omitted on empty tables to prevent phantom scrollbars).
- **Calm VChart Visualizations (`chart-tones.ts`, `trend-spec.ts`, `InteractiveTrendChart`, `DonutShareChart`)**:
  - Render via `@visactor/react-vchart` with its official Arco theme; distinct units get distinct plots.
  - **Dimensional low-clutter styling**: smooth `2px` lines (`curveType: "monotone"`) with a subtle vertical linear area fill (`16% -> 0%` opacity) on the primary series only, hide resting point markers (reveal on hover), soft horizontal dashed gridlines only, integer-friendly Y-axis ticks on count/empty series, slim donut rings (`innerRadius: 0.72`).
  - **Harmonious palette**: primary brand blue (`--primary-6`) paired with soft cyan (`--cyan-6`) and warm amber (`--orange-5`)—avoid clashing saturated blue + neon green.
  - **Clean legends**: borderless inline swatch + `12px` muted label (never heavy grey button pills); compact segmented mode switch.

## 4. Surfaces, component boundary & enforced constraints

- **Surfaces**: Admin (operator telemetry, logs, catalog, billing, ops), Portal (customer-only vocabulary, one-time API key reveal with copy fallback), Docs (public catalog, quickstart, plans, runtime brand & attribution).
- **Component Boundary**: Centralize `@arco-design/web-react` imports in `web/src/components/ui/` (including native primitive re-exports via `web/src/components/ui/arco.tsx` and global theme overrides in `web/src/components/ui/controls.css`). Business pages under `web/src/apps/*` must compose through `@/components/ui` and must never target `.arco-*` selectors or hardcode colors.
- **Enforced Mechanical Ratchets**: ESLint (`no-hardcoded-colors`, `no-banned-visuals`, `no-legacy-relaymux-tokens`, `no-raw-third-party-primitives`, physical `docs`/`portal`/`admin` import firewall), `check-arco-ratchet.mjs`, `check:loc` (`<= 600 LOC`), `check:i18n`, and `check:whitelabel`. No gradients, heavy shadows, UI emojis, or non-Arco UI kits.
