# RelayMux Frontend Design System

M12 defines the visual and interaction standards for the public Docs, developer Portal, first-run setup, and Admin console. The shared implementation uses Tailwind CSS v4, Radix UI, TanStack Table, React Day Picker v9, and VChart. [M12 specification and local acceptance](subsystems/m12-openrouter-ui-rebuild.md)

## Themes and typography

| Token | Dark · Ink and Volt | Light · Cloud and Grape |
| --- | --- | --- |
| Canvas `--bg` | `#03080a` | `#fcfcfe` |
| Card and sidebar | `#080d0f` | `#ffffff` |
| Secondary surface `--surface` | `#111618` | `#f5f6f8` |
| Primary text `--fg` | `#fcfcfe` | `#03080a` |
| Accent `--primary` | `#c8ff00` | `#7624f4` |
| Text on the accent `--primary-fg` | `#03080a` | `#fcfcfe` |

Use semantic classes from [tokens.css](../web/src/styles/tokens.css), such as `bg-bg`, `bg-card`, `border-border`, `text-fg-2`, and `bg-primary text-primary-fg`. Derive selected backgrounds and accent borders through `--primary-soft` and `--primary-border`. Use the matching positive, warning, negative, and info backgrounds and foregrounds. Pair each state color with a label, shape, or icon.

Go writes the theme before the first paint. A valid `?theme=` value takes precedence over `localStorage["relaymux-theme"]`, then the brand default applies. The unconfigured default is Dark. Named hosts can supply a color for each mode. Server-rendered `--primary` and `--primary-fg` overrides use relative luminance to select a contrasting foreground. The theme toggle updates `html[data-theme]` immediately and persists the selection.

Serve Plus Jakarta Sans Variable and JetBrains Mono Variable locally. Weight 450 is the body default. Use monospaced text for model IDs, API keys, and code, and preserve the global tabular figures for prices, counts, and latency. The sans stack includes system CJK fonts. The display tracking token resolves to zero under `html[lang="zh-CN"]`. The two font families use the SIL Open Font License. UI primitives use MIT-licensed libraries.

## Shared components and accessibility

- Use `@/components/ui` for buttons, fields, status, navigation, focus-managed overlays, and tables. Keep third-party implementation details inside these wrappers. `DataTable` uses TanStack Table for sorting, column visibility, and pagination. `DateRangePicker` combines a Radix Popover and React Day Picker v9 while keeping editable `YYYY-MM-DD` fields.
- Use Radix-backed dialogs, drawers, tabs, accordions, selects, and tooltips. Give each interactive element an accessible name. Support keyboard traversal, Escape dismissal and focus restoration. Use the two-layer focus ring, 4/6/8/12/24px radius scale, 80/150/240ms motion tokens, and the user's reduced-motion preference.
- Use VChart through `@/components/charts`. Its OpenRouter-style themes follow `html[data-theme]` and the active brand. Use transparent canvas, faint horizontal gridlines, readable legends, and semantic series colors.
- Use a 56px top bar and the shared search trigger with Command/Ctrl+K. Give console navigation a 220px collapsible sidebar with a single divider and a drawer on narrow screens. Keep tables and code samples scrollable within their own containers.

## Surface patterns

- **Docs.** Use a left-aligned headline and live catalog totals. Model discovery uses a 240px accordion filter column on desktop, a filter drawer on mobile, modality tabs with counts, List/Table views, and 12px model cards. The model drawer shows available specifications and copyable identifiers and examples. Show an explicit unknown value for catalog metadata the API has omitted.
- **Portal.** Reuse the catalog controls and scope available models to the signed-in user. Use a compact dismissible announcement strip and synchronized unread navigation. Present activity, billing, keys, tasks, and Playground with single bordered panels and succinct metrics.
- **Admin.** Use one primary canvas, single bordered panels, and 24px section spacing. Keep detailed edits in drawers or dialogs. Scope procurement and provider details to operator views.
- **Setup.** Keep the three setup steps clear, with persistent field labels, progress, and localized errors.

Keep Docs, Portal, and Admin in physically split bundles. Docs, Portal, setup, and shared components and libraries may not import Admin code. Use customer-facing terminology in every public and user-facing view. The ESLint import firewall and `pnpm run check:whitelabel` enforce the boundary. Keep EN and Simplified Chinese keys in sync, production files at or below 600 lines, and verify interaction at desktop and mobile widths in both themes.
