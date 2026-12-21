# RelayMux Transitional Design Principles

The Arco Design Pro 2.0 visual specification is retired. M12 defines its successor using OpenRouter-inspired semantic tokens, a dark default with full light-theme support, and Radix UI. [M12 design specification](subsystems/m12-openrouter-ui-rebuild.md)

- **White-label isolation.** Keep Docs, Portal, and Admin in separate bundles. Keep Admin code outside Docs, Portal, the setup wizard, and shared components and libraries. Use public and customer terminology on Docs, Portal, and setup screens. ESLint checks imports and `pnpm run check:whitelabel` scans built bundles for internal terms.
- **Accessibility.** Use semantic controls with accessible names, visible keyboard focus, and sufficient contrast in both themes. Pair color-coded states with text or another accessible cue.
- **Numeric alignment.** Apply `tabular-nums` to comparable numeric values, including amounts, counts, percentages, and latencies, so digits align in tables and metric displays.
