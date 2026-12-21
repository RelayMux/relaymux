import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export function EmptyState({ title, description, action, className }: {
  title: string; description?: string; action?: ReactNode; className?: string;
}) {
  return (
    <div className={cn("flex w-full flex-col items-center gap-2 px-4 py-8 text-center", className)}>
      <h2 className="text-base font-semibold">{title}</h2>
      {description ? <p className="max-w-sm text-fg-2">{description}</p> : null}
      {action ? <div className="mt-2">{action}</div> : null}
    </div>
  );
}

export function SkeletonBar({ className }: { className?: string }) {
  return <div aria-hidden="true" className={cn("h-4 w-full animate-pulse rounded-sm bg-selected", className)} />;
}
