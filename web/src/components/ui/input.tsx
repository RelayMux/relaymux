import { Input as ArcoInput } from "@arco-design/web-react";
import type { ChangeEvent, InputHTMLAttributes, ReactNode } from "react";
import { cn } from "@/lib/cn";

export interface InputProps
  extends Omit<InputHTMLAttributes<HTMLInputElement>, "size" | "prefix"> {
  label?: string;
  leadingIcon?: ReactNode;
  trailingSlot?: ReactNode;
  containerClassName?: string;
}

function toInputString(value: string | number | readonly string[] | undefined): string | undefined {
  if (value === undefined) return undefined;
  return Array.isArray(value) ? value.join(",") : String(value);
}

export function Input({
  label,
  leadingIcon,
  trailingSlot,
  className,
  containerClassName,
  id,
  value,
  defaultValue,
  onChange,
  ...props
}: InputProps) {
  const stringValue = toInputString(value);
  const stringDefaultValue = toInputString(defaultValue);
  return (
    <div className={cn("flex min-w-0 flex-col gap-1.5", containerClassName)}>
      {label ? (
        <label
          htmlFor={id}
          className="text-[14px] leading-[1.5715] text-arco-text-2"
        >
          {label}
        </label>
      ) : null}
      <ArcoInput
        id={id}
        className={className}
        prefix={leadingIcon}
        suffix={trailingSlot}
        {...(stringValue !== undefined ? { value: stringValue } : {})}
        {...(stringDefaultValue !== undefined ? { defaultValue: stringDefaultValue } : {})}
        onChange={
          onChange
            ? (_value: string, event: unknown) =>
                onChange(event as ChangeEvent<HTMLInputElement>)
            : undefined
        }
        {...props}
      />
    </div>
  );
}
