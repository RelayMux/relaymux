export const portalUsageEn = {
  "portalUsage.cacheRead": "Cache Read",
  "portalUsage.cacheWrite": "Cache Write",
  "portalUsage.timing": "TTFT / Duration",
  "portalUsage.ttft": "TTFT",
  "portalUsage.duration": "Total Duration",
  "portalUsage.outputTps": "Output Tok/s",
  "portalUsage.generationSpeed": "Generation Speed",
  "portalUsage.trendTitle": "Usage Trend",
  "portalUsage.trendSubtitle":
    "Requests, tokens, cache, latency and throughput across the active UTC window.",
  "portalUsage.trendLoadFailed": "Failed to load usage trend.",
  "portalUsage.bucketActive": "Logs limited to selected bucket",
  "portalUsage.bucketClear": "Reset to full range",
  "portalUsage.dateFromUtc": "Start Date (UTC)",
  "portalUsage.dateToUtc": "End Date (UTC)",
  "portalUsage.dateOnlyHint": "Date-only inputs cover whole UTC days (end date inclusive).",
  "portalUsage.calendarToggle": "Filter by calendar day",
} as const;

export type PortalUsageKey = keyof typeof portalUsageEn;
