import { RadioGroup as RadixRadioGroup, Slider as RadixSlider, Switch as RadixSwitch } from "radix-ui";
import type { ComponentProps } from "react";
import { cn } from "@/lib/cn";

export function Switch({ className, ...props }: ComponentProps<typeof RadixSwitch.Root>) {
  return (
    <RadixSwitch.Root {...props} className={cn(
      "inline-flex h-5 w-9 cursor-pointer items-center rounded-full border border-border-strong bg-selected px-0.5 disabled:opacity-50 data-[state=checked]:border-primary data-[state=checked]:bg-primary", className,
    )}>
      <RadixSwitch.Thumb className="size-3.5 rounded-full bg-fg transition-transform data-[state=checked]:translate-x-4 data-[state=checked]:bg-primary-fg" />
    </RadixSwitch.Root>
  );
}

export function RadioGroup({ className, ...props }: ComponentProps<typeof RadixRadioGroup.Root>) {
  return <RadixRadioGroup.Root {...props} className={cn("flex flex-col gap-2", className)} />;
}

export function RadioGroupItem({ className, children, variant = "default", ...props }:
  ComponentProps<typeof RadixRadioGroup.Item> & { variant?: "default" | "segmented"; "data-testid"?: string }) {
  return (
    <RadixRadioGroup.Item {...props} className={cn("inline-flex cursor-pointer items-center gap-2 text-left disabled:opacity-50",
      variant === "segmented" && "min-h-7 rounded-md px-2.5 text-xs font-medium text-fg-2 hover:bg-hover data-[state=checked]:bg-primary-soft data-[state=checked]:text-primary",
      className)}>
      {variant === "default" ? (
        <span className="grid size-4 shrink-0 place-items-center rounded-full border border-border-strong bg-input-bg">
          <RadixRadioGroup.Indicator className="size-2 rounded-full bg-primary" />
        </span>
      ) : null}
      {children}
    </RadixRadioGroup.Item>
  );
}

export function Slider({ className, value, defaultValue, min = 0, orientation = "horizontal", ...props }:
  ComponentProps<typeof RadixSlider.Root> & { "aria-label"?: string; "aria-labelledby"?: string; thumbLabels?: string[] }) {
  const { thumbLabels, "aria-label": label, "aria-labelledby": labelledBy, ...rootProps } = props;
  const positions = value ?? defaultValue ?? [min];
  return (
    <RadixSlider.Root {...rootProps} value={value} defaultValue={defaultValue} min={min}
      orientation={orientation} className={cn(
        "relative flex touch-none items-center select-none data-disabled:opacity-50 data-[orientation=horizontal]:h-6 data-[orientation=horizontal]:w-full data-[orientation=vertical]:h-32 data-[orientation=vertical]:w-6 data-[orientation=vertical]:flex-col", className,
      )}>
      <RadixSlider.Track className="relative flex-1 rounded-full bg-selected data-[orientation=horizontal]:h-1 data-[orientation=vertical]:w-1">
        <RadixSlider.Range className="absolute rounded-full bg-primary data-[orientation=horizontal]:h-full data-[orientation=vertical]:w-full" />
      </RadixSlider.Track>
      {positions.map((_, index) => <RadixSlider.Thumb key={index}
        aria-label={thumbLabels?.[index] ?? label} aria-labelledby={labelledBy}
        className="block size-4 rounded-full border border-primary bg-card shadow-sm" />)}
    </RadixSlider.Root>
  );
}
