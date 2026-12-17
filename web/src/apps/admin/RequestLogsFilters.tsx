import { Button, Input } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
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
  userId,
  onUserIdChange,
  modelId,
  onModelIdChange,
  providerId,
  onProviderIdChange,
  errorCode,
  onErrorCodeChange,
}: {
  ta: (key: AdminMessageKey) => string;
  range: LogsRangeState;
  onDays: (days: number) => void;
  onDateFrom: (value: string) => void;
  onDateTo: (value: string) => void;
  onTimeFrom: (value: string) => void;
  onTimeTo: (value: string) => void;
  onClearRange: () => void;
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
}) {
  const customRange = hasRangeSelection(range);
  const summary = logsRangeSummary(range);

  return (
    <form className="min-w-0" onSubmit={(event) => event.preventDefault()}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div className="flex min-w-0 flex-wrap items-end gap-3">
            <div className="flex min-w-0 flex-col gap-1.5">
              <span
                id="logs-days-label"
                className="text-[14px] leading-[1.5715] text-arco-text-2"
              >
                {ta("logsDays")}
              </span>
              <div
                role="group"
                aria-labelledby="logs-days-label"
                className="flex flex-wrap items-center gap-2"
              >
                {LOG_DAY_PRESETS.map((d) => (
                  <Button
                    key={d}
                    variant={!customRange && range.days === d ? "primary" : "secondary"}
                    aria-pressed={!customRange && range.days === d}
                    onClick={() => onDays(d)}
                  >
                    {ta("dayShort").replace("{d}", String(d))}
                  </Button>
                ))}
              </div>
            </div>

            <div className="w-full min-w-0 sm:w-[180px]">
              <Select
                id="logs-status-filter"
                label={ta("logsStatus")}
                className="w-full min-w-0"
                value={status}
                onChange={(value) => onStatusChange(String(value))}
              >
                <SelectOption value="all">{ta("logsAll")}</SelectOption>
                <SelectOption value="ok">{ta("logsOk")}</SelectOption>
                <SelectOption value="error">{ta("logsError")}</SelectOption>
              </Select>
            </div>
          </div>

          {customRange ? (
            <Button variant="ghost" className="ml-auto" onClick={onClearRange}>
              {ta("logsDateClear")}
            </Button>
          ) : null}
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
          <Input
            id="logs-date-from"
            type="date"
            label={ta("logsDateFromUtc")}
            data-testid="logs-date-from"
            value={range.dateFrom}
            onChange={(e) => onDateFrom(e.target.value)}
            containerClassName="min-w-0"
          />
          <Input
            id="logs-date-to"
            type="date"
            label={ta("logsDateToUtc")}
            data-testid="logs-date-to"
            value={range.dateTo}
            onChange={(e) => onDateTo(e.target.value)}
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
          <Input
            label={ta("logsUserId")}
            value={userId}
            onChange={(e) => onUserIdChange(e.target.value)}
            placeholder={ta("logsUserIdPlaceholder")}
            className="font-mono tabular-nums"
            containerClassName="min-w-0"
          />
          <Input
            label={ta("logsModelId")}
            value={modelId}
            onChange={(e) => onModelIdChange(e.target.value)}
            placeholder={ta("logsModelIdPlaceholder")}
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
        </div>

        {customRange && summary ? (
          <div
            data-testid="logs-active-range"
            className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1 rounded-arco-medium bg-arco-fill-1 px-3 py-2 text-[12px] text-arco-text-2"
          >
            <span className="font-medium">{ta("logsActiveRange")}</span>
            <span className="min-w-0 break-all font-mono tabular-nums text-arco-text-1">
              {summary}
            </span>
          </div>
        ) : null}

        <p className="text-[12px] leading-5 text-arco-text-3">{ta("logsTimeStepHint")}</p>
      </div>
    </form>
  );
}
