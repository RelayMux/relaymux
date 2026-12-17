const HEX_COLOR_RE = /(?:^|[\s"'`(\[,:])#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b/;
const FUNC_COLOR_RE = /(?<![A-Za-z0-9])(?:rgba?|hsla?|oklch|oklab|lab|lch)\s*\(/i;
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

const BANNED_UI_PACKAGES = [
  /^@radix-ui\//,
  /^@headlessui\//,
  /^@mui\//,
  /^@chakra-ui\//,
  /^antd(?:\/|$)/,
];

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
        "Forbid hardcoded colors and raw Tailwind color scales; require Layer 2/3 semantic tokens from src/styles/tokens.css.",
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
            "Raw Tailwind colors are forbidden by docs/DESIGN.md. Use semantic token classes (e.g. bg-canvas, bg-panel, text-primary, border-hairline, bg-accent).",
        });
        return;
      }
      if (forceCheck && (HEX_COLOR_RE.test(str) || FUNC_COLOR_RE.test(str))) {
        context.report({
          node,
          message:
            "Hardcoded color values (#hex/rgb/hsl/oklch) are forbidden by docs/DESIGN.md. Use semantic tokens in src/styles/tokens.css.",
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
          message: "Inter and serif fonts are forbidden by docs/DESIGN.md. Use Geist and JetBrains Mono.",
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

const noRawThirdPartyPrimitives = {
  meta: {
    type: "problem",
    docs: {
      description:
        "Forbid direct third-party UI primitive imports in business views; wrap primitives in src/components/ui/.",
    },
    schema: [],
  },
  create(context) {
    return {
      ImportDeclaration(node) {
        const source = node.source && node.source.value;
        if (typeof source !== "string") return;
        if (BANNED_UI_PACKAGES.some((re) => re.test(source))) {
          context.report({
            node: node.source,
            message: `Direct import of third-party UI primitive "${source}" is forbidden in business pages. Import wrapped components from "@/components/ui/*" instead.`,
          });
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
    "no-raw-third-party-primitives": noRawThirdPartyPrimitives,
  },
};
