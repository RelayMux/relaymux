import { PageHeader as ArcoPageHeader } from "@arco-design/web-react";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";
import "./pro-layout.css";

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
  const renderedTitle =
    typeof title === "string" && title.length > 0 ? (
      <h1 className="shared-page-header-h1">{title}</h1>
    ) : (
      title
    );

  return (
    <ArcoPageHeader
      className={cn("shared-page-header", className)}
      title={renderedTitle}
      subTitle={subtitle}
      extra={actions}
      backIcon={false}
    />
  );
}
