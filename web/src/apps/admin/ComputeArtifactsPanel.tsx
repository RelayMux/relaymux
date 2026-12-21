import { useState } from "react";
import { ChevronDown, ChevronUp, Copy, FileCode2 } from "lucide-react";
import { Badge, Button, EmptyState, Input, Panel, PanelHeader, useToast } from "@/components/ui";
import { useI18n } from "@/i18n";
import { adminModalityLabel } from "./adminEnums";
import { artifactSpec } from "./computeArtifact";
import { useAdminText } from "./i18n";
import type { ComputeArtifact } from "./types-compute";

export function ComputeArtifactsPanel({
  artifacts,
  onCreate,
}: {
  artifacts: ComputeArtifact[];
  onCreate: (id: string) => void;
}) {
  const ta = useAdminText();
  const { t } = useI18n();
  const { pushToast } = useToast();
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState<string>();
  const rows = artifacts.map((artifact) => ({ artifact, spec: artifactSpec(artifact) })).filter(({ artifact, spec }) =>
    [artifact.name, spec.model_id, spec.gpu, artifact.modality, adminModalityLabel(ta, artifact.modality)]
      .join(" ").toLowerCase().includes(query.trim().toLowerCase())
  );
  const selected = expanded ?? rows[0]?.artifact.id;

  async function copyDigest(digest: string) {
    try {
      await navigator.clipboard.writeText(digest);
      pushToast({ title: t("common.copied"), tone: "healthy" });
    } catch {
      pushToast({ title: t("common.copyFailed"), tone: "warning" });
    }
  }

  return (
    <Panel className="min-w-0">
      <PanelHeader title={ta("computeArtifactsTitle") + " (" + artifacts.length + ")"} />
      <div className="px-5 pb-2">
        <Input
          aria-label={ta("computeFindScript")}
          placeholder={ta("computeFindScript")}
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setExpanded(undefined);
          }}
        />
      </div>
      {!rows.length ? (
        <EmptyState className="py-10" title={ta("computeNoArtifacts")} />
      ) : (
        <ul className="divide-y divide-border px-5">
          {rows.map(({ artifact, spec }) => {
            const open = selected === artifact.id;
            return (
              <li key={artifact.id} className="py-3">
                <div className="flex items-center gap-3">
                  <div className="flex size-9 shrink-0 items-center justify-center rounded-xl bg-surface">
                    <FileCode2 aria-hidden="true" className="size-5 text-primary" />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="break-words font-medium text-fg">{artifact.name}</span>
                      {spec.starter && <Badge>{ta("computeStarter")}</Badge>}
                      {spec.access_mode === "whitelist_only" && <Badge>{ta("computeWhitelist")}</Badge>}
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-x-2 text-[12px] text-fg-2">
                      <span>{adminModalityLabel(ta, artifact.modality)}</span>
                      <span className="tabular-mono">{spec.gpu}</span>
                      {spec.cpu && <span>{spec.cpu} CPU</span>}
                      {spec.memory_mib && <span>{spec.memory_mib / 1024} GiB</span>}
                    </div>
                  </div>
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={artifact.name}
                    aria-expanded={open}
                    onClick={() => setExpanded(open ? "" : artifact.id)}
                  >
                    {open ? <ChevronUp className="size-4" /> : <ChevronDown className="size-4" />}
                  </Button>
                </div>
                {open && (
                  <div className="mt-3 space-y-3">
                    <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-4 gap-y-2 text-[13px] text-fg-2">
                      <dt>{ta("computeDriverLabel")}</dt>
                      <dd>{artifact.driver === "modal" ? "Modal" : artifact.driver} · v{artifact.version}</dd>
                      <dt>{ta("computePublishModelId")}</dt>
                      <dd className="tabular-mono break-all">{spec.model_id}</dd>
                      <dt>{ta("computeProtocol")}</dt>
                      <dd className="tabular-mono break-all">{spec.endpoint_protocol}</dd>
                      <dt>{ta("computeIdle")}</dt>
                      <dd>{spec.scaledown_window_sec}s{spec.gpu_snapshot ? " · GPU Snapshot" : ""}</dd>
                      <dt>{ta("computeWeightsLabel")}</dt>
                      <dd>{artifact.build ? Object.keys(artifact.build.Blueprint.Weights).join(", ") : ta("computeModalWeights")}</dd>
                      <dt>{ta("computeColSha256")}</dt>
                      <dd className="flex min-w-0 flex-wrap items-center gap-2">
                        <code className="break-all text-xs text-fg tabular-mono" title={artifact.artifact_sha256}>
                          {artifact.artifact_sha256.slice(0, 16)}…
                        </code>
                        <Button type="button" size="icon" variant="ghost" className="size-6"
                          aria-label={t("common.copy")} title={ta("computeColSha256")}
                          onClick={() => void copyDigest(artifact.artifact_sha256)}>
                          <Copy aria-hidden="true" className="size-3.5" />
                        </Button>
                      </dd>
                    </dl>
                    {spec.commercial_use_allowed === false && (
                      <p className="text-[12px] text-fg-2">{ta("computeEvaluation")}</p>
                    )}
                    <Button size="sm" variant="outline" disabled={!artifact.enabled} onClick={() => onCreate(artifact.id)}>
                      {ta("computeCreateFromScript")}
                    </Button>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Panel>
  );
}
