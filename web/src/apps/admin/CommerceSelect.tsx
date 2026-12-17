import type { ReactNode, SelectHTMLAttributes } from "react";
import { cn } from "@/lib/cn";

export function CommerceSelect({
  id,
  label,
  children,
  className,
  containerClassName,
  ...props
}: Omit<SelectHTMLAttributes<HTMLSelectElement>, "id" | "className"> & {
  id: string;
  label: string;
  children: ReactNode;
  className?: string;
  containerClassName?: string;
}) {
  return (
    <div className={cn("flex flex-col gap-1.5", containerClassName)}>
      <label htmlFor={id} className="text-[12px] font-medium text-secondary">
        {label}
      </label>
      <select
        id={id}
        className={cn(
          "h-9 w-full rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary transition-colors focus:border-accent focus:outline-none disabled:cursor-not-allowed disabled:opacity-50",
          className,
        )}
        {...props}
      >
        {children}
      </select>
    </div>
  );
}
