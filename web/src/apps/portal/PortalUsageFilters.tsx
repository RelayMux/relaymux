import { Download, RefreshCw } from "lucide-react";
import { Button, Input, Panel } from "@/components/ui";
import { UsageTimeFilter } from "@/components/ui/usage-time-filter";
import { useI18n } from "@/i18n";
import { usePortalUsageText } from "@/i18n/portal-usage";
import type { UsageWindow } from "@/lib/usage-trend";
import type { PortalApiKey } from "./types";

const USAGE_PRESETS = [1, 7, 30, 90];

export function PortalUsageFilters({
  usageWindow,
  onWindowChange,
  dateFrom,
  dateTo,
  onDateOnlyChange,
  model,
  onModelChange,
  status,
  onStatusChange,
  apiKeyId,
  onApiKeyChange,
  keys,
  loading,
  onRefresh,
  onExport,
}: {
  usageWindow: UsageWindow;
  onWindowChange: (next: UsageWindow) => void;
  dateFrom: string;
  dateTo: string;
  onDateOnlyChange: (nextFrom: string, nextTo: string) => void;
  model: string;
  onModelChange: (value: string) => void;
  status: string;
  onStatusChange: (value: string) => void;
  apiKeyId: string;
  onApiKeyChange: (value: string) => void;
  keys: PortalApiKey[];
  loading: boolean;
  onRefresh: () => void;
  onExport: () => void;
}) {
  const { t } = useI18n();
  const tu = usePortalUsageText();

  return (
    <Panel className="space-y-4 p-5">
      <UsageTimeFilter
        value={usageWindow}
        onChange={onWindowChange}
        prefix="portal-usage"
        daysOptions={USAGE_PRESETS}
      />
      <details className="min-w-0">
        <summary
          data-testid="portal-usage-calendar-toggle"
          className="w-fit cursor-pointer text-[12px] font-medium text-secondary hover:text-primary"
        >
          {tu("portalUsage.calendarToggle")}
        </summary>
        <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Input
            id="portal-usage-date-from"
            type="date"
            label={tu("portalUsage.dateFromUtc")}
            data-testid="portal-usage-date-from"
            value={dateFrom}
            onChange={(e) => onDateOnlyChange(e.target.value, dateTo)}
            className="tabular-mono"
          />
          <Input
            id="portal-usage-date-to"
            type="date"
            label={tu("portalUsage.dateToUtc")}
            data-testid="portal-usage-date-to"
            value={dateTo}
            onChange={(e) => onDateOnlyChange(dateFrom, e.target.value)}
            className="tabular-mono"
          />
        </div>
        <p className="mt-2 text-[12px] text-tertiary">{tu("portalUsage.dateOnlyHint")}</p>
      </details>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <div className="flex min-w-0 flex-col gap-1.5">
          <label htmlFor="portal-usage-status" className="text-[12px] font-medium text-secondary">
            {t("portal.usageStatus")}
          </label>
          <select
            id="portal-usage-status"
            value={status}
            onChange={(e) => onStatusChange(e.target.value)}
            className="h-9 w-full min-w-0 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="all">{t("portal.usageAll")}</option>
            <option value="ok">{t("portal.usageOk")}</option>
            <option value="error">{t("portal.usageErrors")}</option>
          </select>
        </div>
        <div className="flex min-w-0 flex-col gap-1.5">
          <label htmlFor="portal-usage-key" className="text-[12px] font-medium text-secondary">
            {t("portal.usageApiKey")}
          </label>
          <select
            id="portal-usage-key"
            value={apiKeyId}
            onChange={(e) => onApiKeyChange(e.target.value)}
            className="h-9 w-full min-w-0 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
          >
            <option value="">{t("common.all")}</option>
            {keys.map((key) => (
              <option key={key.id} value={key.id}>
                {key.name} ({key.key_prefix})
              </option>
            ))}
          </select>
        </div>
        <Input
          id="portal-usage-model"
          label={t("portal.usageModel")}
          value={model}
          onChange={(e) => onModelChange(e.target.value)}
          placeholder={t("portal.usageModelPlaceholder")}
          className="tabular-mono"
          containerClassName="min-w-0"
        />
        <div className="flex flex-wrap items-end gap-2">
          <Button variant="secondary" loading={loading} onClick={onRefresh}>
            <RefreshCw className="h-3.5 w-3.5" />
            <span>{t("portal.refresh")}</span>
          </Button>
          <Button variant="secondary" onClick={onExport} data-testid="portal-usage-export">
            <Download className="h-3.5 w-3.5" />
            <span>{t("portal.usageExportCsv")}</span>
          </Button>
        </div>
      </div>
    </Panel>
  );
}
