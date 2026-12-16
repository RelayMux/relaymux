import type { Locale } from "@/i18n";

export const adminEn = {
  breadcrumbRoot: "Control Plane",
  modelsRoutes: "Models & Routes",
  providersCosts: "Providers & Costs",
  marginAnalytics: "Margin Analytics",
  plansUsers: "Plans & Users",
  plugins: "Plugins",
  whiteLabelBrand: "White-Label Brand",
  addModel: "Add Model",
  exportCsv: "Export CSV",
  testRouteProbe: "Test Route Probe",
  editRetailPricing: "Edit Retail Pricing",
  attachRoute: "Attach Provider Route",
} as const;

export type AdminMessageKey = keyof typeof adminEn;

export const adminZhCN: Record<AdminMessageKey, string> = {
  breadcrumbRoot: "控制平面",
  modelsRoutes: "模型与路由",
  providersCosts: "供应商与成本",
  marginAnalytics: "毛利经营大盘",
  plansUsers: "套餐与用户",
  plugins: "插件市场",
  whiteLabelBrand: "白标品牌设置",
  addModel: "新建模型",
  exportCsv: "导出 CSV",
  testRouteProbe: "探测路由健康",
  editRetailPricing: "编辑零售价",
  attachRoute: "挂载供应商路由",
};

export function adminText(locale: Locale, key: AdminMessageKey): string {
  return locale === "zh-CN" ? adminZhCN[key] : adminEn[key];
}
