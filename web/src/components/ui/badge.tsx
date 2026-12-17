import { Badge as ArcoBadge, Tag as ArcoTag } from "@arco-design/web-react";
import type { HTMLAttributes } from "react";

export type BadgeTone = "neutral" | "accent" | "healthy" | "warning" | "danger";

const TAG_COLOR: Record<BadgeTone, string | undefined> = {
  neutral: undefined,
  accent: "arcoblue",
  healthy: "green",
  warning: "orange",
  danger: "red",
};

export interface BadgeProps extends HTMLAttributes<HTMLSpanElement> {
  tone?: BadgeTone | null;
}

export function Badge({ className, tone, ...props }: BadgeProps) {
  return (
    <ArcoTag
      color={TAG_COLOR[tone ?? "neutral"]}
      className={className}
      {...props}
    />
  );
}

export type SignalTone = "healthy" | "warning" | "danger" | "accent" | "neutral";

const DOT_STATUS: Record<
  SignalTone,
  "success" | "warning" | "error" | "processing" | "default"
> = {
  healthy: "success",
  warning: "warning",
  danger: "error",
  accent: "processing",
  neutral: "default",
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
    <ArcoBadge
      status={DOT_STATUS[tone]}
      text={label}
      className={className}
    />
  );
}
