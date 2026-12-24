import { ChevronDown, RefreshCw, RotateCcw, SlidersHorizontal } from "lucide-react";
import { useState } from "react";
import { Button, DateRangePicker, Input } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { sourceLabels } from "./requestLogFormat";
import type { AdminMessageKey } from "./i18n";
import {
  hasRangeSelection,
  logsRangeSummary,
  type LogsRangeState,
} from "./requestLogsTime";

export const LOG_DAY_PRESETS = [1, 7, 30, 90] as const;

export function RequestLogsFilters({
  ta,
  range,
  onDays,
  onDateFrom,
  onDateTo,
  onTimeFrom,
  onTimeTo,
  onClearRange,
  status,
  onStatusChange,
  source,
  onSourceChange,
  userId,
  onUserIdChange,
  modelId,
  onModelIdChange,
  providerId,
  onProviderIdChange,
  errorCode,
  onErrorCodeChange,
  loading,
  hasActiveFilters,
  onRefresh,
  onReset,
}: {
  ta: (key: AdminMessageKey) => string;
  range: LogsRangeState;
  onDays: (days: number) => void;
  onDateFrom: (value: string) => void;
  onDateTo: (value: string) => void;
  onTimeFrom: (value: string) => void;
  onTimeTo: (value: string) => void;
  onClearRange: () => void;
  source: string;
  onSourceChange: (value: string) => void;
  status: string;
  onStatusChange: (value: string) => void;
  userId: string;
  onUserIdChange: (value: string) => void;
  modelId: string;
  onModelIdChange: (value: string) => void;
  providerId: string;
  onProviderIdChange: (value: string) => void;
  errorCode: string;
  onErrorCodeChange: (value: string) => void;
  loading: boolean;
  hasActiveFilters: boolean;
  onRefresh: () => void;
  onReset: () => void;
}) {
  const { t } = useI18n();
  const customRange = hasRangeSelection(range);
  const summary = logsRangeSummary(range);
  const advancedCount = [
    userId.trim(),
    providerId.trim(),
    errorCode.trim(),
    range.timeFrom.trim(),
    range.timeTo.trim(),
  ].filter(Boolean).length;
  const [showAdvanced, setShowAdvanced] = useState(advancedCount > 0);
  const advancedOpen = showAdvanced || advancedCount > 0;

  return (
    <form className="min-w-0 space-y-2.5" onSubmit={(event) => event.preventDefault()}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <div
            role="group"
            aria-label={ta("logsDays")}
            className="inline-flex h-8 items-center rounded-md bg-hover p-0.5"
          >
            {LOG_DAY_PRESETS.map((d) => {
              const active = !customRange && range.days === d;
              return (
                <button
                  key={d}
                  type="button"
                  aria-pressed={active}
                  onClick={() => onDays(d)}
                  className={cn(
                    "h-7 cursor-pointer rounded-sm border-0 px-2.5 text-[12px] leading-none transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary",
                    active
                      ? "bg-card font-medium text-fg"
                      : "bg-transparent text-fg-2 hover:text-fg",
                  )}
                >
                  {ta("dayShort").replace("{d}", String(d))}
                </button>
              );
            })}
          </div>

          <div className="w-[108px] shrink-0">
            <Select
              id="logs-status-filter"
              aria-label={ta("logsStatus")}
              className="w-full min-w-0"
              value={status}
              onChange={(value) => onStatusChange(String(value))}
            >
              <SelectOption value="all">{ta("logsAll")}</SelectOption>
              <SelectOption value="ok">{ta("logsOk")}</SelectOption>
              <SelectOption value="error">{ta("logsError")}</SelectOption>
            </Select>
          </div>

          <div className="w-[164px] shrink-0">
            <Select
              id="logs-session-filter"
              aria-label={ta("logsSessionSource")}
              className="w-full min-w-0"
              value={source}
              onChange={onSourceChange}
            >
              <SelectOption value="all">{ta("logsSessionAll")}</SelectOption>
              {Object.entries(sourceLabels).map(([value, label]) => (
                <SelectOption key={value} value={value}>{ta(label)}</SelectOption>
              ))}
            </Select>
          </div>

          <div className="w-[168px] shrink-0">
            <Input
              aria-label={ta("logsModelId")}
              value={modelId}
              onChange={(e) => onModelIdChange(e.target.value)}
              placeholder={ta("logsModelId")}
              className="font-mono text-[13px] tabular-nums"
              containerClassName="min-w-0"
            />
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <DateRangePicker
              from={range.dateFrom}
              to={range.dateTo}
              onChange={({ from, to }) => {
                if (from !== range.dateFrom) onDateFrom(from);
                if (to !== range.dateTo) onDateTo(to);
              }}
              startPlaceholder={ta("logsDateFromUtc")}
              endPlaceholder={ta("logsDateToUtc")}
              startTestId="logs-date-from"
              endTestId="logs-date-to"
            />
            {customRange ? (
              <Button
                size="sm"
                variant="ghost"
                className="h-8 px-2 text-[12px]"
                onClick={onClearRange}
              >
                {ta("logsDateClear")}
              </Button>
            ) : null}
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          <Button
            size="default"
            variant="ghost"
            className="h-8 px-2.5 text-[13px] text-fg-2"
            aria-expanded={advancedOpen}
            onClick={() => setShowAdvanced((prev) => !prev)}
          >
            <SlidersHorizontal className="h-3.5 w-3.5" />
            <span>{t("common.filters")}</span>
            {advancedCount > 0 ? (
              <span className="inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary-soft px-1 text-[12px] font-medium text-primary">
                {advancedCount}
              </span>
            ) : null}
            <ChevronDown
              className={cn(
                "h-3.5 w-3.5 transition-transform",
                advancedOpen ? "rotate-180" : undefined,
              )}
            />
          </Button>
          {hasActiveFilters ? (
            <Button
              size="default"
              variant="ghost"
              className="h-8 px-2.5 text-[13px] text-fg-2"
              data-testid="table-reset-filters"
              onClick={onReset}
            >
              <RotateCcw className="h-3.5 w-3.5" />
              <span>{t("table.resetFilters")}</span>
            </Button>
          ) : null}
          <Button
            size="default"
            variant="primary"
            loading={loading}
            className="h-8 px-3 text-[13px]"
            onClick={onRefresh}
          >
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{ta("refresh")}</span>
          </Button>
        </div>
      </div>

      {advancedOpen ? (
        <div className="grid grid-cols-1 gap-3 rounded-xl bg-surface p-3.5 sm:grid-cols-2 lg:grid-cols-5">
          <Input
            label={ta("logsUserId")}
            value={userId}
            onChange={(e) => onUserIdChange(e.target.value)}
            placeholder={ta("logsUserIdPlaceholder")}
            className="font-mono tabular-nums"
            containerClassName="min-w-0"
          />
          <Input
            label={ta("logsProviderId")}
            value={providerId}
            onChange={(e) => onProviderIdChange(e.target.value)}
            placeholder={ta("logsProviderIdPlaceholder")}
            className="font-mono tabular-nums"
            containerClassName="min-w-0"
          />
          <Input
            label={ta("logsErrorCode")}
            value={errorCode}
            onChange={(e) => onErrorCodeChange(e.target.value)}
            placeholder={ta("logsErrorCodePlaceholder")}
            className="font-mono tabular-nums"
            containerClassName="min-w-0"
          />
          <Input
            id="logs-time-from"
            type="time"
            step={1}
            label={ta("logsTimeFromUtc")}
            data-testid="logs-time-from"
            value={range.timeFrom}
            onChange={(e) => onTimeFrom(e.target.value)}
            containerClassName="min-w-0"
          />
          <Input
            id="logs-time-to"
            type="time"
            step={1}
            label={ta("logsTimeToUtc")}
            data-testid="logs-time-to"
            value={range.timeTo}
            onChange={(e) => onTimeTo(e.target.value)}
            containerClassName="min-w-0"
          />
        </div>
      ) : null}

      {customRange && summary ? (
        <div
          data-testid="logs-active-range"
          className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1 rounded-md bg-surface px-3 py-1.5 text-[12px] text-fg-2"
        >
          <span className="font-medium">{ta("logsActiveRange")}</span>
          <span className="min-w-0 break-all font-mono tabular-nums text-fg">
            {summary}
          </span>
        </div>
      ) : null}
    </form>
  );
}
