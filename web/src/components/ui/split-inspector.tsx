import { Grid } from "@arco-design/web-react";
import type { ReactNode } from "react";
import { cn } from "@/lib/cn";

const { Row, Col } = Grid;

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
    <Row className={cn("min-h-[calc(100vh-48px)]", className)}>
      <Col
        xs={24}
        lg={7}
        xl={6}
        className="border-b border-arco-border-2 bg-arco-bg-2 lg:border-r lg:border-b-0"
      >
        <aside className="h-full">{listPane}</aside>
      </Col>
      <Col xs={24} lg={17} xl={18} className="flex min-w-0 flex-col bg-arco-fill-1">
        <section className="flex min-w-0 flex-1 flex-col">
          <div className="flex-1 p-5">{inspectorPane}</div>
          {footerPane ? (
            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-arco-border-2 bg-arco-bg-2 px-5 py-3">
              {footerPane}
            </div>
          ) : null}
        </section>
      </Col>
    </Row>
  );
}
