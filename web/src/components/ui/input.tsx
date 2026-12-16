import type { InputHTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface InputProps extends InputHTMLAttributes<HTMLInputElement> {
  label?: string;
  leadingIcon?: ReactNode;
  trailingSlot?: ReactNode;
  containerClassName?: string;
}

export function Input({
  label,
  leadingIcon,
  trailingSlot,
  className,
  containerClassName,
  id,
  ...props
}: InputProps) {
  return (
    <div className={cn("flex flex-col gap-1.5", containerClassName)}>
      {label ? (
        <label htmlFor={id} className="text-[12px] font-medium text-secondary">
          {label}
        </label>
      ) : null}
      <div className="relative flex h-8 items-center rounded-control border border-hairline bg-panel px-2.5 transition-colors focus-within:border-accent">
        {leadingIcon ? (
          <span className="mr-2 flex shrink-0 items-center text-tertiary">
            {leadingIcon}
          </span>
        ) : null}
        <input
          id={id}
          className={cn(
            "h-full w-full min-w-0 bg-transparent text-[13px] text-primary placeholder:text-tertiary focus:outline-none",
            className,
          )}
          {...props}
        />
        {trailingSlot ? (
          <span className="ml-2 flex shrink-0 items-center">{trailingSlot}</span>
        ) : null}
      </div>
    </div>
  );
}
