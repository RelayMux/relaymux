const CHANNEL_WEIGHTS = [0.2126, 0.7152, 0.0722];
const INK = "#03080A";
const CLOUD = "#FCFCFE";

export function sanitizeHexColor(value: unknown, fallback: string): string {
  const hex = typeof value === "string" ? value.trim() : "";
  return /^#[0-9a-f]{6}$/i.test(hex) ? hex.toUpperCase() : fallback;
}

function relativeLuminance(hex: string): number {
  return CHANNEL_WEIGHTS.reduce((total, weight, index) => {
    const channel = Number.parseInt(hex.slice(1 + index * 2, 3 + index * 2), 16) / 255;
    const linear = channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
    return total + weight * linear;
  }, 0);
}

/** Compare WCAG contrast ratios for the two palette foregrounds. */
export function contrastForeground(hex: string): string {
  const luminance = relativeLuminance(hex) + 0.05;
  return luminance / (relativeLuminance(INK) + 0.05) >=
    (relativeLuminance(CLOUD) + 0.05) / luminance ? INK : CLOUD;
}
