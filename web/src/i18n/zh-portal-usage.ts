import type { PortalUsageKey } from "./en-portal-usage";

export const portalUsageZh: Record<PortalUsageKey, string> = {
  "portalUsage.cacheRead": "缓存读取",
  "portalUsage.cacheWrite": "缓存写入",
  "portalUsage.timing": "首字 / 总耗时",
  "portalUsage.ttft": "首字耗时",
  "portalUsage.duration": "总耗时",
  "portalUsage.outputTps": "输出 Tok/s",
  "portalUsage.generationSpeed": "生成速度",
  "portalUsage.trendTitle": "用量趋势",
  "portalUsage.trendSubtitle": "当前 UTC 时间窗口内的请求、Token、缓存、延迟与吞吐趋势。",
  "portalUsage.trendLoadFailed": "用量趋势加载失败。",
  "portalUsage.bucketActive": "日志已限定为所选时间桶",
  "portalUsage.bucketClear": "恢复完整范围",
  "portalUsage.dateFromUtc": "开始日期（UTC）",
  "portalUsage.dateToUtc": "结束日期（UTC）",
  "portalUsage.dateOnlyHint": "仅日期按 UTC 整日计算（结束日期包含当天）。",
  "portalUsage.calendarToggle": "按自然日筛选",
};
