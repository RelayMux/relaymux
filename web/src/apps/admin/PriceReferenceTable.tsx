import { Badge, Button, ModelVendorIcon, type SignalTone } from "@/components/ui";
import { formatMicroAmount } from "@/lib/api";
import { CurrencyConversionHint } from "./CurrencyConversionHint";
import type { AdminMessageKey } from "./i18n";
import type { ReferenceCatalogRow, ReferenceCatalogScope } from "./types-reference-sync";

const REFERENCE_PAGE_SIZE = 50;

function formatMultiplierPPM(ppm?: number): string {
  if (!ppm || !Number.isSafeInteger(ppm) || ppm <= 0) return "1×";
  const exact = BigInt(ppm);
  const whole = exact / 1_000_000n;
  const frac = (exact % 1_000_000n).toString().padStart(6, "0").replace(/0+$/, "");
  return `${whole}${frac ? `.${frac}` : ""}×`;
}

function referenceSourceLabel(
  sourceId: string | undefined,
  sourceLabel: string | undefined,
  ta: (key: AdminMessageKey) => string,
): string {
  const id = (sourceId || "").toLowerCase();
  const label = (sourceLabel || "").toLowerCase();
  if (id === "openai-standard" || label === "official") return ta("refSyncSourceOfficial");
  if (id === "litellm-discovery" || label === "litellm") return ta("refSyncSourceLiteLLM");
  if (id === "builtin-fallback" || label === "fallback") return ta("refSyncSourceFallback");
  return ta("refSyncSourceUnmatched");
}

function referenceSourceTone(sourceId: string | undefined, sourceLabel: string | undefined): SignalTone {
  const id = (sourceId || "").toLowerCase();
  const label = (sourceLabel || "").toLowerCase();
  if (id === "openai-standard" || label === "official") return "healthy";
  if (id === "litellm-discovery" || label === "litellm") return "accent";
  if (id === "builtin-fallback" || label === "fallback") return "warning";
  return "neutral";
}

function statusPresentation(status: string, pricingMode: string | undefined, ta: (key: AdminMessageKey) => string): {
  label: string;
  tone: SignalTone;
} {
  switch (status) {
    case "tripped":
    case "breaker_tripped":
      return { label: ta("refSyncStatusTripped"), tone: "warning" };
    case "error":
      return { label: ta("refSyncStatusError"), tone: "danger" };
    case "fallback":
      return { label: ta("refSyncStatusFallback"), tone: "warning" };
    case "unmatched":
      return { label: ta("refSyncStatusUnmatched"), tone: "neutral" };
    case "unchanged":
      return { label: ta("refSyncStatusUnchanged"), tone: "neutral" };
    case "following":
    case "follow_reference":
      return { label: ta("refSyncStatusFollowActive"), tone: "healthy" };
    case "fixed":
      return { label: ta("refSyncStatusFixedManual"), tone: "neutral" };
    case "active":
    case "normal":
      return pricingMode === "follow_reference"
        ? { label: ta("refSyncStatusFollowActive"), tone: "healthy" }
        : { label: ta("refSyncStatusNormal"), tone: "healthy" };
    default:
      return pricingMode === "follow_reference"
        ? { label: ta("refSyncStatusFollowActive"), tone: "healthy" }
        : { label: ta("refSyncStatusFixedManual"), tone: "neutral" };
  }
}

function fmtPrice(micro: number | undefined, currency: string): string {
  if (micro === undefined || !Number.isSafeInteger(micro)) return "—";
  if (micro === 0) return "—";
  return formatMicroAmount(micro, currency);
}

