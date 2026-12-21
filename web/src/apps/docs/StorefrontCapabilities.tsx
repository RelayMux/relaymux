import { Check, Copy, Gauge, Layers3, ShieldCheck } from "lucide-react";
import { useState, type CSSProperties } from "react";
import { Badge, Button, Tabs, TabsContent } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { useCopyFeedback } from "./m6-copy";
import { StorefrontTabsRail } from "./StorefrontModelPreview";

const protocols = ["chat", "anthropic", "gemini", "video"] as const;
type Protocol = (typeof protocols)[number];

function shellQuote(value: string) {
  return "'" + value.replaceAll("'", "'\"'\"'") + "'";
}

function protocolRequest(protocol: Protocol, baseUrl: string, textModel: string, videoModel: string) {
  const root = baseUrl.replace(/\/+$/, "").replace(/\/v1$/, "");
  const v1 = `${root}/v1`;
  const keyHeader = '-H "Authorization: Bearer $GATEWAY_API_KEY"';
  const messages = [{ role: "user", content: "Hello" }];
  switch (protocol) {
    case "anthropic":
      return {
        url: `${v1}/messages`,
        headers: ['-H "x-api-key: $GATEWAY_API_KEY"', '-H "anthropic-version: 2023-06-01"'],
        body: { model: textModel, max_tokens: 128, messages },
      };
    case "gemini":
      return {
        url: `${root}/v1beta/models/${encodeURIComponent(textModel)}:generateContent`,
        headers: ['-H "x-goog-api-key: $GATEWAY_API_KEY"'],
        body: { contents: [{ role: "user", parts: [{ text: "Hello" }] }] },
      };
    case "video":
      return {
        url: `${v1}/videos`,
        headers: [keyHeader],
        body: { model: videoModel, prompt: "A paper sailboat drifting on a calm lake", seconds: "5", size: "1280x720" },
      };
    default:
      return { url: `${v1}/chat/completions`, headers: [keyHeader], body: { model: textModel, messages } };
  }
}

function ProtocolWindow({ baseUrl, textModel, videoModel }: { baseUrl: string; textModel: string; videoModel: string }) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  const [active, setActive] = useState<Protocol>("chat");
  const [failed, setFailed] = useState<Protocol | null>(null);
  const { copiedKey, copyText } = useCopyFeedback();
  const { url, headers, body } = protocolRequest(active, baseUrl, textModel, videoModel);
  const lines = [`curl --fail-with-body -X POST ${shellQuote(url)}`, ...headers,
    '-H "Content-Type: application/json"', `-d ${shellQuote(JSON.stringify(body, null, 2))}`];
  const separator = " " + "\\" + "\n  ";
  const copy = async () => setFailed(await copyText(active, lines.join(separator)) ? null : active);
  const options = [
    { id: "chat", label: t("docs.protocolOpenaiChat") },
    { id: "anthropic", label: t("docs.protocolAnthropic") },
    { id: "gemini", label: t("docs.protocolGemini") },
    { id: "video", label: ts("sfAsyncVideo") },
  ];
  const copied = copiedKey === active && failed !== active;
  return (
    <Tabs value={active} onValueChange={(value) => {
      const next = protocols.find((id) => id === value);
      if (next) setActive(next);
    }} className="overflow-hidden rounded-xl border border-border bg-surface">
      <StorefrontTabsRail value={active} options={options} label={ts("sfProtocolExamples")} />
      <TabsContent value={active} className="min-w-0" data-testid="storefront-protocol-code">
        <div className="flex justify-end px-3 pt-3">
          <Button size="sm" variant="secondary" onClick={() => void copy()}>
            {copied ? <Check className="size-3.5 text-positive-fg" aria-hidden="true" />
              : <Copy className="size-3.5" aria-hidden="true" />}
            <span aria-live="polite">{failed === active ? t("common.copyFailed") : copied ? t("common.copied") : t("common.copy")}</span>
          </Button>
        </div>
        <pre className="min-h-48 overflow-x-auto p-4 pt-2 text-xs leading-relaxed sm:text-sm">
          <code>{lines.map((line, index) => (
            <span key={line} className={index === 0 || line.includes("$GATEWAY_API_KEY") ? "text-primary" : "text-fg-2"}>
              {line}{index < lines.length - 1 ? separator : ""}
            </span>
          ))}</code>
        </pre>
      </TabsContent>
    </Tabs>
  );
}

