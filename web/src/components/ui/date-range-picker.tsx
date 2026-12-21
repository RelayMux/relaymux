import { CalendarDays, X } from "lucide-react";
import { Popover } from "radix-ui";
import { useState } from "react";
import { DayPicker, type DateRange } from "react-day-picker";
import { zhCN } from "react-day-picker/locale";
import "react-day-picker/style.css";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";
import { cn } from "@/lib/cn";
import { Button } from "./button";
import { controlClass, popupClass } from "./control-styles";
import "./date-range-picker.css";

const ISO_DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

export interface DateRangePickerProps {
  from: string;
  to: string;
  onChange: (next: { from: string; to: string }) => void;
  startPlaceholder: string;
  endPlaceholder: string;
  startTestId?: string;
  endTestId?: string;
  className?: string;
}

function formatDate(date: Date | undefined): string {
  if (!date) return "";
  return [
    String(date.getFullYear()).padStart(4, "0"),
    String(date.getMonth() + 1).padStart(2, "0"),
    String(date.getDate()).padStart(2, "0"),
  ].join("-");
}

function parseDate(value: string): Date | undefined {
  if (!ISO_DATE_RE.test(value)) return undefined;
  const date = new Date(`${value}T12:00:00`);
  return formatDate(date) === value ? date : undefined;
}

function DateInput({ value, placeholder, testId, onChange }: {
  value: string; placeholder: string; testId?: string; onChange: (value: string) => void;
}) {
  const [draft, setDraft] = useState(value);
  const [previous, setPrevious] = useState(value);
  if (previous !== value) {
    setPrevious(value);
    setDraft(value);
  }
  return (
    <input value={draft} aria-label={placeholder} placeholder={placeholder} data-testid={testId}
      className={cn(controlClass, "h-8 w-28 px-2 text-xs font-mono")} inputMode="text"
      onChange={(event) => {
        const next = event.target.value;
        setDraft(next);
        const trimmed = next.trim();
        if (!trimmed || parseDate(trimmed)) onChange(trimmed);
      }}
      onBlur={() => setDraft(value)} />
  );
}

export function DateRangePicker({ from, to, onChange, startPlaceholder, endPlaceholder,
  startTestId, endTestId, className }: DateRangePickerProps) {
  const { locale } = useI18n();
  const tx = useSurfaceText();
  const [open, setOpen] = useState(false);
  const start = parseDate(from);
  const end = parseDate(to);
  const selected: DateRange | undefined = start && end && start > end
    ? { from: end, to: start }
    : start || end ? { from: start, to: end } : undefined;
  const calendarLabel = tx("surface.dateRangeChoose");

  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <Popover.Anchor asChild>
        <div className={cn("flex min-w-0 flex-wrap items-center gap-1", className)}>
          <DateInput value={from} placeholder={startPlaceholder} testId={startTestId}
            onChange={(next) => onChange({ from: next, to })} />
          <span aria-hidden="true" className="text-fg-3">–</span>
          <DateInput value={to} placeholder={endPlaceholder} testId={endTestId}
            onChange={(next) => onChange({ from, to: next })} />
          <Popover.Trigger asChild>
            <Button size="icon" variant="outline" aria-label={calendarLabel}><CalendarDays aria-hidden="true" className="size-4" /></Button>
          </Popover.Trigger>
          {from || to ? <Button variant="ghost" size="icon" aria-label={tx("surface.dateRangeClear")}
            onClick={() => onChange({ from: "", to: "" })}><X aria-hidden="true" className="size-4" /></Button> : null}
        </div>
      </Popover.Anchor>
      <Popover.Portal>
        <Popover.Content align="start" sideOffset={4} collisionPadding={12} aria-label={calendarLabel}
          className={cn(popupClass, "max-h-(--radix-popover-content-available-height) overflow-auto p-3")}>
          <DayPicker mode="range" resetOnSelect selected={selected} defaultMonth={start ?? end}
            locale={locale === "zh-CN" ? zhCN : undefined} className="rm-calendar"
            onSelect={(range) => {
              onChange({ from: formatDate(range?.from), to: formatDate(range?.to) });
              if (range?.from && range.to) setOpen(false);
            }} />
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
