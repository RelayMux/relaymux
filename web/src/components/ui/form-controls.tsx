import { Check, ChevronDown, X } from "lucide-react";
import { Checkbox as RadixCheckbox, Select as RadixSelect } from "radix-ui";
import { useId, useRef, useState, type ChangeEvent, type ComponentProps, type CSSProperties } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { controlClass, popupClass, popupItemClass } from "./control-styles";
import { Field } from "./field";

type TriggerProps = ComponentProps<typeof RadixSelect.Trigger>;
type SelectProps = Omit<TriggerProps, "onChange"> & {
  label?: string;
  value?: string;
  defaultValue?: string;
  onChange?: (value: string) => void;
  placeholder?: string;
  required?: boolean;
  allowClear?: boolean;
  name?: string;
  "data-testid"?: string;
};

export function Select({
  label, value, defaultValue, onChange, children, placeholder, disabled, required,
  id, className, style, allowClear, name, ...props
}: SelectProps) {
  const { locale } = useI18n();
  const fieldId = useId();
  const triggerId = id ?? fieldId;
  const [localValue, setLocalValue] = useState(defaultValue);
  const current = value ?? localValue;
  const trigger = useRef<HTMLButtonElement>(null);

  function select(next: string) {
    if (value === undefined) setLocalValue(next);
    onChange?.(next);
  }

  return (
    <Field id={triggerId} label={label} className={label ? "flex w-full" : "inline-flex max-w-full"}>
      <div className="relative min-w-0">
        <RadixSelect.Root value={current === undefined ? "" : `v:${current}`}
          onValueChange={(next) => select(next.slice(2))} disabled={disabled} required={required}>
          <RadixSelect.Trigger {...props} ref={trigger} id={triggerId} style={style}
            className={cn(controlClass, "flex h-8 w-full cursor-pointer items-center justify-between gap-2 text-left data-placeholder:text-fg-3",
              allowClear && current && "pr-8", className)}>
            <span className="min-w-0 truncate"><RadixSelect.Value placeholder={placeholder} /></span>
            <RadixSelect.Icon asChild><ChevronDown className="size-3.5 shrink-0 text-fg-2" /></RadixSelect.Icon>
          </RadixSelect.Trigger>
          <RadixSelect.Portal>
            <RadixSelect.Content position="popper" sideOffset={4} collisionPadding={12}
              className={cn(popupClass, "max-h-(--radix-select-content-available-height) min-w-(--radix-select-trigger-width) overflow-hidden")}>
              <RadixSelect.Viewport className="p-1">{children}</RadixSelect.Viewport>
            </RadixSelect.Content>
          </RadixSelect.Portal>
        </RadixSelect.Root>
        {name ? <input type="hidden" name={name} value={current ?? ""} disabled={disabled} /> : null}
        {allowClear && current && !disabled ? (
          <button type="button" className="absolute inset-y-0 right-1 my-auto grid size-6 place-items-center rounded-sm text-fg-2 hover:bg-hover"
            aria-label={locale === "zh-CN" ? "清除选择" : "Clear selection"}
            onClick={() => { select(""); trigger.current?.focus(); }}>
            <X className="size-3.5" />
          </button>
        ) : null}
      </div>
    </Field>
  );
}

export function SelectGroup({ label, children, className, ...props }:
  ComponentProps<typeof RadixSelect.Group> & { label: string }) {
  return (
    <RadixSelect.Group {...props} className={cn("not-first:mt-1 not-first:border-t not-first:border-border not-first:pt-1", className)}>
      <RadixSelect.Label className="px-2 py-1 text-xs font-medium text-fg-2">{label}</RadixSelect.Label>
      {children}
    </RadixSelect.Group>
  );
}

export function SelectOption({
  value, children, className, ...props
}: Omit<ComponentProps<typeof RadixSelect.Item>, "value"> & { value: string | number }) {
  return (
    <RadixSelect.Item {...props} value={`v:${value}`} className={cn(popupItemClass, "relative pr-7", className)}>
      <RadixSelect.ItemText>{children}</RadixSelect.ItemText>
      <RadixSelect.ItemIndicator className="absolute right-2 text-primary"><Check className="size-3.5" /></RadixSelect.ItemIndicator>
    </RadixSelect.Item>
  );
}

type TextAreaProps = Omit<ComponentProps<"textarea">, "maxLength"> & {
  label?: string;
  maxLength?: number | { length: number; errorOnly?: boolean };
  "data-testid"?: string;
};

export function TextArea({ label, id, maxLength, className, ...props }: TextAreaProps) {
  const fieldId = useId();
  const inputId = id ?? (label ? fieldId : undefined);
  const limit = typeof maxLength === "number" ? maxLength : maxLength?.errorOnly ? undefined : maxLength?.length;
  const input = <textarea {...props} id={inputId} maxLength={limit}
    aria-invalid={props["aria-invalid"] ?? (typeof maxLength === "object" && maxLength.errorOnly
      ? String(props.value ?? props.defaultValue ?? "").length > maxLength.length : undefined)}
    className={cn(controlClass, "min-h-18 w-full resize-y py-2", className)} />;
  return label ? <Field id={inputId} label={label}>{input}</Field> : input;
}

interface CheckboxProps extends Omit<ComponentProps<typeof RadixCheckbox.Root>, "onChange" | "checked" | "defaultChecked" | "onCheckedChange" | "value"> {
  checked?: boolean;
  defaultChecked?: boolean;
  value?: string | number;
  onChange?: (event: ChangeEvent<HTMLInputElement>) => void;
  "data-testid"?: string;
  style?: CSSProperties;
}

export function Checkbox({
  checked, defaultChecked = false, disabled, required, onChange,
  children, id, className, style, name, value, ...props
}: CheckboxProps) {
  const uniqueId = useId();
  const labelId = `${uniqueId}-label`;
  const [localChecked, setLocalChecked] = useState(defaultChecked);
  const current = checked ?? localChecked;
  const input = useRef<HTMLInputElement>(null);
  const control = useRef<HTMLButtonElement>(null);

  return (
    <label className={cn("inline-flex cursor-pointer items-center gap-2 text-sm text-fg has-disabled:cursor-not-allowed has-disabled:opacity-50", className)} style={style}>
      <RadixCheckbox.Root {...props} id={id} ref={control} checked={current} disabled={disabled}
        aria-required={required || undefined}
        aria-labelledby={props["aria-labelledby"] ?? (!props["aria-label"] && children ? labelId : undefined)}
        className="grid size-4 shrink-0 cursor-pointer place-items-center rounded-sm border border-border-strong bg-input-bg text-primary-fg data-[state=checked]:border-primary data-[state=checked]:bg-primary"
        onCheckedChange={() => input.current?.click()}>
        <RadixCheckbox.Indicator><Check className="size-3" aria-hidden="true" /></RadixCheckbox.Indicator>
      </RadixCheckbox.Root>
      {children ? <span id={labelId}>{children}</span> : null}
      {/* Preserve the native input change event and form value for existing callers. */}
      <input ref={input} type="checkbox" tabIndex={-1} aria-hidden="true" className="sr-only pointer-events-none"
        checked={current} disabled={disabled} required={required} name={name} value={value}
        onInvalid={() => control.current?.focus()}
        onChange={(event) => {
          if (checked === undefined) setLocalChecked(event.target.checked);
          onChange?.(event);
        }} />
    </label>
  );
}
