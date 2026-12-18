import { Button as ArcoButton } from "@arco-design/web-react";
import type { ButtonProps as ArcoButtonProps } from "@arco-design/web-react";
import type {
  ButtonHTMLAttributes,
  MouseEvent as ReactMouseEvent,
  Ref,
} from "react";
import { cn } from "@/lib/cn";
import "./button.css";

type ButtonVariant = "primary" | "secondary" | "outline" | "ghost" | "danger";
type ButtonSize = "sm" | "default" | "lg" | "icon";

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  ref?: Ref<unknown>;
  variant?: ButtonVariant | null;
  size?: ButtonSize | null;
  loading?: boolean;
  href?: string;
  target?: string;
  rel?: string;
  download?: string | boolean;
}

const VARIANT_PROPS: Record<ButtonVariant, Pick<ArcoButtonProps, "type" | "status">> = {
  primary: { type: "primary" },
  secondary: { type: "secondary" },
  outline: { type: "outline" },
  ghost: { type: "text" },
  danger: { type: "secondary", status: "danger" },
};

const SIZE_MAP: Record<ButtonSize, NonNullable<ArcoButtonProps["size"]>> = {
  sm: "small",
  default: "default",
  lg: "large",
  icon: "default",
};

export function Button({
  ref,
  className,
  variant,
  size,
  type = "button",
  loading = false,
  disabled,
  href,
  target,
  rel,
  download,
  children,
  onClick,
  ...props
}: ButtonProps) {
  const disabledState = disabled === true || loading;
  const variantProps = VARIANT_PROPS[variant ?? "secondary"];
  const arcoSize = SIZE_MAP[size ?? "default"];
  const iconOnly = size === "icon" ? true : undefined;
  const handleClick = onClick
    ? (event: unknown) => onClick(event as ReactMouseEvent<HTMLButtonElement>)
    : undefined;
  const anchorProps =
    href && (rel !== undefined || download !== undefined)
      ? {
          ...(rel !== undefined ? { rel } : {}),
          ...(download !== undefined ? { download } : {}),
        }
      : undefined;

  return (
    <ArcoButton
      {...props}
      ref={ref as never}
      htmlType={type}
      type={variantProps.type}
      status={variantProps.status}
      size={arcoSize}
      iconOnly={iconOnly}
      loading={loading}
      disabled={disabledState}
      aria-busy={loading ? true : undefined}
      className={cn("shared-button", className) || undefined}
      href={href}
      target={href ? target : undefined}
      anchorProps={anchorProps}
      onClick={handleClick as ArcoButtonProps["onClick"]}
    >
      {children}
    </ArcoButton>
  );
}