function ReferencePriceCell({
  row,
  fxRatePPM,
  ta,
}: {
  row: ReferenceCatalogRow;
  fxRatePPM: number;
  ta: (key: AdminMessageKey) => string;
}) {
  const cur = row.currency || "USD";
  const hasRef = Boolean(row.reference_model || row.source_id);
  if (!hasRef) return <span className="text-fg-3">—</span>;
  const input = row.input_micro_per_1m;
  const output = row.output_micro_per_1m;
  const cacheRead = row.cache_read_micro_per_1m;
  const cacheWrite = row.cache_write_micro_per_1m;
  return (
    <div className="space-y-0.5 text-xs tabular-mono">
      <div className="whitespace-nowrap text-fg">
        <span className="text-fg-2">{ta("priceReferenceInput")}</span> {formatMicroAmount(input, cur)}
        <span className="mx-1 text-fg-3">/</span>
        <span className="text-fg-2">{ta("priceReferenceOutput")}</span> {formatMicroAmount(output, cur)}
      </div>
      <div className="whitespace-nowrap text-fg-2">
        <span>{ta("priceReferenceCacheRead")}</span> {fmtPrice(cacheRead, cur)}
        <span className="mx-1 text-fg-3">/</span>
        <span>{ta("priceReferenceCacheWrite")}</span> {fmtPrice(cacheWrite, cur)}
      </div>
      <CurrencyConversionHint
        micro={input}
        baseCurrency={cur}
        fxRatePPM={fxRatePPM}
        prefix={`${ta("priceReferenceInput")} `}
        className="block"
      />
    </div>
  );
}

