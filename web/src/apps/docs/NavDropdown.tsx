import { ChevronDown, type LucideIcon } from "lucide-react";
import { DropdownMenu } from "radix-ui";
import { useEffect, useRef, type ComponentProps, type ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface NavEntry {
  href: string;
  label: string;
  icon: LucideIcon;
  iconNode?: ReactNode;
  hint?: string;
  external?: boolean;
}

export function StorefrontLink({ onNavigate, href, target, ...props }: ComponentProps<"a"> & {
  href: string;
  onNavigate?: (path: string) => void;
}) {
  return (
    <a {...props} href={href} target={target} rel={target === "_blank" ? "noopener noreferrer" : props.rel}
      onClick={(event) => {
        props.onClick?.(event);
        if (event.defaultPrevented || !onNavigate || target || event.button !== 0 ||
            event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        onNavigate(href);
      }} />
  );
}

export function NavItemLabel({ item: { icon: Icon, iconNode, label, hint } }: { item: NavEntry }) {
  return (
    <>
      {iconNode ?? <Icon className="size-4 shrink-0 text-fg-3" aria-hidden="true" />}
      <span className="min-w-0 flex-1">{label}</span>
      {hint !== undefined ? <span className="shrink-0 text-xs text-fg-3 tabular-nums">{hint}</span> : null}
    </>
  );
}

export function NavDropdown({ label, groups, open, onOpenChange, onNavigate, active }: {
  label: string;
  groups: NavEntry[][];
  open: boolean;
  onOpenChange: (value: boolean) => void;
  onNavigate: (path: string) => void;
  active: boolean;
}) {
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const hovering = useRef(false);
  useEffect(() => () => clearTimeout(timer.current), []);

  function enter() {
    clearTimeout(timer.current);
    if (!open) {
      timer.current = setTimeout(() => {
        hovering.current = true;
        onOpenChange(true);
      }, 80);
    }
  }

  function leave() {
    clearTimeout(timer.current);
    if (open && hovering.current) {
      timer.current = setTimeout(() => onOpenChange(false), 140);
    }
  }

  return (
    <DropdownMenu.Root open={open} modal={false} onOpenChange={(value) => {
      clearTimeout(timer.current);
      hovering.current = false;
      onOpenChange(value);
    }}>
      <DropdownMenu.Trigger
        className={cn("group inline-flex h-9 shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-sm font-medium text-fg-2 hover:bg-hover hover:text-fg",
          (open || active) && "text-primary")}
        onPointerEnter={(event) => { if (event.pointerType === "mouse") enter(); }}
        onPointerLeave={(event) => { if (event.pointerType === "mouse") leave(); }}
      >
        {label}
        <ChevronDown className="size-3.5 motion-safe:transition-transform group-data-[state=open]:rotate-180" aria-hidden="true" />
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content align="start" sideOffset={5} collisionPadding={10} loop
          className="sf-menu-in z-40 max-h-(--radix-dropdown-menu-content-available-height) min-w-[248px] overflow-auto rounded-xl border border-border-strong bg-card p-1.5 text-fg shadow-floating"
          onPointerEnter={(event) => { if (event.pointerType === "mouse") clearTimeout(timer.current); }}
          onPointerLeave={(event) => { if (event.pointerType === "mouse") leave(); }}
          onKeyDown={() => {
            hovering.current = false;
            clearTimeout(timer.current);
          }}
          onEscapeKeyDown={() => { hovering.current = false; }}
          onCloseAutoFocus={(event) => { if (hovering.current) event.preventDefault(); }}
        >
          {groups.map((group) => group.length > 0 && (
            <DropdownMenu.Group key={group[0].href} className="not-first:mt-1 not-first:border-t not-first:border-border not-first:pt-1">
              {group.map((item) => (
                <DropdownMenu.Item key={item.href} asChild>
                  <StorefrontLink href={item.href} onNavigate={onNavigate} target={item.external ? "_blank" : undefined}
                    className="flex min-h-10 cursor-pointer items-center gap-2.5 rounded-lg px-3 text-sm outline-none data-highlighted:bg-hover data-highlighted:text-fg">
                    <NavItemLabel item={item} />
                  </StorefrontLink>
                </DropdownMenu.Item>
              ))}
            </DropdownMenu.Group>
          ))}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}
