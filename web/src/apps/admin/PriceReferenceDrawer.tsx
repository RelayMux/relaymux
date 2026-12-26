import { RefreshCw, Search } from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Badge,
  Button,
  Drawer,
  Input,
  RadioGroup,
  RadioGroupItem,
  Select,
  SelectOption,
  Switch,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from "@/components/ui";
import { useI18n } from "@/i18n";
import { apiRequest } from "@/lib/api";
import type { AdminMessageKey } from "./i18n";
import { PriceReferenceAuditTab } from "./PriceReferenceAuditTab";
import { PriceReferenceBreakerBanner } from "./PriceReferenceBreakerBanner";
import { PriceReferenceTable } from "./PriceReferenceTable";
import type {
  ReferenceCatalogResponse,
  ReferenceCatalogScope,
  ReferenceSourceSummary,
  ReferenceSyncAllResponse,
} from "./types-reference-sync";

const apiPath = "/api/v1/admin/price-reference";
const CATALOG_PAGE_SIZE = 50;

type CatalogPayload = ReferenceCatalogResponse & {
  total?: number;
  offset?: number;
  limit?: number;
  base_currency?: string;
};

export function PriceReferenceDrawer({
  onClose,
  onCatalogChanged,
  baseCurrency = "",
  fxRatePPM = 0,
  ta,
}: {
  onClose: () => void;
  onCatalogChanged?: () => Promise<void> | void;
  baseCurrency?: string;
  fxRatePPM?: number;
  ta: (key: AdminMessageKey) => string;
}) {
  const { locale } = useI18n();
  const [tab, setTab] = useState("catalog");
  const [scope, setScope] = useState<ReferenceCatalogScope>("active");
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [sourceFilter, setSourceFilter] = useState("");
  const [vendorFilter, setVendorFilter] = useState("");
  const [page, setPage] = useState(0);
  const [catalog, setCatalog] = useState<CatalogPayload | null>(null);
  const [knownVendors, setKnownVendors] = useState<string[]>([]);
  const [sources, setSources] = useState<ReferenceSourceSummary[]>([]);
  const [autoSyncEnabled, setAutoSyncEnabled] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [error, setError] = useState("");
  const [statusMsg, setStatusMsg] = useState("");
  const loadSeq = useRef(0);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQuery(query.trim());
      setPage(0);
    }, 180);
    return () => window.clearTimeout(timer);
  }, [query]);

  const loadCatalog = useCallback(async () => {
    const seq = ++loadSeq.current;
    const qs = new URLSearchParams({
      scope,
      q: debouncedQuery,
      source: sourceFilter,
    });
    if (scope === "all") {
      qs.set("offset", String(page * CATALOG_PAGE_SIZE));
      qs.set("limit", String(CATALOG_PAGE_SIZE));
      if (vendorFilter) qs.set("vendor", vendorFilter);
    }
    const res = await apiRequest<CatalogPayload>(`${apiPath}/catalog?${qs}`);
    if (loadSeq.current !== seq) return;
    setCatalog(res);
    setSources(res.sources ?? []);
    setAutoSyncEnabled(Boolean(res.auto_sync_enabled));
    if (scope === "all") {
      const nextVendors = (res.rows ?? [])
        .map((row) => row.vendor)
        .filter((v): v is string => Boolean(v));
      if (nextVendors.length > 0) {
        setKnownVendors((prev) => {
          const merged = new Set(prev);
          let changed = false;
          for (const v of nextVendors) {
            if (!merged.has(v)) {
              merged.add(v);
              changed = true;
            }
          }
          return changed ? [...merged].sort() : prev;
        });
      }
    }
  }, [scope, debouncedQuery, sourceFilter, page, vendorFilter]);

  useEffect(() => {
    void loadCatalog()
      .then(() => setError(""))
      .catch((e: unknown) => setError(e instanceof Error ? e.message : ta("commerceLoadFailed")))
      .finally(() => setLoaded(true));
  }, [loadCatalog, ta]);

  async function mutate(action: () => Promise<unknown>, notifyCatalog = false) {
    setBusy(true);
    setError("");
    try {
      await action();
      if (notifyCatalog) await onCatalogChanged?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : ta("commerceLoadFailed"));
    }
    try {
      await loadCatalog();
    } catch (e) {
      setError(e instanceof Error ? e.message : ta("commerceLoadFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleSyncNow() {
    setSyncing(true);
    setBusy(true);
    setError("");
    setStatusMsg("");
    try {
      const res = await apiRequest<ReferenceSyncAllResponse>(`${apiPath}/sync`, { method: "POST" });
      const tripped = (res.results ?? []).some((item) => item.tripped);
      const anyError = (res.results ?? []).some((item) => Boolean(item.error));
      if (tripped) {
        setStatusMsg(ta("refSyncSyncTrippedMsg"));
      } else if (anyError) {
        setError(ta("refSyncSyncFailedMsg"));
      } else {
        setStatusMsg(
          ta("refSyncSyncSuccessMsg").replace("{count}", String(res.recalculated_models ?? 0)),
        );
      }
      await loadCatalog();
      await onCatalogChanged?.();
    } catch (e) {
      setError(e instanceof Error ? e.message : ta("refSyncSyncFailedMsg"));
      try {
        await loadCatalog();
      } catch {
        // Keep the sync failure visible.
      }
    } finally {
      setSyncing(false);
      setBusy(false);
    }
  }

  async function handleToggleAutoSync(next: boolean) {
    const prev = autoSyncEnabled;
    setAutoSyncEnabled(next);
    setError("");
    setStatusMsg("");
    setBusy(true);
    try {
      await apiRequest(`${apiPath}/auto-sync`, { method: "PUT", body: { enabled: next } });
      setStatusMsg(ta(next ? "refSyncAutoSyncOn" : "refSyncAutoSyncOff"));
      await loadCatalog();
    } catch (e) {
      setAutoSyncEnabled(prev);
      setError(e instanceof Error ? e.message : ta("refSyncAutoSyncToggleError"));
    } finally {
      setBusy(false);
    }
  }

  async function handleBreakerAction(
    action: "release" | "dismiss",
    sourceId: string,
    versionId: string,
    reason: string,
  ) {
    setBusy(true);
    setError("");
    setStatusMsg("");
    try {
      const res = await apiRequest<{ recalculated_models?: number }>(
        `${apiPath}/sources/${encodeURIComponent(sourceId)}/${action}`,
        { method: "POST", body: { version_id: versionId, reason } },
      );
      if (action === "release") {
        setStatusMsg(
          ta("refSyncBreakerReleasedMsg").replace("{count}", String(res?.recalculated_models ?? 0)),
        );
        await onCatalogChanged?.();
      } else {
        setStatusMsg(ta("refSyncBreakerDismissedMsg"));
      }
      await loadCatalog();
    } catch (e) {
      setError(e instanceof Error ? e.message : ta("refSyncBreakerActionFailed"));
    } finally {
      setBusy(false);
    }
  }

  const allRows = useMemo(() => catalog?.rows ?? [], [catalog]);
  const vendors = useMemo(() => {
    const set = new Set<string>(knownVendors);
    for (const row of allRows) {
      if (row.vendor) set.add(row.vendor);
    }
    if (vendorFilter) set.add(vendorFilter);
    return [...set].sort();
  }, [allRows, knownVendors, vendorFilter]);

  const displayedRows = allRows;
  const totalRows = typeof catalog?.total === "number" ? catalog.total : displayedRows.length;
  const effectiveBaseCurrency = baseCurrency || catalog?.base_currency || "";

  const lastSyncedTs = useMemo(() => {
    let latest = 0;
    for (const src of sources) {
      const ts = src.state.last_success ?? 0;
      if (ts > latest) latest = ts;
    }
    return latest;
  }, [sources]);

  const dateFormat = useMemo(
    () => new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeStyle: "short" }),
    [locale],
  );
  const effectiveFxPPM = fxRatePPM >= 4_000_000 ? fxRatePPM : (catalog?.fx_rate_ppm ?? 0);
  const trippedCount = sources.filter(
    (src) => src.state.breaker_status === "tripped" && Boolean(src.state.pending_version_id),
  ).length;

  return (
    <Drawer
      open
      onOpenChange={(open) => { if (!open) onClose(); }}
      title={ta("priceReferenceTitle")}
      subtitle={ta("refSyncDrawerSubtitle")}
      width="min(1040px, 100vw)"
    >
      <div className="space-y-4" aria-busy={busy || !loaded}>
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface px-3.5 py-2.5">
          <div className="flex flex-wrap items-center gap-3">
            <Button
              type="button"
              size="sm"
              variant="primary"
              data-testid="price-ref-sync-now"
              loading={syncing}
              disabled={busy}
              onClick={() => void handleSyncNow()}
            >
              {!syncing ? <RefreshCw className="h-3.5 w-3.5" /> : null}
              <span>{ta(syncing ? "refSyncSyncing" : "refSyncSyncNowBtn")}</span>
            </Button>

            <label className="flex items-center gap-2 text-xs font-medium text-fg">
              <Switch
                data-testid="price-ref-auto-sync"
                aria-label={ta("refSyncAutoSyncLabel")}
                checked={autoSyncEnabled}
                disabled={busy}
                onCheckedChange={(checked) => void handleToggleAutoSync(checked)}
              />
              <span>{ta(autoSyncEnabled ? "refSyncAutoSyncOn" : "refSyncAutoSyncOff")}</span>
            </label>
          </div>

          <div className="flex flex-wrap items-center gap-2 text-xs text-fg-2">
            <span>
              {ta("refSyncLastSyncedLabel")}:{" "}
              {lastSyncedTs > 0 ? <time className="tabular-mono">{dateFormat.format(lastSyncedTs * 1000)}</time> : ta("refSyncNeverSynced")}
            </span>
            {catalog?.fallback_active ? (
              <Badge tone="warning">{ta("refSyncFallbackBadge")}</Badge>
            ) : null}
          </div>
        </div>

        <PriceReferenceBreakerBanner
          sources={sources}
          busy={busy}
          ta={ta}
          onAction={handleBreakerAction}
        />

        {statusMsg ? (
          <div role="status" className="rounded-md bg-positive-bg px-3 py-2 text-xs text-positive-fg">
            {statusMsg}
          </div>
        ) : null}
        {error ? (
          <div role="alert" className="rounded-md bg-negative-bg px-3 py-2 text-xs text-negative-fg">
            {error}
          </div>
        ) : null}

        <Tabs value={tab} onValueChange={setTab} className="space-y-4">
          <TabsList>
            <TabsTrigger value="catalog" data-testid="price-ref-tab-catalog">
              {ta("refSyncTabCatalog")}
            </TabsTrigger>
            <TabsTrigger
              value="sources"
              data-testid="price-ref-tab-sources"
              count={trippedCount > 0 ? trippedCount : undefined}
            >
              {ta("refSyncTabSources")}
            </TabsTrigger>
          </TabsList>

          <TabsContent value="catalog" className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <RadioGroup
                orientation="horizontal"
                data-testid="price-ref-scope-toggle"
                value={scope}
                onValueChange={(value) => {
                  setScope(value === "all" ? "all" : "active");
                  setVendorFilter("");
                  setPage(0);
                }}
                className="flex-row flex-wrap gap-0.5 rounded-lg border border-border bg-bg p-0.5"
              >
                <RadioGroupItem value="active" variant="segmented" data-testid="price-ref-scope-active">
                  {ta("refSyncScopeActive")}
                </RadioGroupItem>
                <RadioGroupItem value="all" variant="segmented" data-testid="price-ref-scope-all">
                  {ta("refSyncScopeAll")}
                </RadioGroupItem>
              </RadioGroup>

              <div className="flex flex-wrap items-center gap-2">
                <Input
                  data-testid="price-ref-search"
                  aria-label={ta("refSyncSearchPlaceholder")}
                  placeholder={ta("refSyncSearchPlaceholder")}
                  leadingIcon={<Search className="h-3.5 w-3.5" />}
                  containerClassName="w-[210px]"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                />
                <Select
                  aria-label={ta("refSyncColSource")}
                  value={sourceFilter}
                  onChange={(val) => {
                    setSourceFilter(val);
                    setPage(0);
                  }}
                  className="w-[150px]"
                >
                  <SelectOption value="">{ta("refSyncSourceFilterAll")}</SelectOption>
                  <SelectOption value="openai-standard">{ta("refSyncSourceOfficial")}</SelectOption>
                  <SelectOption value="litellm-discovery">{ta("refSyncSourceLiteLLM")}</SelectOption>
                  <SelectOption value="builtin-fallback">{ta("refSyncSourceFallback")}</SelectOption>
                </Select>
                {scope === "all" && (vendors.length > 1 || Boolean(vendorFilter)) ? (
                  <Select
                    aria-label={ta("providerLabel")}
                    value={vendorFilter}
                    onChange={(val) => {
                      setVendorFilter(val);
                      setPage(0);
                    }}
                    className="w-[140px]"
                  >
                    <SelectOption value="">{ta("modalityAll")}</SelectOption>
                    {vendors.map((v) => (
                      <SelectOption key={v} value={v}>{v}</SelectOption>
                    ))}
                  </Select>
                ) : null}
                <span className="text-xs text-fg-2 tabular-mono">
                  {ta("refSyncRowCount").replace("{count}", String(totalRows))}
                </span>
              </div>
            </div>

            {!loaded ? (
              <p role="status" className="py-6 text-center text-sm text-fg-2">{ta("priceReferenceLoading")}</p>
            ) : (
              <PriceReferenceTable
                scope={scope}
                rows={displayedRows}
                baseCurrency={effectiveBaseCurrency}
                fxRatePPM={effectiveFxPPM}
                page={page}
                totalCount={totalRows}
                serverPaginated={scope === "all"}
                onPageChange={setPage}
                ta={ta}
              />
            )}
          </TabsContent>

          <TabsContent value="sources">
            <PriceReferenceAuditTab
              sources={sources}
              busy={busy}
              onMutate={(action) => mutate(action, true)}
              ta={ta}
            />
          </TabsContent>
        </Tabs>
      </div>
    </Drawer>
  );
}
