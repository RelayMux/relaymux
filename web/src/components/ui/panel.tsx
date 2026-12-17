import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface PanelProps extends HTMLAttributes<HTMLDivElement> {
  surface?: "panel" | "elevated" | "canvas";
}

const SURFACE_MAP = {
  panel: "bg-panel",
  elevated: "bg-elevated",
  canvas: "bg-canvas",
};

export function Panel({
  surface = "panel",
  className,
  ...props
}: PanelProps) {
  return (
    <div
      className={cn(
        "rounded-panel border border-hairline shadow-panel",
        SURFACE_MAP[surface],
        className,
      )}
      {...props}
    />
  );
}

export function PanelHeader({
  title,
  subtitle,
  action,
  className,
}: {
  title: ReactNode;
  subtitle?: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center justify-between gap-2 border-b border-hairline px-5 py-4",
        className,
      )}
    >
      <div className="min-w-0">
        <div className="text-[16px] font-semibold tracking-[-0.01em] text-primary">
          {title}
        </div>
        {subtitle ? (
          <div className="mt-0.5 text-[13px] text-secondary">{subtitle}</div>
        ) : null}
      </div>
      {action ? <div className="flex shrink-0 items-center gap-2">{action}</div> : null}
    </div>
  );
}
