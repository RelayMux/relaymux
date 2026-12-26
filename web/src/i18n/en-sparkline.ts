export const sparklineEn = {
  "sparkline.lastHour": "Last 1h",
  "sparkline.hoursAgo": "{n}h ago",
  "sparkline.noSamples": "No samples",
  "sparkline.ariaDefault": "24-hour success rate sparkline",
} as const;

export type SparklineKey = keyof typeof sparklineEn;
