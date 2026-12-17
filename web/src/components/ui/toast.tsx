import { X } from "lucide-react";
import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { cn } from "@/lib/cn";

export type ToastTone = "neutral" | "healthy" | "warning" | "danger";

export interface ToastInput {
  title: string;
  description?: string;
  tone?: ToastTone;
}

interface ToastItem extends ToastInput {
  id: number;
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
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const seq = useRef(0);

  const dismiss = useCallback((id: number) => {
    setToasts((prev) => prev.filter((item) => item.id !== id));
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
          return (
            <div
              key={toast.id}
              role="status"
              data-testid="toast-item"
              className={cn(
                "pointer-events-auto flex items-start gap-2.5 rounded-panel border bg-panel px-3 py-2.5",
                TONE_CLASSES[tone],
              )}
            >
              <span
                aria-hidden="true"
                className={cn("mt-1.5 h-1.5 w-1.5 shrink-0 rounded-full", DOT_CLASSES[tone])}
              />
              <div className="min-w-0 flex-1">
                <div className="text-[12px] font-medium text-primary">{toast.title}</div>
                {toast.description ? (
                  <div className="mt-0.5 text-[11px] text-secondary">{toast.description}</div>
                ) : null}
              </div>
              <button
                type="button"
                onClick={() => dismiss(toast.id)}
                aria-label="Dismiss notification"
                className="shrink-0 text-tertiary hover:text-primary cursor-pointer"
              >
                <X className="h-3.5 w-3.5" />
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
