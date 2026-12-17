# Design System: RelayMux

- **Stitch Project ID:** `1893312933872933640`
- **Dark Design System Asset:** `assets/13822024379653135967` (*RelayMux Industrial Dark*)
- **Light Design System Asset:** `assets/11893555341946370583` (*RelayMux Industrial Light*)
- **Reference Screens:**
  - `01` Admin · Models & Routes (Dark): `36a9ece2719d4ad5b6477d08f97e9947`
  - `02` Admin · Margin Analytics (Dark): `b3497325fdc345c09e1bbb4ffb4a814b`
  - `03` Portal · Workspace Overview (Dark): `a6863c8b3a3349168f726dd46f0d8556`
  - `04` Docs · Public Catalog (Light): `7e14a4b3e87d4c58b57f4edaba95244b`

---

## 1. Visual Theme & Atmosphere

A calm, disciplined, precision-engineered industrial interface inspired by Linear and modern developer control planes. Operational density is balanced (6/10) — structured like a refined cockpit rather than a marketing billboard. Surfaces rely on quiet tonal stepping and razor-thin `1px` hairline borders instead of heavy drop shadows or glowing effects. Designed as a neutral, white-label-ready commercial gateway foundation with a calibrated Dark Mode primary canvas and a crisp Light Mode daylight mirror.

---

## 2. Three-Layer Token Architecture (`web/src/styles/tokens.css`)

All colors, surfaces, borders, typography, and runtime white-label overrides flow strictly through three layers:

1. **Layer 1 — Primitive Tokens (`--rm-raw-*`)**: Immutable calibrated neutral ramps, accents, functional signals, font stacks, radii, and layout geometry. Never referenced directly by business pages.
2. **Layer 2 — Semantic Tokens (`--surface-*`, `--border-*`, `--text-*`, `--signal-*`)**: Mapped per `[data-theme="dark"]` and `[data-theme="light"]`. Mapped into Tailwind utility classes (`bg-canvas`, `bg-panel`, `bg-elevated`, `border-hairline`, `text-primary`, `text-secondary`, `text-tertiary`, `text-healthy`, `text-warning`, `text-danger`).
3. **Layer 3 — Brand Runtime Tokens (`--brand-accent`, `--brand-accent-hover`, `--brand-accent-subtle`, `--brand-accent-border`)**: Dynamically overridden in `<style id="brand-tokens">` by Go `cmd/server` per `Host` before first paint, using `color-mix()` derivations so a single tenant hex accent adapts cleanly across buttons, tabs, focus rings, and active route markers without FOUC.

### Dark Mode Palette (Primary Industrial Canvas)

| Role | Token | Value | Usage |
| :--- | :--- | :--- | :--- |
| Soft Obsidian Slate | `--surface-canvas` | `#111318` | Primary app background canvas; never `#000000` |
| Graphite Panel | `--surface-panel` | `#181B22` | Sidebar, top bar, primary container panels |
| Elevated Charcoal | `--surface-elevated` | `#20242E` | Interactive row hover, active inspector, dropdowns, modals |
| Hairline Slate Border | `--border-hairline` | `#272C36` | `1px` structural dividers, table borders, panel outlines |
| Cloud Ink | `--text-primary` | `#EDF0F5` | Headings, key numeric metrics, active nav labels |
| Steel Mist | `--text-secondary` | `#9AA3B2` | Body text, table metadata, inactive nav labels |
| Muted Pewter | `--text-tertiary` | `#626B7A` | Captions, timestamps, shortcut hints, placeholders |
| Calibrated Ice Steel | `--brand-accent` | `#4C86C6` | Singular primary accent (saturation < 60%, zero neon glow) |

### Light Mode Palette (Daylight Mirror)

| Role | Token | Value | Usage |
| :--- | :--- | :--- | :--- |
| Alabaster Canvas | `--surface-canvas` | `#F3F5F8` | Primary daylight background |
| Pure Paper Surface | `--surface-panel` | `#FFFFFF` (+ `--shadow-panel` `0 1px 2px rgba(15, 23, 42, 0.04)`) | Elevated tables, inspector panes, panels; semantic shadow defined only in `tokens.css`/`@theme` |
| Soft Fog Hover | `--surface-elevated` | `#EFF1F5` | Subtle hover fills and secondary controls |
| Mist Hairline | `--border-hairline` | `#E4E7EE` | Crisp `1px` structural borders and dividers |
| Deep Slate Ink | `--text-primary` | `#181B22` | Primary typography and numeric metrics |
| Cool Graphite | `--text-secondary` | `#586170` | Secondary metadata and labels |
| Steel Cobalt Accent | `--brand-accent` | `#2E64A4` | Contrast-calibrated singular accent on light surfaces |

### Muted Functional Signals (Status Dots & Compact Badges Only)

| Role | Token | Value | Usage |
| :--- | :--- | :--- | :--- |
| Sage Signal | `--signal-healthy` | `#34A874` | Healthy upstream route, active subscription, positive margin |
| Amber Signal | `--signal-warning` | `#D4963A` | Failover active, rate-limit approaching, degraded probe |
| Rust Signal | `--signal-danger` | `#D45B5B` | Margin-inversion block, open circuit breaker, billing error |

Subtle semantic variants (`--signal-healthy-subtle`, `--signal-warning-subtle`, `--signal-danger-subtle`) back `bg-*-subtle` badges and align existing `bg-healthy-subtle`/`bg-danger-subtle` usages.

---

## 3. Typography Rules

