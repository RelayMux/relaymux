import { useEffect, useLayoutEffect, useRef } from "react";

interface EscapeEntry {
  id: symbol;
  escape: () => void;
}

const escapeStack: EscapeEntry[] = [];
let inertDepth = 0;
let inertRoot: HTMLElement | null = null;
let savedInert = false;
let savedAriaHidden: string | null = null;
let escapeListenerAttached = false;

function handleEscape(event: KeyboardEvent): void {
  if (event.key !== "Escape" || event.defaultPrevented) return;
  const top = escapeStack[escapeStack.length - 1];
  if (!top) return;
  event.preventDefault();
  top.escape();
}

function attachEscapeListener(): void {
  if (escapeListenerAttached || typeof document === "undefined") return;
  document.addEventListener("keydown", handleEscape);
  escapeListenerAttached = true;
}

function detachEscapeListener(): void {
  if (!escapeListenerAttached || typeof document === "undefined") return;
  document.removeEventListener("keydown", handleEscape);
  escapeListenerAttached = false;
}

function acquireBackgroundInert(): void {
  if (typeof document === "undefined") return;
  const root = document.getElementById("root");
  if (!root) return;
  if (inertDepth === 0) {
    inertRoot = root;
    savedInert = root.hasAttribute("inert");
    savedAriaHidden = root.getAttribute("aria-hidden");
    root.setAttribute("aria-hidden", "true");
    root.setAttribute("inert", "");
  }
  inertDepth += 1;
}

function releaseBackgroundInert(): void {
  if (inertDepth === 0) return;
  inertDepth -= 1;
  if (inertDepth > 0 || !inertRoot) return;
  if (savedAriaHidden === null) inertRoot.removeAttribute("aria-hidden");
  else inertRoot.setAttribute("aria-hidden", savedAriaHidden);
  if (!savedInert) inertRoot.removeAttribute("inert");
  inertRoot = null;
  savedInert = false;
  savedAriaHidden = null;
}

/**
 * Shared overlay behavior: traps Escape for the topmost overlay, makes the
 * background app root inert/hidden from assistive tech, and restores focus to
 * the element that opened the overlay after it closes.
 */
export function useOverlayA11y(open: boolean, onEscape: () => void): void {
  const previousFocusRef = useRef<HTMLElement | null>(null);
  const wasOpenRef = useRef(false);
  const restoreTokenRef = useRef<{ cancelled: boolean } | null>(null);
  const escapeRef = useRef(onEscape);
  escapeRef.current = onEscape;

  useLayoutEffect(() => {
    if (open && !wasOpenRef.current && typeof document !== "undefined") {
      const active = document.activeElement;
      previousFocusRef.current =
        active instanceof HTMLElement && active !== document.body ? active : null;
    }
    wasOpenRef.current = open;
  }, [open]);

  useEffect(() => {
    if (!open) return;
    if (restoreTokenRef.current) restoreTokenRef.current.cancelled = true;
    const restoreToken = { cancelled: false };
    restoreTokenRef.current = restoreToken;
    const entry: EscapeEntry = {
      id: Symbol("overlay"),
      escape: () => escapeRef.current(),
    };
    escapeStack.push(entry);
    attachEscapeListener();
    acquireBackgroundInert();
    return () => {
      const index = escapeStack.indexOf(entry);
      if (index >= 0) escapeStack.splice(index, 1);
      if (escapeStack.length === 0) detachEscapeListener();
      releaseBackgroundInert();
      const target = previousFocusRef.current;
      window.setTimeout(() => {
        if (restoreToken.cancelled) return;
        if (target && target.isConnected) target.focus({ preventScroll: true });
      }, 0);
    };
  }, [open]);
}

export function parseMaxWidthPx(value: string | undefined, fallback: number): number {
  const match = value ? /\bmax-w-\[(\d+(?:\.\d+)?)px\]/.exec(value) : null;
  return match ? Number(match[1]) : fallback;
}
