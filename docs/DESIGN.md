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
| Deep Obsidian Slate | `--surface-canvas` | `#0B0C0E` | Primary app background canvas; never `#000000` |
| Graphite Panel | `--surface-panel` | `#111317` | Sidebar, top bar, primary container panels |
| Elevated Charcoal | `--surface-elevated` | `#171A20` | Interactive row hover, active inspector, dropdowns, modals |
| Hairline Slate Border | `--border-hairline` | `#242830` | `1px` structural dividers, table borders, panel outlines |
| Crisp Cloud Ink | `--text-primary` | `#F2F4F8` | Headings, key numeric metrics, active nav labels |
| Steel Mist | `--text-secondary` | `#9AA3B2` | Body text, table metadata, inactive nav labels |
| Muted Pewter | `--text-tertiary` | `#626B7A` | Captions, timestamps, shortcut hints, placeholders |
| Calibrated Ice Steel | `--brand-accent` | `#4C86C6` | Singular primary accent (saturation < 60%, zero neon glow) |

### Light Mode Palette (Daylight Mirror)

| Role | Token | Value | Usage |
| :--- | :--- | :--- | :--- |
| Alabaster Canvas | `--surface-canvas` | `#F7F8FA` | Primary daylight background |
| Pure Paper Surface | `--surface-panel` | `#FFFFFF` | Elevated tables, inspector panes, panels |
| Soft Fog Hover | `--surface-elevated` | `#EFF1F5` | Subtle hover fills and secondary controls |
| Mist Hairline | `--border-hairline` | `#E2E6ED` | Crisp `1px` structural borders and dividers |
| Deep Slate Ink | `--text-primary` | `#111318` | Primary typography and numeric metrics |
| Cool Graphite | `--text-secondary` | `#586170` | Secondary metadata and labels |
| Steel Cobalt Accent | `--brand-accent` | `#2E64A4` | Contrast-calibrated singular accent on light surfaces |

### Muted Functional Signals (Status Dots & Compact Badges Only)

| Role | Token | Value | Usage |
| :--- | :--- | :--- | :--- |
| Sage Signal | `--signal-healthy` | `#34A874` | Healthy upstream route, active subscription, positive margin |
| Amber Signal | `--signal-warning` | `#D4963A` | Failover active, rate-limit approaching, degraded probe |
| Rust Signal | `--signal-danger` | `#D45B5B` | Margin-inversion block, open circuit breaker, billing error |

---

## 3. Typography Rules

- **Display & UI Headings**: `Geist` (`500`/`600`), tight tracking (`-0.02em`), restrained scale (`20px–24px` page titles; hierarchy via weight and contrast, not oversized marketing headings).
- **Body & Controls**: `Geist` (`400`/`500`), crisp `13px–14px` operational sizing, `1.5` line-height.
- **Monospace & Numeric Data**: `JetBrains Mono` (`400`/`500`) with `font-variant-numeric: tabular-nums` enforced on all model IDs, API keys, endpoints, token counts, currency prices, costs, gross margin percentages, and latency numbers.
- **Self-Hosted Fonts**: Bundled locally via Fontsource inside the embedded Vite output so air-gapped and mainland China deployments never depend on external font CDNs.
- **Banned Fonts**: `Inter` and generic serif font families are strictly prohibited.

---

## 4. Component & Layout Whitelist

Business views under `web/src/apps/**` must compose exclusively from wrapped standard components in `web/src/components/ui/` and `web/src/components/shell/`:

- **Controls**: `Button` (`28px`/`32px`/`36px` heights, `6px` radius, flat fill, `1px` border), `Input` (`32px` height, `6px` radius, `--brand-accent` focus ring), `Tabs`, `Badge`, `StatusDot`.
- **Containers & Data**: `Panel` (`8px` radius, `1px` hairline border), `MetricStrip` (horizontal metrics separated by `1px` vertical hairlines), `DataTable` (`36px` rows, sticky `12px` uppercase header, right-aligned `tabular-nums`, scroll-safe wrapper), `FilterBar`, `SplitInspector` (asymmetric list/inspector cockpit collapsing cleanly below `768px`), `CodeBlock`, `EmptyState`, `SkeletonBar`.
- **Navigation Shell (`AppShell`)**: Fixed `220px` collapsible left sidebar + compact `48px` top breadcrumb bar with single-line `Cmd+K` search trigger and Light/Dark theme switch; collapses into a drawer on mobile (`< 768px`) with zero horizontal overflow.

### Implementation Refinements From Stitch Review

- Top `Cmd+K` search control stays strictly single-line (`whitespace-nowrap`, never wraps into 2 lines).
- In Admin `Models & Routes`, the `Provider` column renders a structured two-line cell (bold provider name + secondary procurement cost mode) to prevent awkward narrow wrapping.
- In Docs `Model Catalog`, the `Capabilities` column renders compact wrap-safe badges inside a scroll-safe table wrapper so cells never clip at desktop or mobile widths.

---

## 5. Strictly Banned Anti-Patterns (Enforced by ESLint & CI)

1. **No hardcoded colors in business pages**: Hex (`#...`), `rgb()`, `rgba()`, `hsl()`, `oklch()`, Tailwind arbitrary colors (`bg-[#...]`), and raw Tailwind color scales (`bg-blue-500`, `text-slate-400`, `bg-black`, `bg-white`) are blocked by ESLint in `web/src/apps/**` and `web/src/components/**`.
2. **No gradients or neon shadows**: `bg-gradient-*`, `bg-linear-*`, `linear-gradient()`, `shadow-lg/xl/2xl`, and glowing button shadows are banned.
3. **No raw third-party UI primitives in business pages**: Direct imports of `@radix-ui/*` or external UI kits inside `web/src/apps/**` are banned; wrap primitives in `web/src/components/ui/` first.
4. **No emojis in UI chrome, labels, or headings**.
5. **No `Inter` or serif fonts**.
6. **No generic 3-column equal KPI card grids**, marketing fluff copy (*Elevate*, *Seamless*, *Unleash*, *Next-Gen*), fabricated uptime claims, or placeholder identities (*John Doe*, *Acme*).
