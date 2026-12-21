import type { HTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

export function Field({
  id, label, hint, error, className, children, ...props
}: Omit<HTMLAttributes<HTMLDivElement>, "id"> & {
  id?: string;
  label?: ReactNode;
  hint?: ReactNode;
  error?: ReactNode;
}) {
  return (
    <div {...props} className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      {label ? <label htmlFor={id} className="text-sm font-medium text-fg-2">{label}</label> : null}
      {children}
      {error || hint ? <p id={id ? `${id}-description` : undefined}
        className={cn("text-xs", error ? "text-negative-fg" : "text-fg-2")}>{error ?? hint}</p> : null}
    </div>
  );
}
