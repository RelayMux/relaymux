import {
  Checkbox as ArcoCheckbox,
  Input as ArcoInput,
  Select as ArcoSelect,
} from "@arco-design/web-react";
import type {
  CheckboxProps as ArcoCheckboxProps,
  SelectProps as ArcoSelectProps,
} from "@arco-design/web-react";
import {
  useId,
  type ChangeEvent,
  type CSSProperties,
  type ComponentType,
  type ReactNode,
  type TextareaHTMLAttributes,
} from "react";

type AriaForwardProps = {
  "aria-label"?: string;
  "aria-labelledby"?: string;
  "aria-describedby"?: string;
  "aria-invalid"?: boolean | "true" | "false";
  "aria-required"?: boolean | "true" | "false";
};

interface SelectProps extends AriaForwardProps {
  label?: string;
  value?: string;
  defaultValue?: string;
  onChange?: (value: string) => void;
  children?: ReactNode;
  placeholder?: string;
  disabled?: boolean;
  required?: boolean;
  id?: string;
  className?: string;
  style?: CSSProperties;
  allowClear?: boolean;
  name?: string;
  title?: string;
  "data-testid"?: string;
}

type SelectForwardProps = ArcoSelectProps &
  AriaForwardProps & {
    required?: boolean;
    name?: string;
    title?: string;
    "data-testid"?: string;
  };

const ForwardedSelect = ArcoSelect as unknown as ComponentType<SelectForwardProps>;

export function Select({
  label,
  value,
  defaultValue,
  onChange,
  children,
  placeholder,
  disabled,
  required,
  id,
  className,
  style,
  allowClear,
  ...forwarded
}: SelectProps) {
  const labelId = useId();
  const handleChange = onChange
    ? (next: unknown) =>
        onChange(typeof next === "string" ? next : next == null ? "" : String(next))
    : undefined;
  const labelledBy =
    label && !forwarded["aria-label"] && !forwarded["aria-labelledby"]
      ? labelId
      : forwarded["aria-labelledby"];

  const selectNode = (
    <ForwardedSelect
      id={id}
      className={className}
      style={style}
      disabled={disabled}
      required={required}
      placeholder={placeholder}
      allowClear={allowClear}
      {...(value !== undefined ? { value } : {})}
      {...(defaultValue !== undefined ? { defaultValue } : {})}
      {...(handleChange ? { onChange: handleChange } : {})}
      {...forwarded}
      {...(labelledBy !== undefined ? { "aria-labelledby": labelledBy } : {})}
      {...(required && forwarded["aria-required"] === undefined
        ? { "aria-required": true }
        : {})}
    >
      {children}
    </ForwardedSelect>
  );

  if (!label) return selectNode;
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label
        id={labelId}
        className="text-[14px] leading-[1.5715] text-arco-text-2"
      >
        {label}
      </label>
      {selectNode}
    </div>
  );
}

export const SelectOption = ArcoSelect.Option;

type TextAreaProps = Omit<
  TextareaHTMLAttributes<HTMLTextAreaElement>,
  "onChange" | "className" | "value" | "defaultValue" | "maxLength"
> & {
  label?: string;
  value?: string;
  defaultValue?: string;
  maxLength?: number | { length: number; errorOnly?: boolean };
  className?: string;
  onChange?: (event: ChangeEvent<HTMLTextAreaElement>) => void;
  "data-testid"?: string;
};

export function TextArea({ label, id, onChange, ...props }: TextAreaProps) {
  const textAreaNode = (
    <ArcoInput.TextArea
      id={id}
      {...props}
      onChange={
        onChange
          ? (_value: string, event: unknown) =>
              onChange(event as ChangeEvent<HTMLTextAreaElement>)
          : undefined
      }
    />
  );

  if (!label) return textAreaNode;
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label
        htmlFor={id}
        className="text-[14px] leading-[1.5715] text-arco-text-2"
      >
        {label}
      </label>
      {textAreaNode}
    </div>
  );
}

interface CheckboxProps extends AriaForwardProps {
  checked?: boolean;
  defaultChecked?: boolean;
  disabled?: boolean;
  required?: boolean;
  id?: string;
  className?: string;
  style?: CSSProperties;
  children?: ReactNode;
  value?: string | number;
  name?: string;
  title?: string;
  "data-testid"?: string;
  onChange?: (event: ChangeEvent<HTMLInputElement>) => void;
}

type CheckboxForwardProps = Omit<ArcoCheckboxProps, "onChange"> &
  AriaForwardProps & {
    required?: boolean;
    name?: string;
    title?: string;
    "data-testid"?: string;
    onChange?: (checked: boolean, event: unknown) => void;
  };

const ForwardedCheckbox = ArcoCheckbox as unknown as ComponentType<CheckboxForwardProps>;

export function Checkbox({
  checked,
  defaultChecked,
  disabled,
  required,
  onChange,
  children,
  ...forwarded
}: CheckboxProps) {
  const handleChange = onChange
    ? (_checked: boolean, event: unknown) =>
        onChange(event as ChangeEvent<HTMLInputElement>)
    : undefined;

  return (
    <ForwardedCheckbox
      {...forwarded}
      {...(checked !== undefined ? { checked } : {})}
      {...(defaultChecked !== undefined ? { defaultChecked } : {})}
      {...(disabled !== undefined ? { disabled } : {})}
      {...(required !== undefined ? { required } : {})}
      {...(required && forwarded["aria-required"] === undefined
        ? { "aria-required": true }
        : {})}
      {...(handleChange ? { onChange: handleChange } : {})}
    >
      {children}
    </ForwardedCheckbox>
  );
}
