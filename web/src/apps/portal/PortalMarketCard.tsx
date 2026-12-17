import { Eye } from "lucide-react";
import { Badge, Button, Panel } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useMarketText } from "@/i18n/market";
import { CopyModelIdButton } from "./PortalMarketCopy";
import { MarketHealthCard } from "./PortalMarketHealth";
import { MarketPrice } from "./PortalMarketPrice";
import {
  modalityLabel,
  type MarketModelMetric,
  type PriceUnit,
} from "./PortalMarketUtils";
import type { PortalModelItem } from "./types";

export interface PortalMarketCardProps {
  model: PortalModelItem;
  currency: string;
  unit: PriceUnit;
  metric?: MarketModelMetric;
  onDetails: (model: PortalModelItem) => void;
}

export function PortalMarketCard({
  model,
  currency,
  unit,
  metric,
  onDetails,
}: PortalMarketCardProps) {
  const { t } = useI18n();
  const mtx = useMarketText();
  const displayName = model.display_name || model.id;

  return (
    <Panel
      className="flex h-full min-w-0 flex-col"
      bodyPadding="default"
      bodyStyle={{ display: "flex", flexDirection: "column", flex: 1 }}
    >
      <div className="flex min-w-0 flex-1 flex-col gap-3">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <h3 className="m-0 break-words text-[16px] font-semibold text-arco-text-1">{displayName}</h3>
            <div className="mt-1 flex flex-wrap items-center gap-1">
              <span className="break-all text-[12px] text-arco-text-2 tabular-mono">{model.id}</span>
              <CopyModelIdButton modelId={model.id} />
            </div>
          </div>
          <Badge tone={model.available ? "healthy" : "warning"} className="shrink-0 text-[12px]">
            {model.available ? t("portal.available") : t("portal.restricted")}
          </Badge>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Badge className="text-[12px]">{modalityLabel(model.modality, mtx)}</Badge>
        </div>

        <div>
          <div className="text-[12px] font-medium text-arco-text-2">
            {t("portal.price")} ({currency || t("portal.credits")})
          </div>
          <div className="mt-1 text-[14px] text-arco-text-1">
            <MarketPrice model={model} currency={currency} unit={unit} align="left" />
          </div>
        </div>

        <div>
          <div className="mb-1.5 text-[12px] font-medium text-arco-text-2">
            {mtx("market.metricsTitle")}
          </div>
          <MarketHealthCard metric={metric} modelId={model.id} />
        </div>

        <div className="mt-auto flex justify-end pt-1">
          <Button
            type="button"
            variant="secondary"
            size="sm"
            data-testid="portal-model-detail"
            aria-haspopup="dialog"
            aria-label={mtx("market.viewDetailsAria").replace("{model}", model.id)}
            onClick={() => onDetails(model)}
          >
            <Eye className="h-3.5 w-3.5" />
            <span>{mtx("market.details")}</span>
          </Button>
        </div>
      </div>
    </Panel>
  );
}
