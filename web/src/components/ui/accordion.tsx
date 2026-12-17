import { Collapse } from "@arco-design/web-react";
import type { ReactNode } from "react";

export interface AccordionItem {
  id: string;
  title: string;
  content: ReactNode;
}

export function Accordion({
  items,
  type = "single",
  defaultOpenIds = [],
  className,
}: {
  items: AccordionItem[];
  type?: "single" | "multiple";
  defaultOpenIds?: string[];
  className?: string;
}) {
  if (items.length === 0) return null;
  const activeIds = type === "single" ? defaultOpenIds.slice(0, 1) : defaultOpenIds;

  return (
    <Collapse
      accordion={type === "single"}
      defaultActiveKey={activeIds}
      lazyload={false}
      className={className}
    >
      {items.map((item) => (
        <Collapse.Item key={item.id} name={item.id} header={item.title}>
          {item.content}
        </Collapse.Item>
      ))}
    </Collapse>
  );
}
