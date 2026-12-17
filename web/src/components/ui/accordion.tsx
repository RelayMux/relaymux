import { ChevronDown } from "lucide-react";
import { useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { cn } from "@/lib/cn";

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
  const [openIds, setOpenIds] = useState<string[]>(() =>
    type === "single" ? defaultOpenIds.slice(0, 1) : defaultOpenIds,
  );
  const triggerRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const uid = useId().replace(/[^a-zA-Z0-9_-]/g, "");

  function toggle(id: string) {
    setOpenIds((prev) => {
      const isOpen = prev.includes(id);
      if (type === "multiple") {
        return isOpen ? prev.filter((item) => item !== id) : [...prev, id];
      }
      return isOpen ? [] : [id];
    });
  }

  function handleKeyDown(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    let nextIndex = -1;
    if (event.key === "ArrowDown") nextIndex = (index + 1) % items.length;
    else if (event.key === "ArrowUp") nextIndex = (index - 1 + items.length) % items.length;
    else if (event.key === "Home") nextIndex = 0;
    else if (event.key === "End") nextIndex = items.length - 1;
    if (nextIndex >= 0) {
      event.preventDefault();
      triggerRefs.current[nextIndex]?.focus();
    }
  }

  if (items.length === 0) return null;

  return (
    <div
      className={cn(
        "divide-y divide-hairline overflow-hidden rounded-panel border border-hairline bg-panel shadow-panel",
        className,
      )}
    >
      {items.map((item, index) => {
        const open = openIds.includes(item.id);
        const triggerId = `accordion-${uid}-trigger-${index}`;
        const panelId = `accordion-${uid}-panel-${index}`;
        return (
          <div key={item.id}>
            <h3 className="m-0">
              <button
                ref={(node) => {
                  triggerRefs.current[index] = node;
                }}
                id={triggerId}
                type="button"
                aria-expanded={open}
                aria-controls={panelId}
                onClick={() => toggle(item.id)}
                onKeyDown={(event) => handleKeyDown(event, index)}
                className="flex w-full items-center justify-between gap-3 px-5 py-3.5 text-left text-[14px] font-medium text-primary transition-colors hover:bg-elevated focus-visible:border-accent focus-visible:outline-none cursor-pointer"
              >
                <span>{item.title}</span>
                <ChevronDown
                  className={cn(
                    "h-4 w-4 shrink-0 text-tertiary transition-transform duration-200",
                    open ? "rotate-180" : "rotate-0",
                  )}
                />
              </button>
            </h3>
            <div
              id={panelId}
              role="region"
              aria-labelledby={triggerId}
              data-state={open ? "open" : "closed"}
              inert={!open}
              className="rm-accordion-body"
            >
              <div>
                <div className="px-5 pt-1 pb-4 text-[14px] text-secondary">{item.content}</div>
              </div>
            </div>
          </div>
        );
      })}
    </div>
  );
}