export function PriceReferenceTable({
  scope,
  rows,
  baseCurrency,
  fxRatePPM = 0,
  page,
  totalCount,
  serverPaginated = false,
  onPageChange,
  ta,
}: {
  scope: ReferenceCatalogScope;
  rows: ReferenceCatalogRow[];
  baseCurrency: string;
  fxRatePPM?: number;
  page: number;
  totalCount?: number;
  serverPaginated?: boolean;
  onPageChange: (next: number) => void;
  ta: (key: AdminMessageKey) => string;
}) {
  const total = totalCount ?? rows.length;
  const maxPage = Math.max(0, Math.ceil(total / REFERENCE_PAGE_SIZE) - 1);
  const safePage = Math.min(page, maxPage);
  const offset = safePage * REFERENCE_PAGE_SIZE;
  const pageRows = serverPaginated ? rows : rows.slice(offset, offset + REFERENCE_PAGE_SIZE);

  if (total === 0) {
    return (
      <div className="rounded-lg border border-border bg-surface px-4 py-8 text-center text-sm text-fg-2">
        {ta(scope === "active" ? "refSyncEmptyActive" : "refSyncEmptyAll")}
      </div>
    );
  }

  return (
    <div className="space-y-3">
      <div className="overflow-x-auto rounded-lg border border-border">
        {scope === "active" ? (
          <table className="w-full min-w-[780px] text-left text-sm" data-testid="price-ref-table-active">
            <thead className="border-b border-border bg-surface text-xs text-fg-2">
              <tr>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColModel")}</th>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColBenchmark")}</th>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColSource")}</th>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColReference")}</th>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColStorefront")}</th>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColStatus")}</th>
              </tr>
            </thead>
            <tbody>
              {pageRows.map((row, idx) => {
                const mode = row.pricing_mode ?? row.reference_pricing?.pricing_mode;
                const mult = row.multiplier_ppm ?? row.reference_pricing?.multiplier_ppm;
                const status = statusPresentation(row.status, mode, ta);
                const storeCur = baseCurrency || row.currency || "USD";
                const modelId = row.model_id || row.reference_model || `row-${idx}`;
                return (
                  <tr
                    key={`${modelId}-${idx}`}
                    data-testid="price-ref-row"
                    data-model-id={row.model_id}
                    className="border-b border-border last:border-b-0 align-top hover:bg-hover/40"
                  >
                    <th scope="row" className="max-w-[190px] px-3 py-2.5 font-medium">
                      <div className="flex min-w-0 items-center gap-2">
                        <ModelVendorIcon modelId={modelId} displayName={row.display_name} size="sm" />
                        <div className="min-w-0">
                          <div className="truncate text-fg tabular-mono" title={modelId}>{modelId}</div>
                          {row.display_name && row.display_name !== modelId ? (
                            <div className="truncate text-xs font-normal text-fg-2">{row.display_name}</div>
                          ) : null}
                        </div>
                      </div>
                    </th>
                    <td className="max-w-[170px] px-3 py-2.5 text-xs">
                      <div className="truncate font-medium text-fg tabular-mono" title={row.reference_model}>
                        {row.reference_model || "—"}
                      </div>
                      {row.vendor ? <div className="text-fg-2">{row.vendor}</div> : null}
                    </td>
                    <td className="px-3 py-2.5">
                      <Badge tone={referenceSourceTone(row.source_id, row.source_label)} className="whitespace-nowrap">
                        {referenceSourceLabel(row.source_id, row.source_label, ta)}
                      </Badge>
                    </td>
                    <td className="px-3 py-2.5">
                      <ReferencePriceCell row={row} fxRatePPM={fxRatePPM} ta={ta} />
                    </td>
                    <td className="px-3 py-2.5 text-xs tabular-mono">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="whitespace-nowrap text-fg">
                          {formatMicroAmount(row.storefront_input_micro_per_1m ?? 0, storeCur)}
                          <span className="mx-1 text-fg-3">/</span>
                          {formatMicroAmount(row.storefront_output_micro_per_1m ?? 0, storeCur)}
                        </span>
                        {mode === "follow_reference" ? (
                          <Badge tone="accent" className="tabular-mono">
                            {formatMultiplierPPM(mult)}
                          </Badge>
                        ) : null}
                      </div>
                      <CurrencyConversionHint
                        micro={row.storefront_input_micro_per_1m ?? 0}
                        baseCurrency={storeCur}
                        fxRatePPM={fxRatePPM}
                        className="mt-0.5 block"
                      />
                    </td>
                    <td className="px-3 py-2.5">
                      <Badge tone={status.tone} className="whitespace-nowrap">{status.label}</Badge>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        ) : (
          <table className="w-full min-w-[640px] text-left text-sm" data-testid="price-ref-table-all">
            <thead className="border-b border-border bg-surface text-xs text-fg-2">
              <tr>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColBenchmark")}</th>
                <th scope="col" className="px-3 py-2 font-medium">{ta("providerLabel")}</th>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColSource")}</th>
                <th scope="col" className="px-3 py-2 font-medium">{ta("refSyncColReference")}</th>
              </tr>
            </thead>
            <tbody>
              {pageRows.map((row, idx) => {
                const refId = row.reference_model || row.model_id || `bench-${idx}`;
                return (
                  <tr
                    key={`${row.source_id ?? ""}-${refId}-${idx}`}
                    data-testid="price-ref-row"
                    className="border-b border-border last:border-b-0 align-top hover:bg-hover/40"
                  >
                    <th scope="row" className="max-w-[220px] px-3 py-2.5 font-medium">
                      <div className="flex min-w-0 items-center gap-2">
                        <ModelVendorIcon modelId={refId} size="sm" />
                        <span className="truncate text-fg tabular-mono" title={refId}>{refId}</span>
                      </div>
                    </th>
                    <td className="px-3 py-2.5 text-xs text-fg-2">{row.vendor || "—"}</td>
                    <td className="px-3 py-2.5">
                      <Badge tone={referenceSourceTone(row.source_id, row.source_label)} className="whitespace-nowrap">
                        {referenceSourceLabel(row.source_id, row.source_label, ta)}
                      </Badge>
                    </td>
                    <td className="px-3 py-2.5">
                      <ReferencePriceCell row={row} fxRatePPM={fxRatePPM} ta={ta} />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </div>

      {total > REFERENCE_PAGE_SIZE ? (
        <div className="flex items-center justify-between gap-3 text-xs text-fg-2 tabular-mono">
          <Button
            type="button"
            size="sm"
            variant="secondary"
            disabled={safePage === 0}
            onClick={() => onPageChange(Math.max(0, safePage - 1))}
          >
            {ta("priceReferencePrevious")}
          </Button>
          <span>
            {offset + 1}–{Math.min(offset + pageRows.length, total)} / {total}
          </span>
          <Button
            type="button"
            size="sm"
            variant="secondary"
            disabled={offset + REFERENCE_PAGE_SIZE >= total}
            onClick={() => onPageChange(safePage + 1)}
          >
            {ta("priceReferenceNext")}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
