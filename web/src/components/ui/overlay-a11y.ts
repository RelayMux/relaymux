import { useRef } from "react";

export function useDialogFocus() {
  const opener = useRef<HTMLElement | null>(null);
  return {
    onOpenAutoFocus: () => {
      const active = document.activeElement;
      opener.current = active instanceof HTMLElement && active !== document.body ? active : null;
    },
    onCloseAutoFocus: (event: Event) => {
      event.preventDefault();
      const target = opener.current;
      if (target?.isConnected) target.focus({ preventScroll: true });
    },
  };
}

export function parseMaxWidthPx(value: string | undefined, fallback: number): number {
  const match = value?.match(/\bmax-w-\[(\d+(?:\.\d+)?)px\]/);
  return match ? Number(match[1]) : fallback;
}
