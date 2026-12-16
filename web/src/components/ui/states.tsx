import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export function EmptyState({
  title,
  description,
  action,
  className,
}: {
  title: string;
  description: string;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-col items-center justify-center rounded-panel border border-hairline bg-panel px-6 py-10 text-center",
        className,
      )}
    >
      <h3 className="text-[14px] font-medium text-primary">{title}</h3>
      <p className="mt-1 max-w-sm text-[13px] text-secondary">{description}</p>
      {action ? <div className="mt-4">{action}</div> : null}
    </div>
  );
}

export function SkeletonBar({ className }: { className?: string }) {
  return (
    <div
      aria-hidden="true"
      className={cn("h-4 animate-pulse rounded-control bg-elevated", className)}
    />
  );
}
