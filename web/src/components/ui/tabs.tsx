import { Tabs as RadixTabs } from "radix-ui";
import type { ComponentProps } from "react";
import { cn } from "@/lib/cn";

export type TabsProps = ComponentProps<typeof RadixTabs.Root>;
export type TabsListProps = ComponentProps<typeof RadixTabs.List>;
export type TabsTriggerProps = ComponentProps<typeof RadixTabs.Trigger> & {
  count?: number;
  "data-testid"?: string;
};
export type TabsContentProps = ComponentProps<typeof RadixTabs.Content> & {
  "data-testid"?: string;
};

export function Tabs({ className, ...props }: TabsProps) {
  return <RadixTabs.Root {...props} className={cn("min-w-0", className)} />;
}

export function TabsList({ className, ...props }: TabsListProps) {
  return <RadixTabs.List {...props} className={cn("flex min-w-0 gap-1 overflow-x-auto border-b border-border", className)} />;
}

export function TabsTrigger({ className, children, count, ...props }: TabsTriggerProps) {
  return (
    <RadixTabs.Trigger {...props} className={cn(
      "inline-flex shrink-0 cursor-pointer items-center gap-1.5 border-b-2 border-transparent px-3 py-2 text-sm font-semibold whitespace-nowrap text-fg-2 transition-colors duration-(--duration-micro) hover:bg-hover hover:text-fg focus-visible:outline-offset-[-2px] disabled:opacity-50 data-[state=active]:border-primary data-[state=active]:text-fg",
      className,
    )}>
      {children}
      {count !== undefined ? <span className="rounded-sm bg-selected px-1.5 text-xs text-fg-2">{count}</span> : null}
    </RadixTabs.Trigger>
  );
}

export function TabsContent({ className, ...props }: TabsContentProps) {
  return <RadixTabs.Content {...props} className={cn("min-w-0", className)} />;
}
