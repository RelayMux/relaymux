import { X } from "lucide-react";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";

export type ToastTone = "neutral" | "healthy" | "warning" | "danger";

export interface ToastInput {
  title: string;
  description?: string;
  tone?: ToastTone;
}

interface ToastItem extends ToastInput {
  id: number;
  closing?: boolean;
}

interface ToastContextValue {
  pushToast: (toast: ToastInput) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

const TONE_CLASSES: Record<ToastTone, string> = {
  neutral: "border-hairline",
  healthy: "border-healthy-border",
  warning: "border-warning-border",
  danger: "border-danger-border",
};

const DOT_CLASSES: Record<ToastTone, string> = {
  neutral: "bg-tertiary",
  healthy: "bg-healthy",
  warning: "bg-warning",
  danger: "bg-danger",
};

export function ToastProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const seq = useRef(0);
  const closingTimers = useRef<Map<number, number>>(new Map());

  useEffect(() => {
    const timers = closingTimers.current;
    return () => {
      for (const timer of timers.values()) window.clearTimeout(timer);
      timers.clear();
    };
  }, []);

  const dismiss = useCallback((id: number) => {
    setToasts((prev) =>
      prev.map((item) => (item.id === id && !item.closing ? { ...item, closing: true } : item)),
    );
    if (closingTimers.current.has(id)) return;
    const timer = window.setTimeout(() => {
      closingTimers.current.delete(id);
      setToasts((prev) => prev.filter((item) => item.id !== id));
    }, 190);
    closingTimers.current.set(id, timer);
  }, []);

  const pushToast = useCallback(
    (toast: ToastInput) => {
      const id = ++seq.current;
      setToasts((prev) => [...prev, { id, tone: "neutral", ...toast }]);
      window.setTimeout(() => dismiss(id), 4000);
    },
    [dismiss],
  );

  const value = useMemo(() => ({ pushToast }), [pushToast]);

  return (
    <ToastContext.Provider value={value}>
      {children}
      <div
        aria-live="polite"
        className="pointer-events-none fixed right-4 bottom-4 z-[60] flex w-[calc(100vw-2rem)] max-w-[360px] flex-col gap-2"
      >
        {toasts.map((toast) => {
          const tone = toast.tone ?? "neutral";
          const closing = toast.closing === true;
          return (
            <div
              key={toast.id}
              role="status"
              data-testid="toast-item"
              className={cn(
                "pointer-events-auto flex items-start gap-2.5 rounded-panel border bg-panel p-5 shadow-panel",
                closing ? "rm-toast-exit pointer-events-none" : "rm-toast-enter",
                TONE_CLASSES[tone],
              )}
            >
              <span
                aria-hidden="true"
                className={cn("mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full", DOT_CLASSES[tone])}
              />
              <div className="min-w-0 flex-1">
                <div className="text-[16px] font-semibold text-primary">{toast.title}</div>
                {toast.description ? (
                  <div className="mt-0.5 text-[13px] text-secondary">{toast.description}</div>
                ) : null}
              </div>
              <button
                type="button"
                onClick={() => dismiss(toast.id)}
                aria-label={t("common.dismissNotification")}
                className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-control text-tertiary transition-colors hover:bg-elevated hover:text-primary cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
          );
        })}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    throw new Error("useToast must be used within ToastProvider");
  }
  return ctx;
}
