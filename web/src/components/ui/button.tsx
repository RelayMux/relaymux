import { LoaderCircle } from "lucide-react";
import type { ButtonHTMLAttributes, ComponentProps, Ref } from "react";
import { cn } from "@/lib/cn";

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

const variants: Record<ButtonVariant, string> = {
  primary: "border-transparent bg-primary text-primary-fg hover:brightness-95",
  secondary: "border-border bg-hover text-fg hover:bg-selected",
  outline: "border-border-strong bg-transparent text-fg hover:bg-hover",
  ghost: "border-transparent bg-transparent text-fg-2 hover:bg-hover hover:text-fg",
  danger: "border-transparent bg-negative-bg text-negative-fg hover:border-negative",
};

const sizes: Record<ButtonSize, string> = {
  sm: "h-7 px-2.5 text-xs",
  default: "h-8 px-3 text-sm",
  lg: "h-10 px-4 text-sm",
  icon: "size-8 p-0",
};

export function Button({
  ref, className, variant, size, type = "button", loading = false,
  disabled, href, target, rel, download, children, onClick, ...props
}: ButtonProps) {
  const inactive = disabled || loading;
  const classes = cn(
    "inline-flex shrink-0 cursor-pointer select-none items-center justify-center gap-1.5 whitespace-nowrap rounded-md border font-semibold transition-[color,background,border-color,scale] duration-(--duration-micro) active:scale-[0.98] disabled:cursor-not-allowed disabled:opacity-50 aria-disabled:cursor-not-allowed aria-disabled:opacity-50",
    variants[variant ?? "secondary"], sizes[size ?? "default"], className,
  );
  const content = <>{loading ? <LoaderCircle aria-hidden="true" className="size-4 animate-spin" /> : null}{children}</>;
  if (href !== undefined) {
    return (
      <a
        {...(props as ComponentProps<"a">)}
        ref={ref as Ref<HTMLAnchorElement>}
        href={inactive ? undefined : href}
        target={target}
        rel={rel}
        download={download}
        className={classes}
        aria-disabled={inactive || undefined}
        aria-busy={loading || undefined}
        onClick={inactive ? undefined : onClick as ComponentProps<"a">["onClick"]}
      >
        {content}
      </a>
    );
  }
  return (
    <button {...props} ref={ref as Ref<HTMLButtonElement>} type={type} disabled={inactive}
      aria-busy={loading || undefined} className={classes} onClick={onClick}>
      {content}
    </button>
  );
}
