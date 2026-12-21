import { Globe, HelpCircle, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Badge, Button, Panel, PanelHeader } from "@/components/ui";
import { ApiError, apiRequest } from "@/lib/api";
import { ConsoleFooterLinksCard } from "./ConsoleFooterLinksCard";
import { ConsoleRedeemLinkCard } from "./ConsoleRedeemLinkCard";
import {
  FAQItemDrawer,
  GatewayEndpointDrawer,
  type FAQItem,
  type GatewayEndpoint,
} from "./ConsoleResourcesForms";
import { useAdminText } from "./i18n";
import { useAdminResourcesText } from "./resources";
import type { AdminConsoleConfig, AdminFooterLinks } from "./types";

const MAX_FAQ_ITEMS = 30;
const MAX_GATEWAY_ENDPOINTS = 10;

interface ConsoleResourcesSettings {
  console_config?: Pick<AdminConsoleConfig, "footer_links" | "redeem_purchase_url"> & {
    faq_items?: FAQItem[] | null;
    gateway_endpoints?: GatewayEndpoint[] | null;
  };
}

type ResourcePatch = {
  faq_items?: FAQItem[];
  gateway_endpoints?: GatewayEndpoint[];
  footer_links?: AdminFooterLinks;
  redeem_purchase_url?: string;
};

