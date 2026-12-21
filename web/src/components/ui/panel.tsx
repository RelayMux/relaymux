import type { CSSProperties, HTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface PanelProps extends HTMLAttributes<HTMLDivElement> {
  surface?: "panel" | "elevated" | "canvas";
  bodyPadding?: "default" | "none";
  bodyStyle?: CSSProperties;
}

const surfaceClasses = {
  panel: "border border-border bg-card",
  elevated: "border border-border bg-surface",
  canvas: "bg-bg",
};

export function Panel({
  surface = "panel", bodyPadding = "none", bodyStyle, className, children, ...props
}: PanelProps) {
  return (
    <div {...props} className={cn("min-w-0 rounded-xl", surfaceClasses[surface], className)}>
      <div className={bodyPadding === "default" ? "p-4" : "p-0"} style={bodyStyle}>{children}</div>
    </div>
  );
}

export function PanelHeader({ title, subtitle, action, divider = false, className }: {
  title: ReactNode; subtitle?: ReactNode; action?: ReactNode; divider?: boolean; className?: string;
}) {
  return (
    <header className={cn("flex flex-wrap items-start justify-between gap-2 px-5 pt-4",
      divider ? "border-b border-border pb-3.5" : "pb-1", className)}>
      <div className="min-w-0">
        {typeof title === "string" ? <h2 className="text-base font-semibold">{title}</h2>
          : <div className="text-base font-semibold">{title}</div>}
        {subtitle ? <div className="mt-0.5 text-xs text-fg-2">{subtitle}</div> : null}
      </div>
      {action ? <div className="flex shrink-0 items-center gap-2">{action}</div> : null}
    </header>
  );
}
