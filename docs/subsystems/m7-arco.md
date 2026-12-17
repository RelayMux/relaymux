# M7 · Arco Design Pro frontend rebuild

**Direction approved 2026-12-17:** replace the old visual system across Admin, Portal and Docs with Arco Design Pro 2.0. Retire the previous component implementation and visual behavior. Review a running development preview with the existing local Docker data before any production packaging. Branch `work/m7-arco`, based on M6 `161c41d`.

## Visual and architectural contract

- Use the community [Figma design resource](https://www.figma.com/design/polpdxPGyLsqxgs40KR54y/Arco-Design-Pro-2.0-%E8%AE%BE%E8%AE%A1%E8%B5%84%E6%BA%90--Community-?node-id=236-30024), the MIT [Arco Design Pro](https://github.com/arco-design/arco-design-pro) templates as visual references, and the official [React skill](https://github.com/arco-design/arco-design-skill/tree/main/skills/arco-design) for component APIs. Write RelayMux-specific views on its Vite/React/TypeScript stack.
- `@arco-design/web-react` is the UI implementation. Centralize imports in `web/src/components/ui` and keep the app boundary mechanically checked. Use Arco's Layout, Menu, Breadcrumb, PageHeader, Card, Button, Input, Select, Checkbox, Tabs, Table, Pagination, Drawer, Modal, Collapse, Message, Skeleton, Empty and Tag where they match the behavior. Remove Radix runtime imports and dependencies; no parallel old/new theme switch. Tailwind remains a layout utility. VChart React with its official Arco theme renders the charts; existing data and interaction semantics stay intact.
- Admin: Pro-style navigation, page heading, dense but legible tables, coordinated filter rows, and dashboard/telemetry with grouped KPI and chart regions. Portal: same patterns with customer-only terminology, coherent model/usage/key workflows. Docs: public navigation, an editorial header, a catalog with aligned filters and clearly grouped quickstart content. Reorganize the current features rather than adding dummy pages or duplicating business logic. For Docs, use a Pro-style page heading and a single catalog card grouping filters, view and unit controls, table, and pager. Put entry to the Console in the global navigation once; keep API and discovery actions next to their content.
- Use Arco’s stock primitive, semantic, and component tokens as the sole visual source. Remove the RelayMux palette, prior default blues, and page-level styles that override Arco components. Shared Tailwind utilities may reference Arco tokens directly, without redefining their values. Only explicitly configured per-host accents customize Arco’s primary palette. Preserve runtime branding, attribution, dark theme, localized overlays and EN/ZH. Keep the layout coherent at 390 px.
- Preserve existing API, route, identity, billing, model registry, white-label and Mock data contracts. There is no data migration or Docker volume replacement. Frontend implementation and old component DOM/CSS are not compatibility surfaces.

## Implementation and acceptance

1. **Foundation:** Arco-native provider/theme, removal of the previous token layer, component migration, dev proxy and import/token ratchets. Preview in a dev server on loopback backed by the already running Docker Desktop M6 API. Expose API, inference, discovery and signed-media paths to the preview via that proxy. The application remains one codebase and all three surfaces keep separate entry chunks.
2. **Views:** rebuild shared navigation/login and all three surfaces, starting with Admin telemetry/logs, Portal use/key creation and the public catalog. Reuse behavior and use Arco page layouts and controls rather than duplicating M6 styling.
3. **Local review:** static type/lint/LOC/i18n and development-browser checks only, including light/dark, navigation, hour drilldown, table interactions and the one-time key flow. Supply a live preview URL with the same Mock data. Hold `pnpm build`, production Playwright, packaging, release tags and replacement of the running image for explicit user approval after the local visual review.

Acceptance evidence for the native design system:
- The fallback brand renders the upstream primary in both themes (`#165DFF` light, `#3C7EFF` dark). A named tenant still receives its configured primary through Arco.
- No old palette declarations or component-skin selectors remain in business pages. At 390 px the page fits the viewport; wide tables scroll within the table.
- The public catalog has one work area and one global Console entry. The existing Mock filters, pricing units, details, and copy behavior remain accessible.

## Docker Desktop visual review

Run `pnpm --dir web dev --host 127.0.0.1 --port 5177 --strictPort` with the local RelayMux API at `http://127.0.0.1:8080`. Open `/docs`, `/admin/telemetry`, `/admin/logs`, `/portal/usage`, and `/portal/keys` on the preview origin. The telemetry and usage pages default to the last 24 hours; use the 7-day preset to review the broader Mock history. Sign in with the existing database account. Set `RELAYMUX_DEV_API_ORIGIN` to point a separate Vite instance at a disposable database for automated checks that create or modify records.

Arco React is pinned at 2.66.20. The pnpm patch in `web/patches/` corrects React 19 ref access in Arco's shared ref helper and popup trigger. Drop it after an upstream upgrade passes the browser checks without ref warnings.

## Local preview verification

- The Docs catalog loaded the existing Docker Desktop dataset (6 models and 3 plans). Chromium confirmed the stock light and dark primary colors, the single Console entry, and no document overflow at desktop and 390 px. A separate named test brand confirmed the configured primary and commercial attribution behavior.
- The Admin and Portal preview routes rendered at 1440 px and 390 px in both themes. Brand and API Go tests, frontend type/lint/i18n/LOC checks, and the native-token ratchet ran without production packaging.
- Chromium development regression against the isolated SQLite test backend: 18/18 passed across desktop and mobile, including usage drilldowns, native table interactions, and one-time API key copy. The production SSR/bundle checks and packaging remain pending local visual approval.

## Visual review corrections

- Use the installed official Arco React Skill. Match the approved Figma [query table frame](https://www.figma.com/design/polpdxPGyLsqxgs40KR54y/Arco-Design-Pro-2.0-%E8%AE%BE%E8%AE%A1%E8%B5%84%E6%BA%90--Community-?node-id=276-53790): the 1440 px reference has a 60 px header, a 220 px sidebar, 20 px horizontal workspace gutters, a breadcrumb above the workspace, and a padded query/results surface. Apply the pattern to Admin request logs without changing filters, pagination, or UTC drilldown.
- Use native Arco cards for subscription plans. Keep the name, duration, exact price and quota values inside the card padding, with one clearly separated purchase action. Check equal grid alignment, empty quotas, the full Chinese Mock page, and a 390 px viewport.
- Use VisActor VChart React and its Arco theme to render trends, sparklines, and donut charts. Use Arco components for rank bars, not hand-drawn marks. Preserve line/grouped/stacked modes, the distinction between missing and zero values, screen-reader and keyboard access, reduced motion, and exact time-bucket navigation.
- Review the running pages in Chromium using the existing Mock data before installing the corrected image at port 8080. Keep the existing volume and a checked backup on replacement.

The native layout correction was reviewed in Chromium against the reference frame and the Mock plans. At 1440×900, Request Logs uses the 60 px header, 220 px Sider, and a workspace at `(240, 116)` with width `1180px`. The three plan cards use Arco's 16 px body padding and aligned actions at desktop and 390 px, including missing quotas. Empty lists omit the pager. With the existing Mock usage data, VChart canvas plots rendered and the log drilldown used `[2026-12-14T23:00:00Z, 2026-12-15T00:00:00Z)`. The targeted desktop/mobile browser suite passed 10/10.
