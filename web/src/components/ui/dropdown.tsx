import { DropdownMenu } from "radix-ui";
import type { ComponentProps, ReactElement } from "react";
import { cn } from "@/lib/cn";
import { popupClass, popupItemClass } from "./control-styles";

export function Dropdown({ trigger, children, align = "start", ...props }:
  ComponentProps<typeof DropdownMenu.Root> & {
    trigger: ReactElement;
    align?: ComponentProps<typeof DropdownMenu.Content>["align"];
  }) {
  return (
    <DropdownMenu.Root {...props}>
      <DropdownMenu.Trigger asChild>{trigger}</DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content align={align} sideOffset={4} collisionPadding={12}
          className={cn(popupClass, "max-h-(--radix-dropdown-menu-content-available-height) min-w-36 overflow-auto p-1")}>
          {children}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

export function DropdownItem({ className, ...props }: ComponentProps<typeof DropdownMenu.Item>) {
  return <DropdownMenu.Item {...props} className={cn(popupItemClass, className)} />;
}
