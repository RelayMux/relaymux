import { useEffect, useRef, useState } from "react";
import { Accordion, Button, Panel } from "@/components/ui";
import { useOnboardingText } from "@/i18n/onboarding";
import {
  isSafeHttpUrl,
  type PortalFaqItem,
  type PortalGatewayEndpoint,
} from "./portal-m6-types";

export function PortalFaq({ items }: { items: PortalFaqItem[] }) {
  const tx = useOnboardingText();
  if (items.length === 0) return null;

  const accordionItems = items.map((item, index) => ({
    id: `portal-faq-${index}`,
    title: item.question,
    content: (
      <p className="whitespace-pre-wrap break-words text-[14px] text-arco-text-2 [overflow-wrap:anywhere]">
        {item.answer}
      </p>
    ),
  }));

  return (
    <section data-testid="portal-faq" className="min-w-0 space-y-3">
      <div className="min-w-0">
        <h2 className="break-words text-[16px] font-semibold text-arco-text-1 [overflow-wrap:anywhere]">
          {tx("faqTitle")}
        </h2>
        <p className="mt-1 break-words text-[14px] text-arco-text-2 [overflow-wrap:anywhere]">
          {tx("faqSubtitle")}
        </p>
      </div>
      <Accordion
        items={accordionItems}
        type="single"
        className="[overflow-wrap:anywhere] [&_button>span]:min-w-0"
      />
    </section>
  );
}

type TestResult =
  | { kind: "ok"; ms: number }
  | { kind: "http"; status: number }
  | { kind: "error" }
  | { kind: "timeout" };

interface EndpointCardModel extends PortalGatewayEndpoint {
  probeUrl: string;
}

function EndpointCard({ endpoint }: { endpoint: EndpointCardModel }) {
  const tx = useOnboardingText();
  const [testing, setTesting] = useState(false);
  const [result, setResult] = useState<TestResult | null>(null);
  const controllerRef = useRef<AbortController | null>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      controllerRef.current?.abort();
    };
  }, []);

  async function runLatencyTest() {
    if (testing) return;
    controllerRef.current?.abort();
    const controller = new AbortController();
    controllerRef.current = controller;
    setTesting(true);
    setResult(null);
    const started = performance.now();
    const timeout = window.setTimeout(() => controller.abort(), 5000);
    try {
      // Credential-free probe: never attach cookies, session headers, or API keys.
      const response = await fetch(endpoint.probeUrl, {
        method: "GET",
        credentials: "omit",
        cache: "no-store",
        signal: controller.signal,
      });
      if (!mountedRef.current) return;
      if (!response.ok) {
        setResult({ kind: "http", status: response.status });
        return;
      }
      setResult({ kind: "ok", ms: Math.max(0, Math.round(performance.now() - started)) });
    } catch {
      if (!mountedRef.current) return;
      setResult(controller.signal.aborted ? { kind: "timeout" } : { kind: "error" });
    } finally {
      window.clearTimeout(timeout);
      if (controllerRef.current === controller) controllerRef.current = null;
      if (mountedRef.current) setTesting(false);
    }
  }

  const resultText = result
    ? result.kind === "ok"
      ? tx("endpointLatencyResult").replace("{ms}", String(result.ms))
      : result.kind === "http"
        ? tx("endpointLatencyHttpError").replace("{status}", String(result.status))
        : result.kind === "timeout"
          ? tx("endpointLatencyTimeout")
          : tx("endpointLatencyFailed")
    : "";

  return (
    <Panel data-testid="portal-gateway-endpoint" className="h-full min-w-0" bodyPadding="default">
      <div className="flex h-full min-w-0 flex-col gap-3">
        <div className="min-w-0">
          <h3 className="m-0 break-words text-[14px] font-semibold text-arco-text-1 [overflow-wrap:anywhere]">
            {endpoint.name}
          </h3>
          {endpoint.description ? (
            <p className="mt-1 break-words text-[14px] text-arco-text-2 [overflow-wrap:anywhere]">
              {endpoint.description}
            </p>
          ) : null}
          <a
            href={endpoint.url}
            target="_blank"
            rel="noreferrer noopener"
            className="mt-2 block break-all text-[12px] text-arco-primary-6 tabular-mono hover:underline"
          >
            {endpoint.url}
          </a>
        </div>
        <div className="mt-auto flex flex-wrap items-center justify-between gap-2">
          <span className="min-w-0 break-words text-[12px] text-arco-text-3 [overflow-wrap:anywhere]">
            {tx("endpointLatencyHint")}
          </span>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            {result ? (
              <span
                role="status"
                data-testid="portal-endpoint-latency-result"
                className={
                  result.kind === "ok"
                    ? "text-[12px] font-medium text-arco-success-6 tabular-mono"
                    : "text-[12px] font-medium text-arco-danger-6"
                }
              >
                {resultText}
              </span>
            ) : null}
            <Button
              size="sm"
              variant="secondary"
              loading={testing}
              onClick={() => void runLatencyTest()}
              data-testid="portal-endpoint-latency-test"
            >
              {testing ? tx("endpointTesting") : tx("endpointTestLatency")}
            </Button>
          </div>
        </div>
      </div>
    </Panel>
  );
}

function buildFallbackCard(fallbackUrl: string, name: string): EndpointCardModel | null {
  const trimmed = fallbackUrl.trim().replace(/\/+$/, "");
  if (!trimmed) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed, window.location.origin);
  } catch {
    return null;
  }
  const resolved = parsed.toString();
  if (!isSafeHttpUrl(resolved)) return null;
  const probeUrl = trimmed.endsWith("/v1") ? `${parsed.origin}/health` : resolved;
  return { name, description: "", url: resolved, probeUrl };
}

export function PortalGatewayEndpoints({
  endpoints,
  fallbackUrl,
}: {
  endpoints: PortalGatewayEndpoint[];
  fallbackUrl?: string;
}) {
  const tx = useOnboardingText();
  const fallback =
    endpoints.length === 0 && fallbackUrl
      ? buildFallbackCard(fallbackUrl, tx("endpointDefaultName"))
      : null;
  const cards: EndpointCardModel[] =
    endpoints.length > 0
      ? endpoints.map((endpoint) => ({ ...endpoint, probeUrl: endpoint.url }))
      : fallback
        ? [fallback]
        : [];
  if (cards.length === 0) return null;

  return (
    <section data-testid="portal-gateway-endpoints" className="min-w-0 space-y-3">
      <div className="min-w-0">
        <h2 className="break-words text-[16px] font-semibold text-arco-text-1 [overflow-wrap:anywhere]">
          {tx("endpointsTitle")}
        </h2>
        <p className="mt-1 break-words text-[14px] text-arco-text-2 [overflow-wrap:anywhere]">
          {tx("endpointsSubtitle")}
        </p>
      </div>
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        {cards.map((endpoint) => (
          <EndpointCard key={`${endpoint.name}-${endpoint.url}`} endpoint={endpoint} />
        ))}
      </div>
    </section>
  );
}
