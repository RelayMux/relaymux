const HEX_COLOR_RE = /(?:^|[\s"'`(\[,:])#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b/;
const LEGACY_HEX_RE =
  /#(?:111318|181b22|20242e|262b37|0e1014|272c36|333946|edf0f5|9aa3b2|626b7a|f3f5f8|eff1f5|e7ebf1|f4f6f9|e4e7ee|cdd4e0|586170|768091|4c86c6|2e64a4|34a874|1e8256|d4963a|a86f18|d45b5b|ba3f3f)\b/i;
const FUNC_COLOR_RE = /(?<![A-Za-z0-9])(?:rgba?|hsla?|oklch|oklab|lab|lch)\s*\(/i;
const ARCO_COLOR_FN_RE =
  /(?:rgba?|hsla?)\(\s*var\(\s*--[a-z0-9-]+\s*\)(?:\s*,\s*[\d.]+%?)?\s*\)/gi;

function hasHardcodedColor(str) {
  if (HEX_COLOR_RE.test(str)) return true;
  return FUNC_COLOR_RE.test(str.replace(ARCO_COLOR_FN_RE, ""));
}
const TW_ARBITRARY_COLOR_RE = /\b(?:bg|text|border|ring|fill|stroke|outline)-\[(?:#|rgba?|hsla?|oklch)/i;
const TW_RAW_COLOR_RE =
  /(?:^|\s)(?:(?:hover|focus|focus-visible|active|disabled|group-hover|data-\[[^\]]+\]):)*(?:bg|text|border|ring|fill|stroke|outline)-(?:black|white|(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)(?:-\d{2,3})?(?:\/\d{1,3})?)(?=\s|$)/;

const GRADIENT_RE =
  /(?:^|\s)(?:(?:hover|focus|active):)*(?:bg-gradient-|bg-linear-|bg-radial-|bg-conic-)|\b(?:linear|radial|conic)-gradient\s*\(/i;
const HEAVY_SHADOW_RE =
  /(?:^|\s)(?:(?:hover|focus|active):)*(?:shadow-(?:md|lg|xl|2xl)|drop-shadow(?:-|\b))/;
const SUB_MIN_TEXT_RE = /\btext-\[(\d+(?:\.\d+)?)(px|rem|em)\]/g;
const BANNED_FONT_RE = /(?:^|\s)font-serif(?=\s|$)|\bInter\b/;
const EMOJI_RE = /\p{Extended_Pictographic}/u;

const LEGACY_TOKEN_RE =
  /(?<![A-Za-z0-9_-])(?:bg|text|border|ring|fill|stroke|outline|divide|placeholder|from|via|to|decoration|caret|accent|shadow|rounded)-(?:canvas|panel|elevated|hover|code|hairline|strong|primary|secondary|tertiary|on-accent|accent(?:-hover|-subtle|-border)?|healthy(?:-bg|-subtle|-border)?|warning(?:-bg|-subtle|-border)?|danger(?:-bg|-subtle|-border)?|control)(?![A-Za-z0-9_-])/;
const LEGACY_CSS_VAR_RE =
  /(?<![A-Za-z0-9_-])--(?:surface-[a-z0-9-]+|border-(?:hairline|strong)|text-(?:primary|secondary|tertiary|quaternary|on-accent)|signal-[a-z0-9-]+|brand-(?:accent(?:-[a-z0-9-]+)?|font-[a-z0-9-]+|radius-[a-z0-9-]+)|rm-raw-[a-z0-9-]+|shadow-panel)\b/i;
const ARCO_INTERNAL_SELECTOR_RE = /\.arco-[a-z0-9-]+/i;

const BANNED_UI_PACKAGES = [
  /^@radix-ui\//,
  /^@headlessui\//,
  /^@mui\//,
  /^@chakra-ui\//,
  /^antd(?:\/|$)/,
];

const ARCO_PACKAGE = "@arco-design/web-react";
const ARCO_ADAPTER_PATH = `${ARCO_PACKAGE}/es/_util/react-19-adapter`;
const ARCO_UI_ALLOWED_IMPORTS = new Set([ARCO_PACKAGE, `${ARCO_PACKAGE}/icon`]);
const ARCO_PROVIDER_ALLOWED_IMPORTS = new Set([
  ...ARCO_UI_ALLOWED_IMPORTS,
  `${ARCO_PACKAGE}/es/locale/en-US`,
  `${ARCO_PACKAGE}/es/locale/zh-CN`,
  ARCO_ADAPTER_PATH,
]);

function extractStaticStrings(node) {
  if (!node) return [];
  if (node.type === "Literal" && typeof node.value === "string") {
    return [{ value: node.value, node }];
  }
  if (node.type === "TemplateLiteral") {
    return node.quasis.map((q) => ({ value: q.value.cooked ?? q.value.raw, node: q }));
  }
  return [];
}

function isClassOrStyleAttribute(node) {
  let curr = node.parent;
  while (curr) {
    if (curr.type === "JSXAttribute") {
      const name = curr.name && curr.name.name;
      if (name === "className" || name === "style" || name === "fill" || name === "stroke" || name === "color") {
        return true;
      }
    }
    if (curr.type === "CallExpression") {
      const callee = curr.callee;
      if (callee && callee.type === "Identifier" && (callee.name === "cn" || callee.name === "cva" || callee.name === "clsx")) {
        return true;
      }
    }
    if (curr.type === "Property" && curr.key) {
      const keyName = curr.key.name || curr.key.value;
      if (
        typeof keyName === "string" &&
        /^(color|background|backgroundColor|borderColor|fill|stroke|boxShadow|fontFamily|className)$/i.test(keyName)
      ) {
        return true;
      }
    }
    curr = curr.parent;
  }
  return false;
}

const noHardcodedColors = {
  meta: {
    type: "problem",
    docs: {
      description:
        "Forbid hardcoded colors and raw Tailwind color scales; require native Arco token utilities or Arco CSS variables.",
    },
    schema: [],
  },
  create(context) {
    function inspect(str, node, forceCheck) {
      if (!str) return;
      if (TW_ARBITRARY_COLOR_RE.test(str) || TW_RAW_COLOR_RE.test(str)) {
        context.report({
          node,
          message:
            "Raw Tailwind colors are forbidden by docs/DESIGN.md. Use native Arco token classes (e.g. bg-arco-bg-2, bg-arco-fill-1, text-arco-text-1, border-arco-border-2).",
        });
        return;
      }
      if (LEGACY_HEX_RE.test(str)) {
        context.report({
          node,
          message:
            "Legacy RelayMux palette hex values are forbidden by docs/DESIGN.md. Use native Arco tokens (e.g. rgb(var(--primary-6))) or Arco token utilities.",
        });
        return;
      }
      if (forceCheck && hasHardcodedColor(str)) {
        context.report({
          node,
          message:
            "Hardcoded color values (#hex/rgb/hsl/oklch) are forbidden by docs/DESIGN.md. Use native Arco tokens (e.g. rgb(var(--primary-6))) or Arco token utilities.",
        });
      }
    }

    return {
      Literal(node) {
        if (typeof node.value !== "string") return;
        inspect(node.value, node, isClassOrStyleAttribute(node));
      },
      TemplateLiteral(node) {
        const force = isClassOrStyleAttribute(node);
        for (const item of extractStaticStrings(node)) {
          inspect(item.value, item.node, force);
        }
      },
    };
  },
};

const noBannedVisuals = {
  meta: {
    type: "problem",
    docs: {
      description:
        "Forbid gradients, heavy glow shadows, Inter/serif fonts, and UI chrome emojis per docs/DESIGN.md.",
    },
    schema: [],
  },
  create(context) {
    function inspectStyleText(str, node) {
      if (!str) return;
      if (GRADIENT_RE.test(str)) {
        context.report({
          node,
          message:
            "CSS gradients are forbidden by docs/DESIGN.md. Rely on flat tonal stepping and 1px hairline borders.",
        });
      }
      if (HEAVY_SHADOW_RE.test(str)) {
        context.report({
          node,
          message:
            "Heavy drop shadows and neon glows are forbidden by docs/DESIGN.md. Use 1px hairline borders.",
        });
      }
      if (BANNED_FONT_RE.test(str)) {
        context.report({
          node,
          message:
            "Inter and serif declarations are forbidden by docs/DESIGN.md. Use native Arco typography and JetBrains Mono for code/numeric values.",
        });
      }
      SUB_MIN_TEXT_RE.lastIndex = 0;
      let sizeMatch;
      while ((sizeMatch = SUB_MIN_TEXT_RE.exec(str)) !== null) {
        const size = Number(sizeMatch[1]);
        const px = sizeMatch[2] === "px" ? size : size * 16;
        if (px < 12) {
          context.report({
            node,
            message:
              "Text smaller than 12px is forbidden by docs/DESIGN.md. Minimum label size is 12px; use text-[12px] or larger.",
          });
          break;
        }
      }
    }

    function inspectEmoji(str, node) {
      if (str && EMOJI_RE.test(str)) {
        context.report({
          node,
          message: "Emojis in UI chrome, headings, or labels are forbidden by docs/DESIGN.md.",
        });
      }
    }

    return {
      Literal(node) {
        if (typeof node.value !== "string") return;
        if (isClassOrStyleAttribute(node)) {
          inspectStyleText(node.value, node);
        }
        inspectEmoji(node.value, node);
      },
      TemplateLiteral(node) {
        const isStyle = isClassOrStyleAttribute(node);
        for (const item of extractStaticStrings(node)) {
          if (isStyle) inspectStyleText(item.value, item.node);
          inspectEmoji(item.value, item.node);
        }
      },
      JSXText(node) {
        inspectEmoji(node.value, node);
      },
    };
  },
};

const noLegacyRelaymuxTokens = {
  meta: {
    type: "problem",
    docs: {
      description:
        "Forbid legacy RelayMux visual vocabulary, old CSS variables, and direct .arco-* component selectors; use native Arco components and token aliases.",
    },
    schema: [],
  },
  create(context) {
    function inspect(str, node) {
      if (!str) return;
      if (LEGACY_TOKEN_RE.test(str)) {
        context.report({
          node,
          message:
            "Legacy RelayMux token classes are forbidden by docs/DESIGN.md. Use native Arco aliases (bg-arco-fill-1/bg-arco-bg-1, text-arco-text-1, border-arco-border-2, bg-arco-primary-6, rounded-arco-medium).",
        });
        return;
      }
      if (LEGACY_CSS_VAR_RE.test(str)) {
        context.report({
          node,
          message:
            "Legacy RelayMux CSS variables are forbidden by docs/DESIGN.md. Reference native Arco variables (--color-*, --primary-*, --border-radius-*) directly.",
        });
        return;
      }
      if (ARCO_INTERNAL_SELECTOR_RE.test(str)) {
        context.report({
          node,
          message:
            "Do not target Arco internal .arco-* class selectors from app code. Use native Arco components, variants, and semantic tokens.",
        });
      }
    }

    return {
      Literal(node) {
        if (typeof node.value !== "string") return;
        inspect(node.value, node);
      },
      TemplateLiteral(node) {
        for (const item of extractStaticStrings(node)) {
          inspect(item.value, item.node);
        }
      },
    };
  },
};

const noRawThirdPartyPrimitives = {
  meta: {
    type: "problem",
    docs: {
      description:
        "Centralize Arco Design imports in src/components/ui/ (with a narrow React 19 provider-path exception) and forbid direct third-party UI primitive imports everywhere.",
    },
    schema: [],
  },
  create(context) {
    const filename = context.filename.replace(/\\/g, "/");
    const inUiDir = /(?:^|\/)src\/components\/ui\/[^/]+$/.test(filename);
    const isArcoProvider = /(?:^|\/)src\/components\/ui\/arco-provider\.tsx$/.test(filename);

    function checkSource(node, source) {
      if (typeof source !== "string") return;

      if (source === ARCO_PACKAGE || source.startsWith(`${ARCO_PACKAGE}/`)) {
        if (!inUiDir) {
          context.report({
            node,
            message: `Direct import of "${source}" is forbidden outside src/components/ui. Import wrapped components from "@/components/ui/*" instead.`,
          });
          return;
        }
        const allowedImports = isArcoProvider
          ? ARCO_PROVIDER_ALLOWED_IMPORTS
          : ARCO_UI_ALLOWED_IMPORTS;
        if (allowedImports.has(source)) return;
        if (source === ARCO_ADAPTER_PATH) {
          context.report({
            node,
            message: `"${ARCO_ADAPTER_PATH}" is a narrow React 19 adapter exception allowed only in src/components/ui/arco-provider.tsx.`,
          });
          return;
        }
        if (source.startsWith(`${ARCO_PACKAGE}/es/locale/`)) {
          context.report({
            node,
            message:
              "Arco locale imports belong in src/components/ui/arco-provider.tsx; configure locale through ArcoProvider.",
          });
          return;
        }
        context.report({
          node,
          message: `Deep import of "${source}" is forbidden. Import Arco components from "@arco-design/web-react" inside src/components/ui/* wrappers only.`,
        });
        return;
      }

      if (BANNED_UI_PACKAGES.some((re) => re.test(source))) {
        context.report({
          node,
          message: `Direct import of third-party UI primitive "${source}" is forbidden. Use wrapped components from src/components/ui/* instead.`,
        });
      }
    }

    return {
      ImportDeclaration(node) {
        checkSource(node.source, node.source && node.source.value);
      },
      ExportNamedDeclaration(node) {
        if (node.source) checkSource(node.source, node.source.value);
      },
      ExportAllDeclaration(node) {
        checkSource(node.source, node.source && node.source.value);
      },
      ImportExpression(node) {
        if (node.source && node.source.type === "Literal" && typeof node.source.value === "string") {
          checkSource(node.source, node.source.value);
        }
      },
    };
  },
};

export const relaymuxDesignPlugin = {
  meta: {
    name: "relaymux-design",
    version: "0.1.0",
  },
  rules: {
    "no-hardcoded-colors": noHardcodedColors,
    "no-banned-visuals": noBannedVisuals,
    "no-legacy-relaymux-tokens": noLegacyRelaymuxTokens,
    "no-raw-third-party-primitives": noRawThirdPartyPrimitives,
  },
};
