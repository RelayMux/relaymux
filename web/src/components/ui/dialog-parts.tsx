import { X } from "lucide-react";
import { Dialog } from "radix-ui";
import { Button } from "./button";
import "./overlays.css";

export function DialogBackdrop() {
  return <Dialog.Overlay className="rm-dialog-backdrop fixed inset-0 z-[1000] bg-black/55 backdrop-blur-[2px]" />;
}

export function DialogHeading({ title, description, closeLabel }: {
  title: string; description?: string; closeLabel: string;
}) {
  return (
    <header className="flex shrink-0 items-start gap-3 border-b border-border px-5 py-4">
      <div className="min-w-0 flex-1">
        <Dialog.Title className="text-xl font-bold tracking-(--tracking-display)">{title}</Dialog.Title>
        {description ? <Dialog.Description className="mt-1 text-sm text-fg-2">{description}</Dialog.Description> : null}
      </div>
      <Dialog.Close asChild>
        <Button variant="ghost" size="icon" aria-label={closeLabel}>
          <X aria-hidden="true" className="size-4" />
        </Button>
      </Dialog.Close>
    </header>
  );
}
