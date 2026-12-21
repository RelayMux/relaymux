import { ThemeManager, type ITheme } from "@visactor/vchart";
import type { ThemeMode } from "@/lib/brand";
import { resolveChartToken } from "./chart-tones";
import palettes from "./openrouter-themes.json";

const modes = ["dark", "light"] as const;
const fontFamily = '"Plus Jakarta Sans Variable", "PingFang SC", "Microsoft YaHei", sans-serif';

function makeTheme(mode: ThemeMode, runtime: boolean): ITheme {
  const palette = palettes[mode];
  const token = (key: keyof typeof palette) => runtime ? resolveChartToken(key, mode) : palette[key];
  const axis = {
    label: { style: { fill: token("fg-2"), fontSize: 12 } },
    domainLine: { style: { stroke: token("border") } },
    tick: { visible: false },
  };
  return {
    type: mode,
    background: "transparent",
    fontFamily,
    colorScheme: {
      default: {
        dataScheme: [token("primary"), token("positive"), token("info"), token("warning"), token("negative")],
        palette: {
          primaryFontColor: token("fg"),
          secondaryFontColor: token("fg-2"),
          axisLabelFontColor: token("fg-2"),
          axisDomainColor: token("border"),
          axisGridColor: token("border"),
          popupBackgroundColor: token("card"),
        },
      },
    },
    component: {
      axisX: { ...axis, grid: { visible: false } },
      axisY: { ...axis, grid: { visible: true, style: { stroke: token("border"), lineDash: [3, 4] } } },
      tooltip: {
        panel: {
          backgroundColor: token("card"),
          border: { color: token("border-strong"), width: 1, radius: 8 },
          shadow: { x: 0, y: 8, blur: 24, spread: 0, color: token("shadow") },
        },
        titleLabel: { fontColor: token("fg") },
        keyLabel: { fontColor: token("fg-2") },
        valueLabel: { fontColor: token("fg") },
      },
    },
  };
}

export function ensureVChartTheme(mode: ThemeMode): string {
  for (const entry of modes) {
    const name = `openrouter-${entry}`;
    if (!ThemeManager.themeExist(name)) ThemeManager.registerTheme(name, makeTheme(entry, entry === mode));
  }
  const name = `openrouter-${mode}`;
  const theme = makeTheme(mode, true);
  const fingerprint = JSON.stringify(theme);
  if (fingerprints.get(name) !== fingerprint) {
    ThemeManager.registerTheme(name, theme);
    fingerprints.set(name, fingerprint);
  }
  return name;
}

const fingerprints = new Map<string, string>();
