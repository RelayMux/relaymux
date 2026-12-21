import type { HTMLAttributes } from "react";
import { cn } from "@/lib/cn";

export type BadgeTone = "neutral" | "accent" | "healthy" | "warning" | "danger";
export type SignalTone = BadgeTone;

export interface BadgeProps extends HTMLAttributes<HTMLSpanElement> {
  tone?: BadgeTone | null;
}

const badges: Record<BadgeTone, string> = {
  neutral: "bg-selected text-fg-2",
  accent: "bg-primary-soft text-primary",
  healthy: "bg-positive-bg text-positive-fg",
  warning: "bg-warning-bg text-warning-fg",
  danger: "bg-negative-bg text-negative-fg",
};

const dots: Record<SignalTone, string> = {
  neutral: "bg-fg-3",
  accent: "bg-primary",
  healthy: "bg-positive",
  warning: "bg-warning",
  danger: "bg-negative",
};

export function Badge({ className, tone, ...props }: BadgeProps) {
  return <span {...props} className={cn("inline-flex max-w-full items-center gap-1 rounded-sm px-1.5 py-0.5 text-xs font-medium", badges[tone ?? "neutral"], className)} />;
}

export function StatusDot({ tone = "healthy", label, className }: {
  tone?: SignalTone;
  label?: string;
  className?: string;
}) {
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-xs text-fg-2", className)}>
      <span aria-hidden="true" className={cn("size-1.5 shrink-0 rounded-full", dots[tone])} />
      {label}
    </span>
  );
}
