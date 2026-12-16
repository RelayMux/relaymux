import { Search } from "lucide-react";
import { cn } from "@/lib/cn";
import { Input } from "./input";

export interface FilterOption {
  value: string;
  label: string;
}

export function FilterBar({
  query,
  onQueryChange,
  placeholder,
  options,
  activeValue,
  onValueChange,
  className,
}: {
  query: string;
  onQueryChange: (value: string) => void;
  placeholder: string;
  options: FilterOption[];
  activeValue: string;
  onValueChange: (value: string) => void;
  className?: string;
}) {
  return (
    <div className={cn("flex flex-wrap items-center justify-between gap-2.5", className)}>
      <div className="flex flex-wrap items-center gap-1" role="tablist" aria-label="Filter category">
        {options.map((opt) => {
          const active = opt.value === activeValue;
          return (
            <button
              key={opt.value}
              type="button"
              role="tab"
              aria-selected={active}
              onClick={() => onValueChange(opt.value)}
              className={cn(
                "h-7 rounded-control border px-2.5 text-[12px] font-medium transition-colors cursor-pointer",
                active
                  ? "border-strong bg-elevated text-primary"
                  : "border-transparent bg-transparent text-secondary hover:bg-elevated hover:text-primary",
              )}
            >
              {opt.label}
            </button>
          );
        })}
      </div>
      <Input
        value={query}
        onChange={(e) => onQueryChange(e.target.value)}
        placeholder={placeholder}
        leadingIcon={<Search className="h-3.5 w-3.5" />}
        containerClassName="w-full sm:w-56"
      />
    </div>
  );
}
