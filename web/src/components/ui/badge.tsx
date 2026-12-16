import { cva, type VariantProps } from "class-variance-authority";
import type { HTMLAttributes } from "react";
import { cn } from "@/lib/cn";

const badgeVariants = cva(
  "inline-flex items-center gap-1.5 whitespace-nowrap rounded-control border px-1.5 py-0.5 text-[11px] font-medium leading-4",
  {
    variants: {
      tone: {
        neutral: "border-hairline bg-elevated text-secondary",
        accent: "border-accent-border bg-accent-subtle text-accent",
        healthy: "border-healthy-border bg-healthy-bg text-healthy",
        warning: "border-warning-border bg-warning-bg text-warning",
        danger: "border-danger-border bg-danger-bg text-danger",
      },
    },
    defaultVariants: {
      tone: "neutral",
    },
  },
);

export interface BadgeProps
  extends HTMLAttributes<HTMLSpanElement>,
    VariantProps<typeof badgeVariants> {}

export function Badge({ className, tone, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ tone }), className)} {...props} />;
}

export type SignalTone = "healthy" | "warning" | "danger" | "accent" | "neutral";

const DOT_TONES: Record<SignalTone, string> = {
  healthy: "bg-healthy",
  warning: "bg-warning",
  danger: "bg-danger",
  accent: "bg-accent",
  neutral: "bg-tertiary",
};

export function StatusDot({
  tone = "healthy",
  label,
  className,
}: {
  tone?: SignalTone;
  label?: string;
  className?: string;
}) {
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-[12px]", className)}>
      <span
        aria-hidden="true"
        className={cn("h-1.5 w-1.5 shrink-0 rounded-full", DOT_TONES[tone])}
      />
      {label ? <span>{label}</span> : null}
    </span>
  );
}
