import { CalendarDays, ChevronDown, ChevronUp } from "lucide-react";
import { useState } from "react";
import { Button, DateRangePicker, Input, Panel } from "@/components/ui";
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
              <DateRangePicker
                from={dateFrom}
                to={dateTo}
                onChange={({ from, to }) => onDateOnlyChange(from, to)}
                startPlaceholder={tu("portalUsage.dateFromUtc")}
                endPlaceholder={tu("portalUsage.dateToUtc")}
                startTestId="portal-usage-date-from"
                endTestId="portal-usage-date-to"
              />
              <p className="text-[12px] text-arco-text-3">{tu("portalUsage.dateOnlyHint")}</p>
            </div>
          ) : null}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="w-[140px] shrink-0">
            <Select
              id="portal-usage-status"
              aria-label={t("portal.usageStatus")}
              value={status}
              onChange={(value) => onStatusChange(String(value))}
              className="w-full min-w-0"
            >
              <SelectOption value="all">{t("portal.usageAll")}</SelectOption>
              <SelectOption value="ok">{t("portal.usageOk")}</SelectOption>
              <SelectOption value="error">{t("portal.usageErrors")}</SelectOption>
            </Select>
          </div>
          <div className="w-[200px] shrink-0">
            <Select
              id="portal-usage-key"
              aria-label={t("portal.usageApiKey")}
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
          </div>
          <div className="w-[220px] shrink-0">
            <Input
              id="portal-usage-model"
              aria-label={t("portal.usageModel")}
              value={model}
              onChange={(e) => onModelChange(e.target.value)}
              placeholder={t("portal.usageModelPlaceholder")}
              className="text-[13px]"
              containerClassName="min-w-0"
            />
          </div>
        </div>
      </div>
    </Panel>
  );
}
