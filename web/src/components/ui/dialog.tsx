import * as DialogPrimitive from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import type { ComponentProps, ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";

export const Dialog = DialogPrimitive.Root;
export const DialogTrigger = DialogPrimitive.Trigger;
export const DialogClose = DialogPrimitive.Close;
export const DialogTitle = DialogPrimitive.Title;
export const DialogDescription = DialogPrimitive.Description;

export function DialogOverlay({
  className,
  ...props
}: ComponentProps<typeof DialogPrimitive.Overlay>) {
  return (
    <DialogPrimitive.Overlay
      className={cn("rm-overlay fixed inset-0 z-40 bg-canvas/80 backdrop-blur-[1px]", className)}
      {...props}
    />
  );
}

export function DrawerContent({
  title,
  children,
  className,
}: {
  title: string;
  children: ReactNode;
  className?: string;
}) {
  const { t } = useI18n();
  return (
    <DialogPrimitive.Portal>
      <DialogOverlay />
      <DialogPrimitive.Content
        className={cn(
          "rm-drawer-left fixed inset-y-0 left-0 z-50 flex w-[260px] max-w-[85vw] flex-col border-r border-hairline bg-panel shadow-panel focus:outline-none",
          className,
        )}
      >
        <div className="flex h-12 items-center justify-between border-b border-hairline px-4">
          <DialogPrimitive.Title className="truncate text-[16px] font-semibold text-primary">
            {title}
          </DialogPrimitive.Title>
          <DialogPrimitive.Close
            aria-label={t("common.closeMenu")}
            className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-control border border-hairline text-secondary hover:bg-elevated hover:text-primary cursor-pointer"
          >
            <X className="h-4 w-4" />
          </DialogPrimitive.Close>
        </div>
        <div className="flex-1 overflow-y-auto">{children}</div>
      </DialogPrimitive.Content>
    </DialogPrimitive.Portal>
  );
}
