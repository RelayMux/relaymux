import { Button, Input, Panel } from "@/components/ui";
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
    <Panel className="p-4 md:p-5">
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <div className="col-span-2 flex min-w-0 flex-col gap-1.5 md:col-span-1">
          <span className="text-[12px] font-medium text-secondary">{ta("logsDays")}</span>
          <div className="flex flex-wrap items-center gap-1">
            {LOG_DAY_PRESETS.map((d) => (
              <Button
                key={d}
                size="sm"
                variant={!customRange && range.days === d ? "primary" : "secondary"}
                onClick={() => onDays(d)}
              >
                {ta("dayShort").replace("{d}", String(d))}
              </Button>
            ))}
            {customRange ? (
              <Button size="sm" variant="ghost" onClick={onClearRange}>
                {ta("logsDateClear")}
              </Button>
            ) : null}
          </div>
        </div>

        <div className="col-span-2 flex min-w-0 flex-col gap-1.5 md:col-span-1">
          <label htmlFor="logs-status-filter" className="text-[12px] font-medium text-secondary">
            {ta("logsStatus")}
          </label>
          <select
            id="logs-status-filter"
            value={status}
            onChange={(e) => onStatusChange(e.target.value)}
            className="h-9 w-full rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="all">{ta("logsAll")}</option>
            <option value="ok">{ta("logsOk")}</option>
            <option value="error">{ta("logsError")}</option>
          </select>
        </div>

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
          className="tabular-mono"
          containerClassName="min-w-0"
        />
        <Input
          label={ta("logsModelId")}
          value={modelId}
          onChange={(e) => onModelIdChange(e.target.value)}
          placeholder={ta("logsModelIdPlaceholder")}
          className="tabular-mono"
          containerClassName="min-w-0"
        />
        <Input
          label={ta("logsProviderId")}
          value={providerId}
          onChange={(e) => onProviderIdChange(e.target.value)}
          placeholder={ta("logsProviderIdPlaceholder")}
          className="tabular-mono"
          containerClassName="min-w-0"
        />
        <Input
          label={ta("logsErrorCode")}
          value={errorCode}
          onChange={(e) => onErrorCodeChange(e.target.value)}
          placeholder={ta("logsErrorCodePlaceholder")}
          className="tabular-mono"
          containerClassName="min-w-0"
        />
      </div>

      {customRange && summary ? (
        <div
          data-testid="logs-active-range"
          className="mt-3 flex min-w-0 flex-col gap-1 border-t border-hairline pt-3 text-[12px] text-secondary"
        >
          <span className="font-medium">{ta("logsActiveRange")}</span>
          <span className="min-w-0 break-all text-primary tabular-mono">{summary}</span>
        </div>
      ) : null}
      <p className="mt-2 text-[12px] leading-4 text-tertiary">{ta("logsTimeStepHint")}</p>
    </Panel>
  );
}
