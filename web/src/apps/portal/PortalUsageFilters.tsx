import { CalendarDays, ChevronDown, ChevronUp } from "lucide-react";
import { useState } from "react";
import { Button, Input, Panel } from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { UsageTimeFilter } from "@/components/ui/usage-time-filter";
import { useI18n } from "@/i18n";
import { usePortalUsageText } from "@/i18n/portal-usage";
import type { UsageWindow } from "@/lib/usage-trend";
import type { PortalApiKey } from "./types";

const USAGE_PRESETS = [1, 7, 30, 90];
const ALL_API_KEYS = "all";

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
}) {
  const { t } = useI18n();
  const tu = usePortalUsageText();
  const [calendarOpen, setCalendarOpen] = useState(false);

  return (
    <Panel className="min-w-0" bodyPadding="default">
      <div className="space-y-4">
        <UsageTimeFilter
          value={usageWindow}
          onChange={onWindowChange}
          prefix="portal-usage"
          daysOptions={USAGE_PRESETS}
        />

        <div className="border-t border-arco-border-2 pt-3">
          <Button
            size="sm"
            variant="ghost"
            onClick={() => setCalendarOpen((open) => !open)}
            aria-expanded={calendarOpen}
            aria-controls="portal-usage-calendar-panel"
            data-testid="portal-usage-calendar-toggle"
          >
            <CalendarDays className="h-3.5 w-3.5" />
            <span>{tu("portalUsage.calendarToggle")}</span>
            {calendarOpen ? (
              <ChevronUp className="h-3.5 w-3.5" />
            ) : (
              <ChevronDown className="h-3.5 w-3.5" />
            )}
          </Button>
          {calendarOpen ? (
            <div id="portal-usage-calendar-panel" className="mt-3 space-y-2">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:max-w-2xl">
                <Input
                  id="portal-usage-date-from"
                  type="date"
                  label={tu("portalUsage.dateFromUtc")}
                  data-testid="portal-usage-date-from"
                  value={dateFrom}
                  onChange={(e) => onDateOnlyChange(e.target.value, dateTo)}
                  className="tabular-mono"
                  containerClassName="min-w-0"
                />
                <Input
                  id="portal-usage-date-to"
                  type="date"
                  label={tu("portalUsage.dateToUtc")}
                  data-testid="portal-usage-date-to"
                  value={dateTo}
                  onChange={(e) => onDateOnlyChange(dateFrom, e.target.value)}
                  className="tabular-mono"
                  containerClassName="min-w-0"
                />
              </div>
              <p className="text-[12px] text-arco-text-3">{tu("portalUsage.dateOnlyHint")}</p>
            </div>
          ) : null}
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Select
            id="portal-usage-status"
            label={t("portal.usageStatus")}
            value={status}
            onChange={(value) => onStatusChange(String(value))}
            className="w-full min-w-0"
          >
            <SelectOption value="all">{t("portal.usageAll")}</SelectOption>
            <SelectOption value="ok">{t("portal.usageOk")}</SelectOption>
            <SelectOption value="error">{t("portal.usageErrors")}</SelectOption>
          </Select>
          <Select
            id="portal-usage-key"
            label={t("portal.usageApiKey")}
            value={apiKeyId || ALL_API_KEYS}
            onChange={(value) =>
              onApiKeyChange(String(value) === ALL_API_KEYS ? "" : String(value))
            }
            className="w-full min-w-0"
          >
            <SelectOption value={ALL_API_KEYS}>{t("common.all")}</SelectOption>
            {keys.map((key) => (
              <SelectOption key={key.id} value={key.id}>
                {`${key.name} (${key.key_prefix})`}
              </SelectOption>
            ))}
          </Select>
          <Input
            id="portal-usage-model"
            label={t("portal.usageModel")}
            value={model}
            onChange={(e) => onModelChange(e.target.value)}
            placeholder={t("portal.usageModelPlaceholder")}
            className="tabular-mono"
            containerClassName="min-w-0"
          />
        </div>
      </div>
    </Panel>
  );
}
