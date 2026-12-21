import { ChevronDown } from "lucide-react";
import { Accordion as RadixAccordion } from "radix-ui";
import type { ReactNode } from "react";

export interface AccordionItem {
  id: string;
  title: string;
  content: ReactNode;
}

export function Accordion({ items, type = "single", defaultOpenIds = [], className }: {
  items: AccordionItem[];
  type?: "single" | "multiple";
  defaultOpenIds?: string[];
  className?: string;
}) {
  if (items.length === 0) return null;
  const mode = type === "single"
    ? { type, defaultValue: defaultOpenIds[0], collapsible: true } as const
    : { type, defaultValue: defaultOpenIds } as const;
  return (
    <RadixAccordion.Root {...mode} className={className}>
      {items.map(({ id, title, content }) => (
        <RadixAccordion.Item value={id} key={id}>
          <RadixAccordion.Header>
            <RadixAccordion.Trigger className="group flex w-full cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-2.5 text-left font-semibold hover:bg-hover">
              {title}
              <ChevronDown aria-hidden="true" className="size-4 shrink-0 text-fg-2 transition-transform group-data-[state=open]:rotate-180" />
            </RadixAccordion.Trigger>
          </RadixAccordion.Header>
          <RadixAccordion.Content className="px-2 pb-3 pt-1 text-fg-2">{content}</RadixAccordion.Content>
        </RadixAccordion.Item>
      ))}
    </RadixAccordion.Root>
  );
}
