import "@arco-design/web-react/es/_util/react-19-adapter";
import { ConfigProvider } from "@arco-design/web-react";
import enUS from "@arco-design/web-react/es/locale/en-US";
import zhCN from "@arco-design/web-react/es/locale/zh-CN";
import { useLayoutEffect, useMemo, type ReactNode } from "react";
import { useI18n, type Locale } from "@/i18n";
import { getRuntimeBrand, type ThemeMode } from "@/lib/brand";
import { useTheme } from "@/lib/theme";
import "./controls.css";

const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/;
const ARCO_LOCALES: Record<Locale, typeof enUS> = {
  en: enUS,
  "zh-CN": zhCN,
};

function resolvePrimaryAccent(theme: ThemeMode): string | null {
  const brand = getRuntimeBrand();
  if (brand.host.toLowerCase() === "default") return null;
  const brandAccent = theme === "dark" ? brand.accentDark : brand.accentLight;
  return HEX_COLOR_RE.test(brandAccent) ? brandAccent : null;
}

function hexToArcoChannels(hex: string): string {
  const value = hex.slice(1);
  const r = Number.parseInt(value.slice(0, 2), 16);
  const g = Number.parseInt(value.slice(2, 4), 16);
  const b = Number.parseInt(value.slice(4, 6), 16);
  return `${r}, ${g}, ${b}`;
}

export function ArcoProvider({ children }: { children: ReactNode }) {
  const { locale } = useI18n();
  const { theme } = useTheme();
  const primary = useMemo(() => resolvePrimaryAccent(theme), [theme]);
  const arcoTheme = useMemo(
    () => (primary ? { primaryColor: primary } : undefined),
    [primary],
  );

  useLayoutEffect(() => {
    const body = document.body;
    if (theme === "dark") {
      body.setAttribute("arco-theme", "dark");
    } else {
      body.removeAttribute("arco-theme");
    }
    if (primary) {
      // Paint the custom primary before ConfigProvider completes the hover/active ramp.
      body.style.setProperty("--arcoblue-6", hexToArcoChannels(primary));
    } else {
      body.style.removeProperty("--arcoblue-5");
      body.style.removeProperty("--arcoblue-6");
      body.style.removeProperty("--arcoblue-7");
      document.getElementById("brand-tokens")?.remove();
    }
  }, [primary, theme]);

  return (
    <ConfigProvider locale={ARCO_LOCALES[locale]} theme={arcoTheme}>
      {children}
    </ConfigProvider>
  );
}
