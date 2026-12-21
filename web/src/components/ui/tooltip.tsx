import { Tooltip as RadixTooltip } from "radix-ui";
import { Fragment, cloneElement, isValidElement, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { popupClass } from "./control-styles";

type TooltipSide = "top" | "right" | "bottom" | "left";
type Trigger = "hover" | "focus";

export function Tooltip({ children, content, position = "top", trigger = ["hover", "focus"] }: {
  children: ReactNode;
  content: ReactNode;
  position?: TooltipSide;
  trigger?: Trigger | Trigger[];
}) {
  const focusable = trigger.includes("focus");
  const element = isValidElement<{ tabIndex?: number }>(children) && children.type !== Fragment
    ? typeof children.type === "string" && !["a", "button", "input", "select", "textarea"].includes(children.type)
      ? cloneElement(children, { tabIndex: children.props.tabIndex ?? (focusable ? 0 : undefined) })
      : children
    : <span className="inline-block max-w-full" tabIndex={focusable ? 0 : undefined}>{children}</span>;
  return (
    <RadixTooltip.Provider delayDuration={350}>
      <RadixTooltip.Root>
        <RadixTooltip.Trigger asChild
          onPointerMove={(event) => { if (!trigger.includes("hover")) event.preventDefault(); }}
          onFocus={(event) => { if (!trigger.includes("focus")) event.preventDefault(); }}>
          {element}
        </RadixTooltip.Trigger>
        <RadixTooltip.Portal>
          <RadixTooltip.Content side={position} sideOffset={5} collisionPadding={12}
            className={cn(popupClass, "max-w-72 px-2.5 py-1.5 text-xs")}>
            {content}
          </RadixTooltip.Content>
        </RadixTooltip.Portal>
      </RadixTooltip.Root>
    </RadixTooltip.Provider>
  );
}
