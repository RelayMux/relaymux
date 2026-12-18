import { Typography } from "@arco-design/web-react";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface PageHeaderProps {
  title: ReactNode;
  subtitle?: ReactNode;
  actions?: ReactNode;
  className?: string;
}

export function PageHeader({
  title,
  subtitle,
  actions,
  className,
}: PageHeaderProps) {
  return (
    <header
      className={cn(
        "flex flex-wrap items-start justify-between gap-3",
        className,
      )}
    >
      <div className="min-w-0 flex-1">
        {typeof title === "string" && title.length > 0 ? (
          <Typography.Title
            heading={5}
            aria-level={1}
            style={{ margin: 0 }}
            className="text-[18px] leading-[1.4] font-medium text-arco-text-1"
          >
            {title}
          </Typography.Title>
        ) : (
          title
        )}
        {subtitle ? (
          <Typography.Text
            type="secondary"
            className="mt-1 block text-[13px] leading-[1.5]"
          >
            {subtitle}
          </Typography.Text>
        ) : null}
      </div>
      {actions ? (
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {actions}
        </div>
      ) : null}
    </header>
  );
}
