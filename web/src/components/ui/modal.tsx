import { Modal as ArcoModal } from "@arco-design/web-react";
import { X } from "lucide-react";
import type { ReactNode } from "react";
import { useI18n } from "@/i18n";
import { parseMaxWidthPx, useOverlayA11y } from "./overlay-a11y";
import "./overlays.css";

const OVERLAY_CLOSE_CLASS =
  "inline-flex h-7 w-7 items-center justify-center rounded-arco-medium text-arco-text-2 transition-colors hover:bg-arco-fill-2 hover:text-arco-text-1 focus-visible:outline-2 focus-visible:outline-arco-primary-6 cursor-pointer";

export function Modal({
  open,
  onOpenChange,
  title,
  description,
  children,
  footer,
  maxWidthClass = "max-w-[480px]",
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  children: ReactNode;
  footer?: ReactNode;
  maxWidthClass?: string;
}) {
  const { t } = useI18n();
  useOverlayA11y(open, () => onOpenChange(false));
  const maxWidthPx = parseMaxWidthPx(maxWidthClass, 480);

  return (
    <ArcoModal
      visible={open}
      onCancel={() => onOpenChange(false)}
      title={
        <div className="min-w-0 pr-10 text-left">
          <div className="truncate">{title}</div>
          {description ? (
            <p className="mt-0.5 truncate text-[14px] leading-5 font-normal text-arco-text-2">
              {description}
            </p>
          ) : null}
        </div>
      }
      footer={
        footer ? <div className="flex items-center justify-end gap-2">{footer}</div> : null
      }
      closable
      closeIcon={
        <button type="button" aria-label={t("common.closeDialog")} className={OVERLAY_CLOSE_CLASS}>
          <X aria-hidden="true" className="h-3.5 w-3.5" />
        </button>
      }
      className="rm-arco-modal"
      wrapClassName="rm-arco-modal-wrap"
      style={{ width: `min(${maxWidthPx}px, calc(100vw - 2rem))` }}
      alignCenter
      mask
      maskClosable
      escToExit={false}
      focusLock
      autoFocus
      mountOnEnter
      unmountOnExit
    >
      {children}
    </ArcoModal>
  );
}