function normalizeConsoleUrl(input: string): string | null {
  const raw = input.replace(/^\p{Z}+|\p{Z}+$/gu, "");
  if (raw === "") return raw;
  const authority = /^https?:\/\/([^/?#]+)/i.exec(raw)?.[1];
  if (!authority || authority.includes("@") || new TextEncoder().encode(raw).length > 512) return null;
  if (/[\p{White_Space}\p{Cc}<>"\\]|%(?![0-9a-f]{2})/iu.test(raw)) return null;
  try {
    const url = new URL(raw);
    if (url.search.includes(";")) return null;
    for (const param of url.searchParams.keys()) {
      const key = param.trim().toLowerCase();
      if (/^(key|auth|authorization)$|secret|token|password|passwd|credential|signature|api[_-]?key|access[_-]key|private[_-]key|[_-]key$/.test(key)) {
        return null;
      }
    }
    return raw;
  } catch {
    return null;
  }
}

async function putConsolePatch(patch: ResourcePatch): Promise<void> {
  await apiRequest("/api/v1/admin/settings", {
    method: "PUT",
    body: { console_config: patch },
  });
}

export function ConsoleResourcesPanel() {
  const ta = useAdminText();
  const tr = useAdminResourcesText();
  const [faqItems, setFaqItems] = useState<FAQItem[]>([]);
  const [endpoints, setEndpoints] = useState<GatewayEndpoint[]>([]);
  const [footerLinks, setFooterLinks] = useState<AdminFooterLinks>({});
  const [redeemPurchaseUrl, setRedeemPurchaseUrl] = useState("");
  const [loading, setLoading] = useState(true);
  const [loadErr, setLoadErr] = useState("");
  const [msg, setMsg] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [faqEditor, setFaqEditor] = useState<{ index: number | null } | null>(null);
  const [endpointEditor, setEndpointEditor] = useState<{ index: number | null } | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadErr("");
    try {
      const res = await apiRequest<ConsoleResourcesSettings>("/api/v1/admin/settings");
      const cfg = res.console_config;
      setFaqItems(Array.isArray(cfg?.faq_items) ? cfg.faq_items : []);
      setEndpoints(Array.isArray(cfg?.gateway_endpoints) ? cfg.gateway_endpoints : []);
      setFooterLinks(cfg?.footer_links ?? {});
      setRedeemPurchaseUrl(cfg?.redeem_purchase_url ?? "");
    } catch (error) {
      setLoadErr(error instanceof ApiError ? error.message : tr("resourcesLoadFailed"));
    } finally {
      setLoading(false);
    }
  }, [tr]);

  useEffect(() => {
    void load();
  }, [load]);

  const faqEditingItem =
    faqEditor && faqEditor.index !== null ? faqItems[faqEditor.index] ?? null : null;
  const endpointEditingItem =
    endpointEditor && endpointEditor.index !== null
      ? endpoints[endpointEditor.index] ?? null
      : null;

  const locked = busy || loading || Boolean(loadErr);
  const faqAtLimit = faqItems.length >= MAX_FAQ_ITEMS;
  const endpointAtLimit = endpoints.length >= MAX_GATEWAY_ENDPOINTS;

  function openFaqEditor(index: number | null) {
    setMsg("");
    setErr("");
    setFaqEditor({ index });
  }

  function openEndpointEditor(index: number | null) {
    setMsg("");
    setErr("");
    setEndpointEditor({ index });
  }

  async function handleFaqSubmit(item: FAQItem) {
    const editingIndex = faqEditor?.index ?? null;
    if (editingIndex === null && faqItems.length >= MAX_FAQ_ITEMS) {
      throw new Error(tr("resourcesFaqLimitHint"));
    }
    const next =
      editingIndex === null
        ? [...faqItems, item]
        : faqItems.map((existing, index) => (index === editingIndex ? item : existing));
    setBusy(true);
    setErr("");
    setMsg("");
    try {
      await putConsolePatch({ faq_items: next });
      setFaqItems(next);
      setFaqEditor(null);
      setMsg(tr("resourcesFaqSavedMsg"));
    } catch (error) {
      throw new Error(error instanceof ApiError ? error.message : tr("resourcesSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleEndpointSubmit(endpoint: GatewayEndpoint) {
    const editingIndex = endpointEditor?.index ?? null;
    if (editingIndex === null && endpoints.length >= MAX_GATEWAY_ENDPOINTS) {
      throw new Error(tr("resourcesEndpointLimitHint"));
    }
    const next =
      editingIndex === null
        ? [...endpoints, endpoint]
        : endpoints.map((existing, index) => (index === editingIndex ? endpoint : existing));
    setBusy(true);
    setErr("");
    setMsg("");
    try {
      await putConsolePatch({ gateway_endpoints: next });
      setEndpoints(next);
      setEndpointEditor(null);
      setMsg(tr("resourcesEndpointSavedMsg"));
    } catch (error) {
      throw new Error(error instanceof ApiError ? error.message : tr("resourcesSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleFaqDelete(index: number) {
    const next = faqItems.filter((_, itemIndex) => itemIndex !== index);
    setBusy(true);
    setErr("");
    setMsg("");
    try {
      await putConsolePatch({ faq_items: next });
      setFaqItems(next);
      setMsg(tr("resourcesFaqDeletedMsg"));
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : tr("resourcesSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleEndpointDelete(index: number) {
    const next = endpoints.filter((_, itemIndex) => itemIndex !== index);
    setBusy(true);
    setErr("");
    setMsg("");
    try {
      await putConsolePatch({ gateway_endpoints: next });
      setEndpoints(next);
      setMsg(tr("resourcesEndpointDeletedMsg"));
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : tr("resourcesSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleFooterLinksSave(next: AdminFooterLinks) {
    setBusy(true);
    setErr("");
    setMsg("");
    try {
      await putConsolePatch({ footer_links: next });
      setFooterLinks(next);
      setMsg(tr("resourcesFooterSaved"));
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : tr("resourcesSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  async function handleRedeemLinkSave(next: string) {
    setBusy(true);
    setErr("");
    setMsg("");
    try {
      await putConsolePatch({ redeem_purchase_url: next });
      setRedeemPurchaseUrl(next);
      setMsg(tr("resourcesRedeemLinkSaved"));
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : tr("resourcesSaveFailed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="space-y-4" data-testid="console-resources-panel">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0">
          <h2 className="text-[16px] font-semibold text-fg">{tr("resourcesTitle")}</h2>
          <p className="mt-1 text-[14px] leading-5 text-fg-2">{tr("resourcesSubtitle")}</p>
        </div>
        <Button
          size="sm"
          variant="secondary"
          onClick={() => void load()}
          disabled={loading || busy}
          aria-label={ta("refresh")}
        >
          <RefreshCw
            className={loading ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"}
            aria-hidden="true"
          />
          <span>{ta("refresh")}</span>
        </Button>
      </div>

      {loadErr ? (
        <div
          role="alert"
          className="rounded-md bg-negative-bg px-3 py-1.5 text-[14px] text-negative-fg"
        >
          {loadErr}
        </div>
      ) : null}
      {msg ? (
        <div
          role="status"
          className="rounded-md bg-positive-bg px-3 py-1.5 text-[14px] text-positive-fg"
        >
          {msg}
        </div>
      ) : null}
      {err ? (
        <div
          role="alert"
          className="rounded-md bg-negative-bg px-3 py-1.5 text-[14px] text-negative-fg"
        >
          {err}
        </div>
      ) : null}

      <Panel>
        <PanelHeader
          title={
            <span className="inline-flex flex-wrap items-center gap-2">
              <HelpCircle className="h-4 w-4 text-primary" aria-hidden="true" />
              <span>{tr("resourcesFaqTitle")}</span>
              <Badge tone="neutral">
                {tr("resourcesFaqCount")
                  .replace("{count}", String(faqItems.length))
                  .replace("{max}", String(MAX_FAQ_ITEMS))}
              </Badge>
            </span>
          }
          subtitle={tr("resourcesFaqDesc")}
          action={
            <Button
              size="sm"
              variant="secondary"
              onClick={() => openFaqEditor(null)}
              disabled={locked || faqAtLimit}
              data-testid="add-faq-item"
            >
              <Plus className="h-3.5 w-3.5" aria-hidden="true" />
              <span>{tr("resourcesAddFaq")}</span>
            </Button>
          }
        />
        <div className="p-4 md:p-5">
          {faqItems.length === 0 ? (
            <p className="text-[14px] text-fg-2">
              {loading ? tr("resourcesLoading") : tr("resourcesFaqEmpty")}
            </p>
          ) : (
            <ul aria-label={tr("resourcesFaqTitle")} className="divide-y divide-border">
              {faqItems.map((item, index) => (
                <li
                  key={`${index}-${item.question}`}
                  className="flex items-start justify-between gap-3 py-3 first:pt-0 last:pb-0"
                >
                  <div className="min-w-0">
                    <div className="break-words text-[14px] font-medium text-fg">{item.question}</div>
                    <div className="mt-0.5 whitespace-pre-wrap break-words text-[13px] text-fg-2">
                      {item.answer}
                    </div>
                  </div>
                  <div className="flex shrink-0 gap-1">
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={locked}
                      aria-label={tr("resourcesFaqEditAria").replace("{name}", item.question)}
                      onClick={() => openFaqEditor(index)}
                    >
                      <Pencil className="h-3.5 w-3.5 text-fg-2" aria-hidden="true" />
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={locked}
                      aria-label={tr("resourcesFaqDeleteAria").replace("{name}", item.question)}
                      onClick={() => void handleFaqDelete(index)}
                    >
                      <Trash2 className="h-3.5 w-3.5 text-negative-fg" aria-hidden="true" />
                    </Button>
                  </div>
                </li>
              ))}
            </ul>
          )}
          {faqAtLimit ? (
            <p className="mt-3 text-[12px] text-fg-2">{tr("resourcesFaqLimitHint")}</p>
          ) : null}
        </div>
      </Panel>

      <Panel>
        <PanelHeader
          title={
            <span className="inline-flex flex-wrap items-center gap-2">
              <Globe className="h-4 w-4 text-primary" aria-hidden="true" />
              <span>{tr("resourcesEndpointTitle")}</span>
              <Badge tone="neutral">
                {tr("resourcesEndpointCount")
                  .replace("{count}", String(endpoints.length))
                  .replace("{max}", String(MAX_GATEWAY_ENDPOINTS))}
              </Badge>
            </span>
          }
          subtitle={tr("resourcesEndpointDesc")}
          action={
            <Button
              size="sm"
              variant="secondary"
              onClick={() => openEndpointEditor(null)}
              disabled={locked || endpointAtLimit}
              data-testid="add-gateway-endpoint"
            >
              <Plus className="h-3.5 w-3.5" aria-hidden="true" />
              <span>{tr("resourcesAddEndpoint")}</span>
            </Button>
          }
        />
        <div className="p-4 md:p-5">
          {endpoints.length === 0 ? (
            <p className="text-[14px] text-fg-2">
              {loading ? tr("resourcesLoading") : tr("resourcesEndpointEmpty")}
            </p>
          ) : (
            <ul aria-label={tr("resourcesEndpointTitle")} className="divide-y divide-border">
              {endpoints.map((endpoint, index) => (
                <li
                  key={`${index}-${endpoint.url}`}
                  className="flex items-start justify-between gap-3 py-3 first:pt-0 last:pb-0"
                >
                  <div className="min-w-0">
                    <div className="break-words text-[14px] font-medium text-fg">
                      {endpoint.name}
                    </div>
                    {endpoint.description ? (
                      <div className="mt-0.5 whitespace-pre-wrap break-words text-[13px] text-fg-2">
                        {endpoint.description}
                      </div>
                    ) : null}
                    <div className="mt-0.5 break-all text-[12px] text-fg-2">{endpoint.url}</div>
                  </div>
                  <div className="flex shrink-0 gap-1">
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={locked}
                      aria-label={tr("resourcesEndpointEditAria").replace("{name}", endpoint.name)}
                      onClick={() => openEndpointEditor(index)}
                    >
                      <Pencil className="h-3.5 w-3.5 text-fg-2" aria-hidden="true" />
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={locked}
                      aria-label={tr("resourcesEndpointDeleteAria").replace("{name}", endpoint.name)}
                      onClick={() => void handleEndpointDelete(index)}
                    >
                      <Trash2 className="h-3.5 w-3.5 text-negative-fg" aria-hidden="true" />
                    </Button>
                  </div>
                </li>
              ))}
            </ul>
          )}
          {endpointAtLimit ? (
            <p className="mt-3 text-[12px] text-fg-2">{tr("resourcesEndpointLimitHint")}</p>
          ) : null}
        </div>
      </Panel>

      <ConsoleRedeemLinkCard
        url={redeemPurchaseUrl}
        disabled={locked}
        normalizeUrl={normalizeConsoleUrl}
        onChange={setRedeemPurchaseUrl}
        onSave={handleRedeemLinkSave}
      />
      <ConsoleFooterLinksCard
        links={footerLinks}
        disabled={locked}
        normalizeUrl={normalizeConsoleUrl}
        onChange={setFooterLinks}
        onSave={handleFooterLinksSave}
      />
      <FAQItemDrawer
        open={faqEditor !== null}
        initial={faqEditingItem}
        busy={busy}
        onClose={() => {
          if (busy) return;
          setFaqEditor(null);
          setErr("");
        }}
        onSubmit={handleFaqSubmit}
      />
      <GatewayEndpointDrawer
        open={endpointEditor !== null}
        initial={endpointEditingItem}
        busy={busy}
        onClose={() => {
          if (busy) return;
          setEndpointEditor(null);
          setErr("");
        }}
        onSubmit={handleEndpointSubmit}
      />
    </div>
  );
}
