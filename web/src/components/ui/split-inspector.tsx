import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

export function SplitInspector({
  listPane,
  inspectorPane,
  footerPane,
  className,
}: {
  listPane: ReactNode;
  inspectorPane: ReactNode;
  footerPane?: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "grid min-h-[calc(100vh-48px)] grid-cols-1 lg:grid-cols-[296px_minmax(0,1fr)]",
        className,
      )}
    >
      <aside className="border-b border-hairline bg-panel lg:border-r lg:border-b-0">
        {listPane}
      </aside>
      <section className="flex min-w-0 flex-col bg-canvas">
        <div className="flex-1 p-5">{inspectorPane}</div>
        {footerPane ? (
          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-hairline bg-panel px-5 py-3">
            {footerPane}
          </div>
        ) : null}
      </section>
    </div>
  );
}
