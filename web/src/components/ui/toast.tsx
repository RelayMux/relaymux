import { Message } from "@arco-design/web-react";
import { X } from "lucide-react";
import { createContext, useCallback, useContext, useMemo, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import "./overlays.css";

export type ToastTone = "neutral" | "healthy" | "warning" | "danger";

export interface ToastInput {
  title: string;
  description?: string;
  tone?: ToastTone;
}

interface ToastContextValue {
  pushToast: (toast: ToastInput) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

export function ToastProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();

  const pushToast = useCallback(
    (toast: ToastInput) => {
      const tone = toast.tone ?? "neutral";
      const notify =
        tone === "healthy"
          ? Message.success
          : tone === "warning"
            ? Message.warning
            : tone === "danger"
              ? Message.error
              : Message.info;

      notify({
        className: "rm-toast",
        duration: 4000,
        closable: true,
        showIcon: true,
        closeIcon: (
          <button
            type="button"
            aria-label={t("common.dismissNotification")}
            className="inline-flex h-5 w-5 items-center justify-center rounded-arco-small text-arco-text-3 transition-colors hover:bg-arco-fill-2 hover:text-arco-text-1 focus-visible:outline-2 focus-visible:outline-arco-primary-6 cursor-pointer"
          >
            <X aria-hidden="true" className="h-3.5 w-3.5" />
          </button>
        ),
        content: (
          <span data-testid="toast-item" className="flex flex-col gap-0.5 text-left">
            <span className="block leading-5 text-arco-text-1">{toast.title}</span>
            {toast.description ? (
              <span className="block text-[12px] leading-5 text-arco-text-2">
                {toast.description}
              </span>
            ) : null}
          </span>
        ),
      });
    },
    [t],
  );

  const value = useMemo(() => ({ pushToast }), [pushToast]);

  return <ToastContext.Provider value={value}>{children}</ToastContext.Provider>;
}

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    throw new Error("useToast must be used within ToastProvider");
  }
  return ctx;
}
