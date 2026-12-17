import { Search } from "lucide-react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Input } from "./input";
import { Tabs, TabsList, TabsTrigger } from "./tabs";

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
  const { t } = useI18n();
  return (
    <div className={cn("flex flex-wrap items-center justify-between gap-2.5", className)}>
      <Tabs value={activeValue} onValueChange={onValueChange} className="min-w-0">
        <TabsList aria-label={t("common.filterCategory")}>
          {options.map((opt) => (
            <TabsTrigger key={opt.value} value={opt.value}>
              {opt.label}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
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