- **CJK-Aware Sans Stack**: `"Geist Variable", "Geist", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei UI", "Noto Sans SC", -apple-system, sans-serif`. Disable negative letter-spacing under `html[lang="zh-CN"]` so Chinese glyphs are never compressed.
- **Calibrated Hierarchy**: `h1 22–24px`, `h2 16px`, body `14px`, minimum label `12px`; hierarchy via weight and contrast, not oversized marketing headings (no fixed negative tracking on CJK).
- **Body & Controls**: `14px` operational sizing, `1.5` line-height, `Geist` (`400`/`500`).
- **Monospace & Numeric Data**: `JetBrains Mono` (`400`/`500`) with `font-variant-numeric: tabular-nums`; `tabular-mono` is restricted strictly to numbers, money, IDs, keys, and code (never body text, labels, or prose).
- **Self-Hosted Fonts**: Bundled locally via Fontsource inside the embedded Vite output so air-gapped and mainland China deployments never depend on external font CDNs.
- **Banned Fonts**: `Inter` and generic serif font families are strictly prohibited.

---

## 4. Component & Layout Whitelist

Business views under `web/src/apps/**` must compose exclusively from wrapped standard components in `web/src/components/ui/` and `web/src/components/shell/`:

- **Controls**: `Button` (`h-9` / `36px` default controls, `8px` control radius, flat fill, `1px` border), `Input` (`h-9`, `8px` radius, `--brand-accent` focus ring), `Tabs`, `Badge`, `StatusDot`, zero-new-dependency WAI-ARIA `Accordion` (`web/src/components/ui/accordion.tsx`, CSS `grid-template-rows` smooth expand, `prefers-reduced-motion` aware).
- **Containers & Data**: `Panel` (`12px` radius, `1px` hairline border, `p-5/p-6` panel padding, `space-y-6` section rhythm, token-only `--shadow-panel` on light panels), `MetricStrip` (horizontal metrics separated by `1px` vertical hairlines, never framed inside bordered `Panel`), `DataTable` (`>= 48px` rows with two-line primary/secondary cells, sticky `12px` uppercase header, right-aligned `tabular-nums`, scroll-safe wrapper, upgraded with sorting, column visibility, page-size selector, and Reset Filters), `FilterBar`, `SplitInspector` (asymmetric list/inspector cockpit collapsing cleanly below `768px`), `CodeBlock`, `EmptyState`, `SkeletonBar`. Zero box-in-box nesting: `Panel` must not frame bordered `MetricStrip`/`DataTable`.
- **Progressive Disclosure & CRUD**: Create/edit flows live in animated `Drawer`/`Modal` surfaces (never always-open inline forms above tables); each page keeps a clean `PageHeader` + primary CTA + compact `FilterBar` + spacious table/cards.
- **Charts**: Token-styled SVG components under `web/src/components/charts/` (`InteractiveTrendChart`, `HorizontalRankChart`, `DonutShareChart`, `MiniSparkline`) — crosshair, tooltip, legend toggles, and line/bar/stacked switching with no third-party chart libraries.
- **Motion Constitution (`web/src/styles/motion.css`)**: Restrained micro-motion at `150–220ms` with `cubic-bezier(0.16, 1, 0.3, 1)` for Radix `data-[state]` Drawer/Modal/CommandPalette/Toast transitions, Copy→Check feedback, and view/tab fades; full `@media (prefers-reduced-motion: reduce)` degradation.
- **Navigation Shell (`AppShell`)**: Collapsible `220px ↔ 60px` desktop sidebar (persisted in `localStorage`) + compact `48px` top breadcrumb bar with single-line `Cmd+K` search trigger, Light/Dark theme switch, and notification bell slot; collapses into a drawer on mobile (`< 768px`) with zero horizontal overflow.

### Implementation Refinements From Stitch Review

- Top `Cmd+K` search control stays strictly single-line (`whitespace-nowrap`, never wraps into 2 lines).
- In Admin `Models & Routes`, the `Provider` column renders a structured two-line cell (bold provider name + secondary procurement cost mode) to prevent awkward narrow wrapping.
- In Docs `Model Catalog`, the `Capabilities` column renders compact wrap-safe badges inside a scroll-safe table wrapper so cells never clip at desktop or mobile widths.

---

## 5. Strictly Banned Anti-Patterns (Enforced by ESLint & CI)

1. **No hardcoded colors in business pages**: Hex (`#...`), `rgb()`, `rgba()`, `hsl()`, `oklch()`, Tailwind arbitrary colors (`bg-[#...]`), and raw Tailwind color scales (`bg-blue-500`, `text-slate-400`, `bg-black`, `bg-white`) are blocked by ESLint in `web/src/apps/**` and `web/src/components/**`. Semantic `--shadow-panel` is defined only in `tokens.css`/`@theme`; inline `rgba()` in JSX is never allowed.
2. **No gradients or neon shadows**: `bg-gradient-*`, `bg-linear-*`, `linear-gradient()`, `shadow-md/lg/xl/2xl`, `drop-shadow`, and glowing button shadows are banned. Token-only `--shadow-panel` (`0 1px 2px rgba(15, 23, 42, 0.04)`) is explicitly permitted.
3. **No raw third-party UI primitives in business pages**: Direct imports of `@radix-ui/*` or external UI kits inside `web/src/apps/**` are banned; wrap primitives in `web/src/components/ui/` first.
4. **No emojis in UI chrome, labels, or headings**.
5. **No `Inter` or serif fonts**.
6. **No generic 3-column equal KPI card grids**, marketing fluff copy (*Elevate*, *Seamless*, *Unleash*, *Next-Gen*), fabricated uptime claims, or placeholder identities (*John Doe*, *Acme*).
