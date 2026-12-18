import { DatePicker } from "@arco-design/web-react";
import { useEffect, useRef } from "react";
import { cn } from "@/lib/cn";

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

export function DateRangePicker({
  from,
  to,
  onChange,
  startPlaceholder,
  endPlaceholder,
  startTestId,
  endTestId,
  className,
}: DateRangePickerProps) {
  const wrapRef = useRef<HTMLDivElement>(null);
  const latestRef = useRef({ from, to, onChange });
  latestRef.current = { from, to, onChange };

  useEffect(() => {
    const root = wrapRef.current;
    if (!root) return;
    const inputs = root.querySelectorAll<HTMLInputElement>("input");
    const startInput = inputs[0];
    const endInput = inputs[1];
    if (startInput) {
      if (startTestId) startInput.setAttribute("data-testid", startTestId);
      startInput.setAttribute("aria-label", startPlaceholder);
    }
    if (endInput) {
      if (endTestId) endInput.setAttribute("data-testid", endTestId);
      endInput.setAttribute("aria-label", endPlaceholder);
    }

    // Bridge direct keyboard typing / Playwright .fill() with YYYY-MM-DD strings.
    const onStartInput = (event: Event) => {
      const value = (event.target as HTMLInputElement).value.trim();
      if (value === "" || ISO_DATE_RE.test(value)) {
        latestRef.current.onChange({ from: value, to: latestRef.current.to });
      }
    };
    const onEndInput = (event: Event) => {
      const value = (event.target as HTMLInputElement).value.trim();
      if (value === "" || ISO_DATE_RE.test(value)) {
        latestRef.current.onChange({ from: latestRef.current.from, to: value });
      }
    };
    startInput?.addEventListener("input", onStartInput);
    endInput?.addEventListener("input", onEndInput);
    return () => {
      startInput?.removeEventListener("input", onStartInput);
      endInput?.removeEventListener("input", onEndInput);
    };
  }, [startPlaceholder, endPlaceholder, startTestId, endTestId]);

  const pickerValue =
    from || to ? ([from || undefined, to || undefined] as [string, string]) : undefined;

  return (
    <div ref={wrapRef} className={cn("inline-flex min-w-0", className)}>
      <DatePicker.RangePicker
        value={pickerValue}
        format="YYYY-MM-DD"
        placeholder={[startPlaceholder, endPlaceholder]}
        allowClear
        editable
        style={{ width: 276 }}
        panelRender={(panel) => (
          <div className="max-w-[calc(100vw-24px)] overflow-x-auto">{panel}</div>
        )}
        onChange={(dateStrings) => {
          onChange({
            from: dateStrings?.[0] ?? "",
            to: dateStrings?.[1] ?? "",
          });
        }}
        onClear={() => onChange({ from: "", to: "" })}
      />
    </div>
  );
}
