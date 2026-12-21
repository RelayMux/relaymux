import { CircleAlert, CircleCheck, Info, TriangleAlert, X } from "lucide-react";
import { useState, type HTMLAttributes, type ReactNode } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Button } from "./button";

const appearances = {
  info: { icon: Info, color: "bg-info-bg text-info-fg" },
  success: { icon: CircleCheck, color: "bg-positive-bg text-positive-fg" },
  warning: { icon: TriangleAlert, color: "bg-warning-bg text-warning-fg" },
  error: { icon: CircleAlert, color: "bg-negative-bg text-negative-fg" },
};

export interface AlertProps extends Omit<HTMLAttributes<HTMLDivElement>, "title" | "content"> {
  title?: ReactNode;
  content?: ReactNode;
  action?: ReactNode;
  type?: keyof typeof appearances;
  icon?: ReactNode;
  showIcon?: boolean;
  closable?: boolean;
  onClose?: () => void;
}

export function Alert({ title, content, children, action, type = "info", icon, showIcon = true,
  closable, onClose, className, ...props }: AlertProps) {
  const { t } = useI18n();
  const [dismissed, setDismissed] = useState(false);
  if (dismissed) return null;
  const { icon: Icon, color } = appearances[type];
  return (
    <div role={type === "error" || type === "warning" ? "alert" : "status"} {...props}
      className={cn("flex items-start gap-2.5 rounded-lg border border-border px-3 py-2", color, className)}>
      {showIcon ? <span className="mt-0.5 shrink-0">{icon ?? <Icon className="size-4" aria-hidden="true" />}</span> : null}
      <div className="min-w-0 flex-1">
        {title ? <div className="font-semibold">{title}</div> : null}
        {content ?? children}
      </div>
      {action}
      {closable ? <Button variant="ghost" size="icon" aria-label={t("common.dismissNotification")}
        onClick={() => { setDismissed(true); onClose?.(); }}><X className="size-4" /></Button> : null}
    </div>
  );
}
