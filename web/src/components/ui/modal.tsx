import { Dialog } from "radix-ui";
import type { ReactNode } from "react";
import { useI18n } from "@/i18n";
import { DialogBackdrop, DialogHeading } from "./dialog-parts";
import { parseMaxWidthPx, useDialogFocus } from "./overlay-a11y";

export function Modal({ open, onOpenChange, title, description, children, footer, maxWidthClass = "max-w-[480px]" }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  children: ReactNode;
  footer?: ReactNode;
  maxWidthClass?: string;
}) {
  const { t } = useI18n();
  const focus = useDialogFocus();
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <DialogBackdrop />
        <Dialog.Content {...focus} {...(!description ? { "aria-describedby": undefined } : {})}
          style={{ width: `min(${parseMaxWidthPx(maxWidthClass, 480)}px, calc(100vw - 2rem))` }}
          className="rm-dialog fixed left-1/2 top-1/2 z-[1001] flex max-h-[calc(100dvh-2rem)] -translate-x-1/2 -translate-y-1/2 flex-col rounded-xl border border-border bg-card text-fg shadow-floating">
          <DialogHeading title={title} description={description} closeLabel={t("common.closeDialog")} />
          <div className="min-h-0 overflow-auto px-5 py-4">{children}</div>
          {footer ? <footer className="flex shrink-0 flex-wrap justify-end gap-2 border-t border-border px-5 py-3">{footer}</footer> : null}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
