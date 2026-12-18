import { Card, Typography } from "@arco-design/web-react";
import type { CSSProperties, HTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

const SURFACE_STYLE: Record<
  NonNullable<PanelProps["surface"]>,
  CSSProperties | undefined
> = {
  panel: undefined,
  elevated: { backgroundColor: "var(--color-bg-3)" },
  canvas: { backgroundColor: "var(--color-fill-1)" },
};

export interface PanelProps extends HTMLAttributes<HTMLDivElement> {
  surface?: "panel" | "elevated" | "canvas";
  /**
   * Arco Card content padding. Defaults to "none" (edge-to-edge) so composed
   * PanelHeader + padded sections render correctly; use "default" for stock padding.
   */
  bodyPadding?: "default" | "none";
  bodyStyle?: CSSProperties;
}

export function Panel({
  surface = "panel",
  bodyPadding = "none",
  bodyStyle,
  style,
  className,
  children,
  ...props
}: PanelProps) {
  return (
    <Card
      {...props}
      bordered={surface === "canvas" ? false : true}
      style={{ ...SURFACE_STYLE[surface], ...style }}
      className={cn(
        "rounded-arco-large",
        surface === "canvas" ? "border-0" : "border-arco-border-1",
        className,
      )}
      bodyStyle={bodyPadding === "none" ? { ...bodyStyle, padding: 0 } : bodyStyle}
    >
      {children}
    </Card>
  );
}

export function PanelHeader({
  title,
  subtitle,
  action,
  divider = false,
  className,
}: {
  title: ReactNode;
  subtitle?: ReactNode;
  action?: ReactNode;
  divider?: boolean;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-start justify-between gap-2 px-5 pt-4",
        divider ? "border-b border-arco-border-1 pb-3.5" : "pb-1",
        className,
      )}
    >
      <div className="min-w-0">
        {typeof title === "string" ? (
          <Typography.Title
            heading={6}
            aria-level={2}
            style={{ margin: 0 }}
            className="text-[15px] leading-[1.45] font-medium text-arco-text-1"
          >
            {title}
          </Typography.Title>
        ) : (
          <div
            className="text-[15px] leading-[1.45] font-medium text-arco-text-1"
            style={{ margin: 0 }}
          >
            {title}
          </div>
        )}
        {subtitle ? (
          <Typography.Text type="secondary" className="mt-0.5 block text-[12px]">
            {subtitle}
          </Typography.Text>
        ) : null}
      </div>
      {action ? (
        <div className="flex shrink-0 items-center gap-2">{action}</div>
      ) : null}
    </div>
  );
}
