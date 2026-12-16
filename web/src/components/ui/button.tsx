import { Slot } from "@radix-ui/react-slot";
import { cva, type VariantProps } from "class-variance-authority";
import type { ButtonHTMLAttributes } from "react";
import { cn } from "@/lib/cn";

const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-control border text-[13px] font-medium transition-colors focus-visible:outline-none focus-visible:border-accent disabled:pointer-events-none disabled:opacity-50 cursor-pointer",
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
        sm: "h-7 px-2.5 text-[12px]",
        default: "h-8 px-3",
        lg: "h-9 px-3.5 text-[13px]",
        icon: "h-8 w-8 p-0",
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
}

export function Button({
  className,
  variant,
  size,
  asChild = false,
  type = "button",
  ...props
}: ButtonProps) {
  const Comp = asChild ? Slot : "button";
  return (
    <Comp
      type={asChild ? undefined : type}
      className={cn(buttonVariants({ variant, size }), className)}
      {...props}
    />
  );
}
