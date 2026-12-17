import { Empty, Skeleton, Typography } from "@arco-design/web-react";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";
import "./states.css";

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
    <Empty
      className={cn("w-full", className)}
      description={
        <div className="flex flex-col items-center gap-2 text-center">
          <Typography.Title heading={6} style={{ margin: 0 }}>
            {title}
          </Typography.Title>
          <Typography.Text type="secondary" className="max-w-sm">
            {description}
          </Typography.Text>
          {action ? <div className="mt-2">{action}</div> : null}
        </div>
      }
    />
  );
}

export function SkeletonBar({ className }: { className?: string }) {
  return (
    <div aria-hidden="true" className={cn("h-4 w-full overflow-hidden", className)}>
      <Skeleton
        animation
        loading
        text={{ rows: 1, width: "100%" }}
        className="shared-skeleton-bar h-full w-full"
      />
    </div>
  );
}
