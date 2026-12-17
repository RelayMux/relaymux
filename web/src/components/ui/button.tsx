import { Slot } from "@radix-ui/react-slot";
import { cva, type VariantProps } from "class-variance-authority";
import { Loader2 } from "lucide-react";
import type { ButtonHTMLAttributes, MouseEvent as ReactMouseEvent } from "react";
import { cn } from "@/lib/cn";

const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-control border font-medium transition-colors focus-visible:outline-none focus-visible:border-accent disabled:pointer-events-none disabled:opacity-50 cursor-pointer",
  {
    variants: {
      variant: {
        primary:
          "border-accent bg-accent text-on-accent hover:bg-accent-hover",
        secondary:
          "border-hairline bg-elevated text-primary hover:bg-hover hover:border-strong",
        outline:
          "border-hairline bg-transparent text-primary hover:bg-elevated hover:border-strong",
        ghost:
          "border-transparent bg-transparent text-secondary hover:bg-elevated hover:text-primary",
        danger:
          "border-danger-border bg-danger-bg text-danger hover:border-danger",
      },
      size: {
        sm: "h-8 px-2.5 text-[12px]",
        default: "h-9 px-3.5 text-[14px]",
        lg: "h-10 px-4 text-[14px]",
        icon: "h-9 w-9 p-0",
      },
    },
    defaultVariants: {
      variant: "secondary",
      size: "default",
    },
  },
);

export interface ButtonProps
  extends ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean;
  loading?: boolean;
}

export function Button({
  className,
  variant,
  size,
  asChild = false,
  type = "button",
  loading = false,
  disabled,
  children,
  ...props
}: ButtonProps) {
  const disabledState = disabled === true || loading;
  const classes = cn(
    buttonVariants({ variant, size }),
    asChild && disabledState ? "pointer-events-none opacity-50" : undefined,
    loading ? "cursor-wait" : undefined,
    className,
  );

  if (asChild) {
    if (disabledState) {
      return (
        <Slot
          {...props}
          aria-busy={loading ? true : undefined}
          aria-disabled={true}
          onClickCapture={(event: ReactMouseEvent<HTMLElement>) => {
            event.preventDefault();
            event.stopPropagation();
          }}
          className={classes}
        >
          {children}
        </Slot>
      );
    }
    return (
      <Slot {...props} className={classes}>
        {children}
      </Slot>
    );
  }

  return (
    <button
      type={type}
      disabled={disabledState}
      aria-busy={loading ? true : undefined}
      className={classes}
      {...props}
    >
      {loading ? <Loader2 aria-hidden="true" className="rm-spin h-3.5 w-3.5 shrink-0" /> : null}
      {children}
    </button>
  );
}
