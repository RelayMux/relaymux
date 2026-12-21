import type { HTMLAttributes } from "react";
import { cn } from "@/lib/cn";

export interface ProgressProps extends Omit<HTMLAttributes<HTMLDivElement>, "color"> {
  percent?: number;
  color?: string;
  size?: "small" | "default" | "large";
  showText?: boolean;
}

export function Progress({ percent = 0, color = "var(--primary)", size, showText = true,
  className, ...props }: ProgressProps) {
  const value = Math.min(100, Math.max(0, Number.isFinite(percent) ? percent : 0));
  return (
    <div role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={value}
      {...props} className={cn("flex items-center gap-2", className)}>
      <div aria-hidden="true"
        className={cn("min-w-0 flex-1 overflow-hidden rounded-full bg-selected",
          size === "small" ? "h-1" : size === "large" ? "h-3" : "h-2")}>
        <div className="h-full rounded-full" style={{ width: `${value}%`, backgroundColor: color }} />
      </div>
      {showText ? <span className="text-xs text-fg-2">{value}%</span> : null}
    </div>
  );
}
