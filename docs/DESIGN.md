# Design System: RelayMux

M7 uses [Arco Design Pro 2.0](https://github.com/arco-design/arco-design-pro), the [Figma community design resource](https://www.figma.com/design/polpdxPGyLsqxgs40KR54y/Arco-Design-Pro-2.0-%E8%AE%BE%E8%AE%A1%E8%B5%84%E6%BA%90--Community-?node-id=236-30024) and the official [Arco React component reference](https://github.com/arco-design/arco-design-skill/tree/main/skills/arco-design). See the [M7 scope and acceptance plan](subsystems/m7-arco.md).

## 1. Surfaces and layout

- **Admin:** an application header with workspace controls; a grouped, collapsible sidebar; the current path and one page heading in the content. Place the main action by the heading, filter controls immediately before results, and row actions beside their row. Keep the table, filter and pager together. Render create/edit and inspect flows in Arco drawers or modals.
- **Portal:** use the same navigation and form patterns, with customer vocabulary and without operator data. Keep balance, usage, setup and recent account actions easy to find. New API keys are one-time reveal dialogs with a labeled copy control and a manual fallback.
- **Docs:** a distinct public header with visible page navigation at narrow widths. Give the catalog a single work area with its filters, view and unit switches, results, and pager together. Use one top-level Console entry and group API actions with the relevant documentation. Preserve the runtime brand and attribution.
- **Dashboard and telemetry:** group request counts, token traffic, cache, latency and throughput by task. Use Arco tabs to switch metrics with incompatible scales, and links to drill into matching request rows.

## 2. Token and type rules

- Use Arco's light and dark neutral backgrounds, component fills, interaction states and radii. Divide sections through spacing and surface changes; avoid framing a card inside another card.
- Use Arco primitives, semantic variables, and component tokens directly. The shipped Arco CSS defines values, states, and radii. Layout utilities may reference those variables by name. Explicit validated per-host accents use Arco’s theming API; the default leaves the standard primary palette intact. Portals use the same theme and locale as the main surface.
- Use the local sans stack with CJK fallback. Maintain an obvious distinction between a page heading, section title and body. Use tabular figures and monospace only where numbers, IDs, secrets or code need it. Keep the application self-contained; no font CDN.

## 3. Component boundary

- Use `@arco-design/web-react` in `web/src/components/ui/`. Business pages and shells use those shared components rather than importing external UI kits. Arco Table, Pagination, Card, Tabs, Menu, Drawer, Modal, Input, Select, Checkbox, Skeleton and Empty are the implementation, not a second visual theme over the previous toolkit.
- Use native semantic elements for links and structural markup where appropriate. Keep page styling to structure and layout. Do not override Arco component styles from business pages or rebuild buttons, dropdowns, focus traps, and overlays with page-level CSS. Preserve key labels, keyboard traversal, close behavior and focus restoration.
- Render charts with VChart React components and its official Arco theme. Keep chart data, keyboard readout, tooltips, readable axes, and reduced-motion behavior. Distinct units get distinct plots. Do not implement chart marks or axes in application SVG.
- Keep a safe scroll container around tables on narrow screens. Navigation moves into an accessible drawer; the document itself must not scroll horizontally. States are labeled, not communicated by color alone.

## 4. Enforced constraints

No business-level hardcoded colors, gradients, glowing shadows, UI emojis, Inter or serif fonts. Maintain the Docs/Portal/Admin import and data firewalls, including the distinction between customer-facing prices and operator-only procurement information. Production releases still require the repository verification gates. For M7 local acceptance, use the dev preview and defer packaging until visual sign-off.