function FailoverDiagram() {
  const ts = useStorefrontText();
  const paths = [
    { id: "input", d: "M89 120 H148" },
    { id: "primary", d: "M215 120 C254 120 254 65 291 65" },
    { id: "backup", d: "M215 120 C254 120 254 170 291 170" },
    { id: "output", d: "M359 170 C409 170 410 120 458 120" },
  ];
  const blocks = [
    { id: "request", x: 55, y: 120, label: ts("sfFlowRequest") },
    { id: "gateway", x: 182, y: 120, label: ts("sfFlowGateway") },
    { id: "primary", x: 325, y: 65, label: ts("sfFlowNode") },
    { id: "backup", x: 325, y: 170, label: ts("sfFlowStandby") },
    { id: "response", x: 492, y: 120, label: ts("sfFlowResponse") },
  ];
  return (
    <figure className="sf-failover min-w-0 rounded-xl border border-border bg-surface p-2 sm:p-4">
      <figcaption className="flex min-h-6 flex-wrap items-center justify-between gap-2 px-2 text-xs">
        <Badge tone="neutral">{ts("sfSimulation")}</Badge>
        <span className="sf-failover-result font-semibold text-positive-fg tabular-nums">{ts("sfFlowTtft")}</span>
      </figcaption>
      <svg role="img" aria-label={ts("sfFailoverDiagram")} viewBox="0 0 547 220" className="block w-full"
        data-testid="storefront-failover-diagram">
        {paths.map(({ id, d }) => (
          <g key={id}>
            <path d={d} fill="none" stroke="var(--border-strong)" strokeWidth="2" />
            <path d={d} pathLength="1" fill="none" strokeWidth="3" strokeLinecap="round"
              stroke={id === "primary" ? "var(--warning)" : id === "input" ? "var(--primary)" : "var(--positive)"}
              className={`sf-failover-line sf-failover-${id}`} />
          </g>
        ))}
        {blocks.map(({ id, x, y, label }) => (
          <g key={id}>
            <rect x={x - 34} y={y - 19} width="68" height="38" rx="10"
              fill={id === "gateway" ? "var(--primary-soft)" : "var(--card)"}
              stroke={id === "gateway" ? "var(--primary-border)" : "var(--border-strong)"} />
            {id === "backup" || id === "response" ? (
              <rect x={x - 34} y={y - 19} width="68" height="38" rx="10"
                fill="var(--positive-bg)" stroke="var(--positive)" className="sf-failover-result" />
            ) : null}
            {id === "primary" ? (
              <g className="sf-failover-warning">
                <rect x={x - 34} y={y - 19} width="68" height="38" rx="10" fill="var(--warning-bg)" stroke="var(--warning)" />
                <text x={x} y={y - 30} textAnchor="middle" fill="var(--warning-fg)" fontSize="14">{ts("sfFlowWarning")}</text>
              </g>
            ) : null}
            <text x={x} y={y} textAnchor="middle" dominantBaseline="central" fontSize="15" fill="var(--fg)">{label}</text>
          </g>
        ))}
      </svg>
    </figure>
  );
}

const benefits = [
  { icon: Gauge, title: "sfMeteringTitle", body: "sfMeteringDescription" },
  { icon: ShieldCheck, title: "sfKeySecurityTitle", body: "sfKeySecurityDescription" },
  { icon: Layers3, title: "sfAsyncTitle", body: "sfAsyncDescription" },
] as const;

export function StorefrontCapabilities({ baseUrl, textModel, videoModel }: { baseUrl: string; textModel: string; videoModel: string }) {
  const ts = useStorefrontText();
  const card = "sf-card-glow grid min-w-0 items-center gap-6 rounded-2xl border border-border bg-card p-4 sm:p-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] lg:p-8";
  return (
    <section data-testid="storefront-capabilities" aria-labelledby="storefront-protocols-title" className="space-y-4">
      <article data-sf-reveal="" className={card}>
        <div className="min-w-0 space-y-3">
          <h2 id="storefront-protocols-title" className="text-3xl font-bold tracking-tight md:text-4xl">{ts("sfProtocolsTitle")}</h2>
          <p className="max-w-md text-sm leading-relaxed text-fg-2 sm:text-base">{ts("sfProtocolsDescription")}</p>
        </div>
        <ProtocolWindow baseUrl={baseUrl} textModel={textModel} videoModel={videoModel} />
      </article>
      <article data-sf-reveal="" className={card}>
        <div className="min-w-0 space-y-3">
          <h3 className="text-2xl font-bold tracking-tight sm:text-3xl">{ts("sfFailoverTitle")}</h3>
          <p className="max-w-md text-sm leading-relaxed text-fg-2 sm:text-base">{ts("sfFailoverDescription")}</p>
        </div>
        <FailoverDiagram />
      </article>
      <div data-sf-reveal="" className="grid gap-3 md:grid-cols-3">
        {benefits.map(({ icon: Icon, title, body }, index) => (
          <article key={title} data-sf-reveal-step="" style={{ "--sf-order": index } as CSSProperties}
            className="sf-card-glow space-y-2.5 rounded-xl border border-border bg-card p-4 sm:p-5">
            <Icon className="size-5 text-primary" aria-hidden="true" />
            <h3 className="font-semibold">{ts(title)}</h3>
            <p className="text-sm leading-relaxed text-fg-2">{ts(body)}</p>
          </article>
        ))}
      </div>
    </section>
  );
}
