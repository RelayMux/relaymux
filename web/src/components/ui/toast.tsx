import { Check, CircleAlert, Info, TriangleAlert, X } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Button } from "./button";
import { ToastContext, type ToastInput } from "./toast-context";

const tones = {
  neutral: { icon: Info, color: "text-info-fg" },
  healthy: { icon: Check, color: "text-positive-fg" },
  warning: { icon: TriangleAlert, color: "text-warning-fg" },
  danger: { icon: CircleAlert, color: "text-negative-fg" },
};

export function ToastProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [items, setItems] = useState<Array<ToastInput & { id: number }>>([]);
  const nextId = useRef(0);
  const timers = useRef(new Map<number, number>());

  const dismiss = useCallback((id: number) => {
    window.clearTimeout(timers.current.get(id));
    timers.current.delete(id);
    setItems((current) => current.filter((item) => item.id !== id));
  }, []);

  const pushToast = useCallback((toast: ToastInput) => {
    const id = ++nextId.current;
    setItems((current) => [...current, { ...toast, id }]);
    timers.current.set(id, window.setTimeout(() => dismiss(id), 4000));
  }, [dismiss]);

  useEffect(() => {
    const pending = timers.current;
    return () => {
      pending.forEach((timer) => window.clearTimeout(timer));
      pending.clear();
    };
  }, []);

  const value = useMemo(() => ({ pushToast }), [pushToast]);
  return (
    <ToastContext.Provider value={value}>
      {children}
      {typeof document !== "undefined" ? createPortal(
        <div className="pointer-events-none fixed inset-x-3 top-4 z-[1100] mx-auto flex max-w-sm flex-col gap-2">
          {items.map(({ id, title, description, tone = "neutral" }) => {
            const { icon: Icon, color } = tones[tone];
            return (
              <div key={id} data-testid="toast-item" className="pointer-events-auto flex items-start gap-2 rounded-lg border border-border bg-card p-3 shadow-floating">
                <Icon aria-hidden="true" className={cn("mt-0.5 size-4 shrink-0", color)} />
                <div role={tone === "danger" ? "alert" : "status"} className="min-w-0 flex-1 break-words">
                  <div className="font-semibold text-fg">{title}</div>
                  {description ? <div className="text-xs text-fg-2">{description}</div> : null}
                </div>
                <Button variant="ghost" size="icon" className="size-6" aria-label={t("common.dismissNotification")}
                  onClick={() => dismiss(id)}><X aria-hidden="true" className="size-3.5" /></Button>
              </div>
            );
          })}
        </div>, document.body,
      ) : null}
    </ToastContext.Provider>
  );
}
