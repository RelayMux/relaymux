import { useId, type ComponentProps, type ReactNode } from "react";
import { cn } from "@/lib/cn";
import { controlClass } from "./control-styles";
import { Field } from "./field";

export interface InputProps extends Omit<ComponentProps<"input">, "size" | "prefix"> {
  label?: string;
  leadingIcon?: ReactNode;
  trailingSlot?: ReactNode;
  containerClassName?: string;
}

export function Input({
  label, leadingIcon, trailingSlot, className, containerClassName, id, ...props
}: InputProps) {
  const generatedId = useId();
  const inputId = id ?? (label ? generatedId : undefined);
  const input = (
    <input {...props} id={inputId} className={cn(
      controlClass, "h-8 w-full", leadingIcon && "pl-8", trailingSlot && "pr-10", className,
    )} />
  );
  return (
    <Field id={inputId} label={label} className={containerClassName}>
      {leadingIcon || trailingSlot ? (
        <div className="relative min-w-0">
          {leadingIcon ? <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-2.5 flex items-center text-fg-2">{leadingIcon}</span> : null}
          {input}
          {trailingSlot ? <span className="absolute inset-y-0 right-2 flex items-center text-fg-2">{trailingSlot}</span> : null}
        </div>
      ) : input}
    </Field>
  );
}
