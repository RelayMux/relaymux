import { useEffect, useMemo, useRef, useState } from "react";
import { Badge, Button, Panel, PanelHeader } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { DocsGatewayEndpoint, LatencyState } from "./m6-types";

const PROBE_TIMEOUT_MS = 8000;

function LatencyRow({
  target,
  index,
}: {
  target: DocsGatewayEndpoint;
  index: number;
}) {
  const { t } = useI18n();
  const [state, setState] = useState<LatencyState>({ status: "idle" });
  const controllerRef = useRef<AbortController | null>(null);

  useEffect(() => {
    return () => {
      const controller = controllerRef.current;
      controllerRef.current = null;
      controller?.abort();
    };
  }, []);

  async function runProbe() {
    controllerRef.current?.abort();
    const controller = new AbortController();
    controllerRef.current = controller;
    setState({ status: "pending" });
    const timeoutId = window.setTimeout(() => controller.abort(), PROBE_TIMEOUT_MS);
    const startedAt = performance.now();
    try {
      const init: RequestInit = {
        method: "HEAD",
        mode: "cors",
        credentials: "omit",
        cache: "no-store",
        redirect: "follow",
        signal: controller.signal,
      };
      let response = await fetch(target.url, init);
      if (response.status === 405 || response.status === 501) {
        response = await fetch(target.url, { ...init, method: "GET" });
      }
      if (controllerRef.current !== controller) return;
      const elapsed = Math.max(0, Math.round(performance.now() - startedAt));
      setState({ status: "success", ms: elapsed, httpStatus: response.status });
    } catch {
      if (controllerRef.current !== controller) return;
      setState({
        status: "error",
        reason: controller.signal.aborted ? "timeout" : "network",
      });
    } finally {
      window.clearTimeout(timeoutId);
      if (controllerRef.current === controller) controllerRef.current = null;
    }
  }

  const pending = state.status === "pending";

  return (
    <div
      data-testid={`docs-latency-row-${index}`}
      className="flex min-w-0 flex-col gap-3 px-4 py-3 md:flex-row md:items-center md:justify-between"
    >
      <div className="min-w-0">
        <div className="text-[14px] font-medium text-primary">{target.name}</div>
        {target.description ? (
          <div className="mt-0.5 text-[12px] text-secondary">{target.description}</div>
        ) : null}
        <div className="mt-0.5 break-all text-[12px] text-tertiary tabular-mono">
          {target.url}
        </div>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-2">
        <Button
          size="sm"
          variant="secondary"
          loading={pending}
          disabled={pending}
          onClick={() => void runProbe()}
          aria-label={`${t("docs.latencyTest")} ${target.name}`}
          data-testid={`docs-latency-test-${index}`}
        >
          {pending ? t("docs.latencyTesting") : t("docs.latencyTest")}
        </Button>
        <span
          role="status"
          aria-live="polite"
          data-testid={`docs-latency-result-${index}`}
          data-state={state.status}
          className="min-w-0"
        >
          {state.status === "pending" ? (
            <Badge tone="accent" className="text-[12px]">
              {t("docs.latencyTesting")}
            </Badge>
          ) : state.status === "success" ? (
            <Badge
              tone={state.httpStatus < 400 ? "healthy" : "warning"}
              className="text-[12px] tabular-mono"
            >
              {t("docs.latencySuccess")
                .replace("{status}", String(state.httpStatus))
                .replace("{ms}", String(state.ms))}
            </Badge>
          ) : state.status === "error" ? (
            <Badge tone="danger" className="whitespace-normal text-[12px]">
              {state.reason === "timeout"
                ? t("docs.latencyTimeout").replace("{seconds}", String(PROBE_TIMEOUT_MS / 1000))
                : t("docs.latencyError")}
            </Badge>
          ) : null}
        </span>
      </div>
    </div>
  );
}

export function DocsLatencyTester({
  baseUrl,
  endpoints,
}: {
  baseUrl: string;
  endpoints: DocsGatewayEndpoint[];
}) {
  const { t } = useI18n();
  const targets = useMemo(() => {
    const seen = new Set<string>();
    const list: DocsGatewayEndpoint[] = [];
    function add(target: DocsGatewayEndpoint) {
      const url = target.url.trim();
      if (!url || seen.has(url)) return;
      seen.add(url);
      list.push({
        name: target.name,
        description: target.description,
        url,
      });
    }
    add({
      name: t("docs.latencyDefaultName"),
      description: t("docs.latencyDefaultDesc"),
      url: baseUrl,
    });
    for (const endpoint of endpoints) {
      add({
        name: endpoint.name,
        description: endpoint.description || t("docs.latencyConfiguredDesc"),
        url: endpoint.url,
      });
    }
    return list;
  }, [baseUrl, endpoints, t]);

  return (
    <Panel id="latency-tester" data-testid="docs-latency-tester" className="min-w-0">
      <PanelHeader
        title={<h2 className="text-[16px] font-semibold text-primary">{t("docs.latencyTitle")}</h2>}
        subtitle={t("docs.latencySubtitle")}
        action={
          <Badge tone="neutral" className="text-[12px]">
            {t("docs.latencyNoCredentials")}
          </Badge>
        }
      />
      <div className="p-5">
        <div className="divide-y divide-hairline rounded-control border border-hairline bg-canvas">
          {targets.map((target, index) => (
            <LatencyRow key={target.url} target={target} index={index} />
          ))}
        </div>
      </div>
    </Panel>
  );
}
