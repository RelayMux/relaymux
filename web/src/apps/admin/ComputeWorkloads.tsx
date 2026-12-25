import { useState } from "react";
import { Button, Drawer, Input, Panel, PanelHeader, StatusDot } from "@/components/ui";
import { Checkbox, Select, SelectOption, TextArea } from "@/components/ui/form-controls";
import { ApiError, apiRequest } from "@/lib/api";
import { billingAllocation } from "./computeBilling";
import { useAdminText } from "./i18n";
import type {
  ComputeArtifact,
  ComputeBillingAllocation,
  ComputeConnection,
  ComputeDeployment,
  Flow,
  WorkloadBuild,
  WorkloadInventory,
} from "./types-compute";

const base = "/api/v1/admin/compute/";
const pretty = (value: unknown) => JSON.stringify(value, null, 2);

type Plan = {
  blueprint: string;
  runtime: string;
  build: string;
  target: WorkloadBuild["Target"];
  artifact: ComputeArtifact;
  registered: boolean;
};
type Trial = { pending?: boolean; job_id?: string; png?: string; text?: string; width?: number; height?: number };

export function ComputeWorkloads({
  inventory,
  connections,
  deployments,
  leaseBilling,
  enabled,
  reload,
  create,
}: {
  inventory: WorkloadInventory;
  connections: ComputeConnection[];
  deployments: ComputeDeployment[];
  leaseBilling: Record<string, ComputeBillingAllocation>;
  enabled: boolean;
  reload: () => Promise<void>;
  create: (id: string) => void;
}) {
  const ta = useAdminText();
  const [engine, setEngine] = useState("comfyui");
  const [name, setName] = useState("sdxl-turbo");
  const [version, setVersion] = useState("1.0.0");
  const [graph, setGraph] = useState(pretty(inventory.starter.graph));
  const [fields, setFields] = useState(pretty(inventory.starter.fields));
  const [output, setOutput] = useState(inventory.starter.output);
  const [conn, setConn] = useState("");
  const [mode, setMode] = useState("serverless");
  const [snapshot, setSnapshot] = useState("off");
  const [flashboot, setFlashboot] = useState("OFF");
  const [idle, setIdle] = useState("180");
  const [region, setRegion] = useState("");
  const [plan, setPlan] = useState<Plan>();
  const [planKey, setPlanKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState<{ action: string; id: string }>();
  const [leaseKey, setLeaseKey] = useState("");
  const runtime = inventory.runtimes.find((r) => r.Engine === engine);
  const account = connections.find((c) => c.id === conn);
  const formKey = JSON.stringify([name, version, graph, fields, output, engine, conn, mode, region, snapshot, flashboot, idle]);
  const checked = planKey === formKey && plan;

  function copy(flow: Flow) {
    setEngine("comfyui");
    setGraph(pretty(flow.graph));
    setFields(pretty(flow.fields));
    setOutput(flow.output);
  }
  async function run(fn: () => Promise<void>) {
    if (busy) return;
    setError("");
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : ta("wlBadJSON"));
    } finally {
      setBusy(false);
    }
  }
  function preflight(save: boolean) {
    const key = formKey;
    void run(async () => {
      setPlan(undefined);
      const result = await apiRequest<Plan>(base + "workloads/" + (save ? "register" : "preflight"), {
        method: "POST",
        body: {
          name,
          version,
          engine,
          mode,
          connection_id: conn,
          snapshot_mode: account?.driver === "modal" ? snapshot : undefined,
          flashboot: account?.driver === "runpod" && mode === "serverless" ? flashboot : undefined,
          idle_seconds: mode === "serverless" ? Number(idle) : undefined,
          region,
          runtime,
          workflow:
            engine === "comfyui" ? { graph: JSON.parse(graph), fields: JSON.parse(fields), output } : undefined,
        },
      });
      setPlan(result);
      setPlanKey(key);
      if (save) await reload();
    });
  }
  function resource(action: string, id: string) {
    if (action === "acquire" || action === "release" || action === "delete_volume") {
      setConfirm({ action, id });
      return;
    }
    execute(action, id);
  }
  function execute(action: string, id: string) {
    void run(async () => {
      setConfirm(undefined);
      try {
        const rent = action === "acquire";
        await apiRequest(base + "leases" + (rent ? "" : "/" + encodeURIComponent(id) + "/" + action), {
          method: "POST",
          body: {
            confirm: action,
            artifact_id: rent ? id : undefined,
            idempotency_key: rent ? leaseKey : undefined,
          },
        });
        if (rent) setLeaseKey("");
      } finally {
        await reload();
      }
    });
  }
  return (
    <div className="space-y-6">
      {error && (
        <p role="alert" className="break-words text-negative-fg">
          {error}
        </p>
      )}
      <div className="grid min-w-0 grid-cols-1 gap-4 xl:grid-cols-2">
        <Panel className="min-w-0">
          <PanelHeader title={ta("wlRuntime")} />
          <div className="space-y-4 px-5 pb-5">
            <Select
              id="wl-engine"
              label={ta("wlEngine")}
              value={engine}
              onChange={(v) => {
                setEngine(v);
                setName(v === "comfyui" ? "sdxl-turbo" : "qwen2.5-0.5b");
              }}
            >
              <SelectOption value="comfyui">ComfyUI · 0.3.65</SelectOption>
              <SelectOption value="vllm">vLLM · 0.10.2</SelectOption>
            </Select>
            <StatusDot
              tone={inventory.ready[engine] ? "healthy" : "warning"}
              label={ta(inventory.ready[engine] ? "wlPinned" : "wlMissing")}
            />
            <p className="break-words text-[13px] text-fg-2">
              {Object.entries(runtime?.Dependencies ?? {})
                .map(([k, v]) => k + " " + v)
                .join(" · ")}
            </p>
            {engine === "comfyui" && (
              <>
                <p className="break-words text-[13px] text-fg-2">
                  {Object.keys(runtime?.Nodes ?? {}).join(" · ")}
                </p>
                <div className="flex flex-wrap gap-2">
                  <Button onClick={() => copy(inventory.starter)}>{ta("wlExample")}</Button>
                  <Button
                    onClick={() => {
                      const next = structuredClone(inventory.starter);
                      next.graph["8"] = {
                        class_type: "ImageScale",
                        inputs: {
                          image: ["6", 0],
                          width: 768,
                          height: 768,
                          upscale_method: "bicubic",
                          crop: "disabled",
                        },
                      };
                      next.graph["7"] = {
                        class_type: "SaveImage",
                        inputs: { images: ["8", 0], filename_prefix: "relaymux_out" },
                      };
                      copy(next);
                      setName("sdxl-resized");
                    }}
                  >
                    {ta("wlSecond")}
                  </Button>
                </div>
                <p className="break-all text-[12px] text-fg-2">
                  {ta("computeWeightsLabel")} · {Object.keys(inventory.checkpoints).join(", ")}
                </p>
                <TextArea
                  id="wl-graph"
                  label={ta("wlGraph")}
                  value={graph}
                  onChange={(e) => setGraph(e.target.value)}
                  rows={9}
                />
                <TextArea
                  id="wl-fields"
                  label={ta("wlFields")}
                  value={fields}
                  onChange={(e) => setFields(e.target.value)}
                  rows={6}
                />
                <Input
                  id="wl-output"
                  label={ta("wlOutput")}
                  value={output}
                  onChange={(e) => setOutput(e.target.value)}
                />
              </>
            )}
            <div className="grid gap-3 sm:grid-cols-2">
              <Input
                id="wl-name"
                label={ta("nameLabel")}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
              <Input
                id="wl-version"
                label={ta("wlVersion")}
                value={version}
                onChange={(e) => setVersion(e.target.value)}
              />
            </div>
          </div>
        </Panel>
        <div className="min-w-0 space-y-4">
          <Panel>
            <PanelHeader title={ta("wlTarget")} />
            <div className="space-y-4 px-5 pb-5">
              <Select
                id="wl-account"
                label={ta("computeConnectionLabel")}
                value={conn}
                onChange={(v) => {
                  setConn(v);
                  setMode("serverless");
                  setSnapshot("off");
                  setFlashboot("OFF");
                  setIdle("180");
                  setRegion(connections.find((c) => c.id === v)?.driver === "modal" ? "auto" : "");
                }}
              >
                {connections
                  .filter((c) => c.enabled)
                  .map((c) => (
                    <SelectOption key={c.id} value={c.id}>
                      {c.name} · {c.driver}
                    </SelectOption>
                  ))}
              </Select>
              <Select id="wl-mode" label={ta("wlMode")} value={mode} onChange={setMode}>
                <SelectOption value="serverless">
                  {account?.driver === "runpod" ? "Serverless · ADA_24" : "Serverless · L4"}
                </SelectOption>
                {account?.driver === "runpod" && <SelectOption value="dedicated">Pod · RTX 4090</SelectOption>}
              </Select>
              {mode === "serverless" && account && (
                <>
                  {account.driver === "modal" ? (
                    <Select id="wl-snapshot" label={ta("wlSnapshot")} value={snapshot} onChange={setSnapshot}>
                      <SelectOption value="off">{ta("wlOff")}</SelectOption>
                      <SelectOption value="cpu">CPU Snapshot</SelectOption>
                      <SelectOption value="gpu">GPU Snapshot</SelectOption>
                    </Select>
                  ) : (
                    <Select id="wl-flashboot" label="FlashBoot" value={flashboot} onChange={setFlashboot}>
                      <SelectOption value="OFF">{ta("wlOff")}</SelectOption>
                      <SelectOption value="FLASHBOOT">FlashBoot</SelectOption>
                    </Select>
                  )}
                  <Input id="wl-idle" label={ta("wlIdle")} type="number" min={2} max={1800}
                    value={idle} onChange={(e) => setIdle(e.target.value)} />
                </>
              )}
              <Input
                id="wl-region"
                label={ta("wlRegion")}
                value={region}
                disabled={account?.driver === "modal"}
                onChange={(e) => setRegion(e.target.value)}
              />
              <p className="text-[13px] text-fg-2">{ta("wlPolicy")}</p>
              {inventory.preparation_configured === false && (
                <p role="alert">{ta("wlMissingDirectory")}</p>
              )}
              {inventory.preparation_required && (
                <p className="break-all text-[13px] text-fg-2">
                  {ta("wlPreparation")} · {conn}
                </p>
              )}
              <div className="flex flex-wrap gap-2">
                <Button disabled={busy || !enabled || !account || !region || inventory.preparation_configured === false ||
                  (mode === "serverless" && (!Number.isInteger(Number(idle)) || Number(idle) < 2 || Number(idle) > 1800))} onClick={() => preflight(false)}>
                  {ta("wlCheck")}
                </Button>
                <Button
                  variant="primary"
                  disabled={busy || !checked || checked.registered}
                  onClick={() => preflight(true)}
                >
                  {ta("wlRegister")}
                </Button>
              </div>
              {checked && (
                <div className="space-y-2 break-all text-[12px] text-fg-2">
                  <p>
                    {ta("wlBlueprint")} · {checked.blueprint}
                  </p>
                  <p>
                    {ta("wlRuntime")} · {checked.runtime}
                  </p>
                  <p>
                    {ta("computeArtifactLabel")} · {checked.build}
                  </p>
                  {checked.target?.prepared && (
                    <p>
                      {ta("wlPrepared")} · {checked.target.prepared.volume} ·{" "}
                      {(checked.target.prepared.weight_bytes / 2 ** 30).toFixed(2)} GiB ·{" "}
                      {checked.target.prepared.image_runtime || checked.target.prepared.archive}
                    </p>
                  )}
                  {checked.registered && (
                    <Button onClick={() => create(checked.artifact.id)}>{ta("computeNewDeployment")}</Button>
                  )}
                </div>
              )}
            </div>
          </Panel>
          <Panel>
            <PanelHeader title={ta("wlRegistered")} />
            <div className="space-y-3 px-5 pb-5">
              {Object.keys(inventory.builds).length === 0 && <p>{ta("wlEmpty")}</p>}
              {Object.values(inventory.builds).some((b) => b.Target.Mode === "dedicated") && (
                <Input
                  id="wl-rent-key"
                  label={ta("wlRentKey")}
                  value={leaseKey}
                  onChange={(e) => setLeaseKey(e.target.value)}
                />
              )}
              {Object.entries(inventory.builds).map(([id, b]) => (
                <div key={id} className="space-y-2 break-all">
                  <p>
                    {b.Blueprint.Name} · {b.Blueprint.Version} · {b.Target.GPU} · {b.Target.Region} ·{" "}
                    {connections.find((c) => c.id === b.Target.ConnectionID)?.name}
                  </p>
                  <p className="text-[12px] text-fg-2">
                    {Object.keys(b.Blueprint.Weights).join(", ")} · {id.slice(-12)}
                  </p>
                  <div className="flex flex-wrap gap-2">
                    {b.Blueprint.Workflow && (
                      <Button
                        size="sm"
                        onClick={() => {
                          copy(b.Blueprint.Workflow!);
                          setName(b.Blueprint.Name);
                          setVersion(b.Blueprint.Version);
                        }}
                      >
                        {ta("wlReuse")}
                      </Button>
                    )}
                    {b.Target.Mode === "dedicated" && (
                      <Button
                        size="sm"
                        disabled={busy || !enabled || !leaseKey.trim()}
                        onClick={() => resource("acquire", id)}
                      >
                        {ta("wlRent")}
                      </Button>
                    )}
                    <Button size="sm" onClick={() => create(id)}>
                      {ta("computeNewDeployment")}
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          </Panel>
          <Panel>
            <PanelHeader title={ta("wlLease")} />
            <div className="space-y-3 px-5 pb-5">
              {!inventory.leases.length && <p>{ta("wlNoLease")}</p>}
              {inventory.leases.map((l) => {
                const users = deployments.filter((d) => d.lease_id === l.ID && d.lifecycle_state !== "stopped");
                return (
                  <div className="space-y-2 break-all" key={l.ID}>
                    <p>
                      {l.RemoteID || l.ID} · {l.State} · {l.Target.GPU} · {l.Target.Region}
                    </p>
                    <p>
                      {ta("wlCost")} {l.CostMicro} · {ta("wlUsers")}{" "}
                      {users.map((d) => d.slug).join(", ") || "—"}
                    </p>
                    <p className="text-sm">{ta("billingMonthSpend")} · {billingAllocation(ta, leaseBilling[l.ID])}</p>
                    <div className="flex flex-wrap gap-2">
                      {l.PendingAction && (
                        <Button size="sm" disabled={busy || !enabled} onClick={() => resource("observe", l.ID)}>
                          {ta("computeReconcileBtn")}
                        </Button>
                      )}
                      {l.RemoteID && (
                        <Button size="sm" disabled={busy || !enabled} onClick={() => resource("billing", l.ID)}>
                          {ta("wlBill")}
                        </Button>
                      )}
                      {l.State === "active" && (
                        <Button
                          size="sm"
                          disabled={busy || !enabled || users.length > 0}
                          onClick={() => resource("release", l.ID)}
                        >
                          {ta("wlRelease")}
                        </Button>
                      )}
                      {l.State === "released" && l.VolumeID && (
                        <Button
                          size="sm"
                          disabled={busy || !enabled}
                          onClick={() => resource("delete_volume", l.ID)}
                        >
                          {ta("wlDeleteVolume")}
                        </Button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          </Panel>
        </div>
      </div>
      <Drawer
        open={Boolean(confirm)}
        onOpenChange={(v) => {
          if (!v) setConfirm(undefined);
        }}
        title={ta("wlConfirm")}
        footer={
          <>
            <Button onClick={() => setConfirm(undefined)}>{ta("cancel")}</Button>
            <Button
              variant="primary"
              disabled={busy}
              onClick={() => confirm && execute(confirm.action, confirm.id)}
            >
              {ta("wlConfirm")}
            </Button>
          </>
        }
      >
        <p className="break-all">
          {confirm?.action} · {confirm?.id}
        </p>
        <p>{ta("wlRisk")}</p>
      </Drawer>
    </div>
  );
}

export function TrialDrawer({ deployment, pendingJob, onClose }: { deployment: ComputeDeployment; pendingJob?: string; onClose: () => void }) {
  const ta = useAdminText();
  const [inputs, setInputs] = useState('{"prompt":"A mountain lake"}');
  const slot = "compute-trial-" + deployment.id + "-" + deployment.revision;
  const [key, setKey] = useState(() => sessionStorage.getItem(slot) || crypto.randomUUID());
  const [job, setJob] = useState(pendingJob);
  const [pending, setPending] = useState(() => Boolean(pendingJob) || sessionStorage.getItem(slot) !== null);
  const [accepted, setAccepted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [result, setResult] = useState<Trial>();
  async function trial() {
    setBusy(true);
    setErr("");
    setResult(undefined);
    try {
      const body = { inputs: JSON.parse(inputs), idempotency_key: key };
      sessionStorage.setItem(slot, key);
      const next = await apiRequest<Trial>(base + "deployments/" + encodeURIComponent(deployment.id) + "/trial", {
        method: "POST",
        body: pending ? { lookup: true, idempotency_key: key, job_id: job } : body,
      });
      setResult(next);
      setJob(next.pending ? next.job_id : undefined);
      setPending(Boolean(next.pending));
      if (!next.pending) {
        sessionStorage.removeItem(slot);
        setKey(crypto.randomUUID());
      }
    } catch (e) {
      if (e instanceof ApiError && [400, 404, 409, 502].includes(e.status)) {
        sessionStorage.removeItem(slot);
        setJob(undefined);
        setPending(false);
        setKey(crypto.randomUUID());
      } else if (sessionStorage.getItem(slot)) {
        setPending(true);
      }
      setErr(e instanceof ApiError ? e.message : ta("wlBadJSON"));
    } finally {
      setBusy(false);
      setAccepted(false);
    }
  }
  return (
    <Drawer
      open
      onOpenChange={(v) => {
        if (!v) onClose();
      }}
      title={ta("wlTrial") + " · " + deployment.slug}
      footer={
        <Button variant="primary" onClick={() => void trial()} disabled={(!accepted && !pending) || busy} loading={busy}>
          {ta(pending ? "wlResume" : "wlTrial")}
        </Button>
      }
    >
      <div className="space-y-4">
        <TextArea
          id="trial-body"
          disabled={pending || busy}
          label={ta("wlInputs")}
          rows={7}
          value={inputs}
          onChange={(e) => setInputs(e.target.value)}
        />
        {pending ? (
          <p role="status" className="break-all">{ta("wlPending")} {job}</p>
        ) : (
          <Checkbox checked={accepted} onChange={(e) => setAccepted(e.target.checked)}>
            {ta("wlTrialCost")}
          </Checkbox>
        )}
        {err && <p role="alert">{err}</p>}
        {result?.text && <p className="break-words">{result.text}</p>}
        {result?.png && (
          <img alt={ta("wlTrial")} className="w-full" src={"data:image/png;base64," + result.png} />
        )}
      </div>
    </Drawer>
  );
}
