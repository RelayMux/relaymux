import type { Locale } from "@/i18n";

export const adminEn = {
  breadcrumbRoot: "Control Plane",
  modelsRoutes: "Models & Routes",
  providersCosts: "Providers & Costs",
  marginAnalytics: "Margin Analytics",
  pluginsTasks: "Plugins & Tasks",
  guardrailsOps: "Guardrails & Ops",
  plansUsers: "Plans & Users",
  settingsBrand: "Settings & Brand",
  addModel: "Add Model",
  exportCsv: "Export CSV",
  testRouteProbe: "Test Route Probe",
  editRetailPricing: "Edit Retail Pricing",
  attachRoute: "Attach Provider Route",
  simulatePricing: "Price Simulator",
  signInTitle: "Operator Control Plane",
  signInSubtitle: "Sign in with an administrator account to manage routing and commerce",
} as const;

export type AdminMessageKey = keyof typeof adminEn;

export const adminZhCN: Record<AdminMessageKey, string> = {
  breadcrumbRoot: "控制平面",
  modelsRoutes: "模型与路由",
  providersCosts: "供应商与成本",
  marginAnalytics: "毛利经营大盘",
  pluginsTasks: "插件与异步任务",
  guardrailsOps: "安全审核与备份",
  plansUsers: "套餐与用户",
  settingsBrand: "配置与白标",
  addModel: "新建模型",
  exportCsv: "导出 CSV",
  testRouteProbe: "探测路由健康",
  editRetailPricing: "编辑零售价",
  attachRoute: "挂载供应商路由",
  simulatePricing: "毛利模拟器",
  signInTitle: "运营控制平面",
  signInSubtitle: "使用管理员账号登录以管理模型路由与商业配置",
};

export function adminText(locale: Locale, key: AdminMessageKey): string {
  return locale === "zh-CN" ? adminZhCN[key] : adminEn[key];
}
