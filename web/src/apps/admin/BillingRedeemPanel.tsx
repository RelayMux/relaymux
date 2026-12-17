import { Ban, Ticket } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  CodeBlock,
  DataTable,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useAdminText } from "./i18n";
import type { AdminPlan, AdminRedeemBatch } from "./types";

export function BillingRedeemPanel({
  plans,
  currency,
}: {
  plans: AdminPlan[];
  currency: string;
}) {
  const ta = useAdminText();
  const [batches, setBatches] = useState<AdminRedeemBatch[]>([]);
  const [bKind, setBKind] = useState<"wallet" | "plan">("wallet");
  const [bAmount, setBAmount] = useState("10");
  const [bPlanId, setBPlanId] = useState("");
  const [bCount, setBCount] = useState("5");
  const [bExpires, setBExpires] = useState("");
  const [mintedCsv, setMintedCsv] = useState("");
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");

  const loadBatches = useCallback(async () => {
    const res = await apiRequest<{ data: AdminRedeemBatch[] }>("/api/v1/admin/redeem-batches");
    setBatches(res.data ?? []);
    if ((res.data ?? []).length > 0 && plans.length > 0) {
      setBPlanId((prev) => prev || plans[0].id);
    }
  }, [plans]);

  useEffect(() => {
    void loadBatches();
  }, [loadBatches]);

  async function handleCreateBatch(e: FormEvent) {
    e.preventDefault();
    setErrMsg("");
    setMsg("");
    try {
      const expiresDate = new Date(bExpires);
      const codeExpiresAt =
        bExpires.trim() !== "" && !Number.isNaN(expiresDate.getTime())
          ? expiresDate.toISOString()
          : undefined;
      const common = {
        code_count: Number(bCount),
        ...(codeExpiresAt ? { code_expires_at: codeExpiresAt } : {}),
      };
      const targetPlan = bPlanId || plans[0]?.id || "";
      const res = await apiRequest<{ csv: string; codes: string[] }>("/api/v1/admin/redeem-batches", {
        method: "POST",
        body:
          bKind === "wallet"
            ? { kind: "wallet", amount_micro: Math.round(Number(bAmount) * 1_000_000), ...common }
            : { kind: "plan", plan_id: targetPlan, ...common },
      });
      setBExpires("");
      setMintedCsv(res.csv);
      setMsg(ta("redeemGeneratedMsg").replace("{count}", String(res.codes.length)));
      await loadBatches();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("redeemCreateFailed"));
    }
  }

  async function handleRevokeBatch(id: string) {
    setErrMsg("");
    try {
      await apiRequest(`/api/v1/admin/redeem-batches/${id}/revoke`, { method: "POST" });
      setMsg(ta("redeemRevokedMsg").replace("{id}", id));
      await loadBatches();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("redeemRevokeFailed"));
    }
  }

  const batchCols: ColumnDef<AdminRedeemBatch>[] = [
    { key: "id", header: ta("batchIdCol"), mono: true, cell: (r) => r.id },
    { key: "kind", header: ta("kindLabel"), cell: (r) => <Badge>{adminEnumLabel(ta, r.kind)}</Badge> },
    {
      key: "value",
      header: ta("valuePlanCol"),
      mono: true,
      cell: (r) =>
        r.kind === "wallet" && r.amount_micro
          ? formatMicroAmount(r.amount_micro, currency)
          : `${r.plan_id ?? ""} v${r.plan_revision ?? ""}`,
    },
    {
      key: "counts",
      header: ta("usedRevokedTotalCol"),
      mono: true,
      align: "right",
      cell: (r) => `${r.redeemed_count} / ${r.revoked_count} / ${r.code_count}`,
    },
    {
      key: "expires",
      header: ta("codeExpiryCol"),
      cell: (r) => (r.code_expires_at ? new Date(r.code_expires_at).toLocaleString() : "--"),
    },
    {
      key: "act",
      header: "",
      align: "right",
      cell: (r) => (
        <Button size="sm" variant="ghost" aria-label={ta("revokeBtn")} onClick={() => void handleRevokeBatch(r.id)}>
          <Ban className="h-3.5 w-3.5 text-danger" />
        </Button>
      ),
    },
  ];

  return (
    <div className="space-y-6">
      {msg ? (
        <div className="rounded-control border border-healthy-border bg-healthy-subtle px-3 py-2 text-[14px] text-healthy">
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div role="alert" className="rounded-control border border-danger-border bg-danger-subtle px-3 py-2 text-[14px] text-danger">
          {errMsg}
        </div>
      ) : null}

      <Panel className="p-5">
        <div className="flex items-center gap-2">
          <Ticket className="h-4 w-4 text-accent" />
          <h2 className="text-[16px] font-semibold text-primary">{ta("redeemMintTitle")}</h2>
        </div>
        <form onSubmit={handleCreateBatch} className="mt-4 grid grid-cols-1 gap-3 md:grid-cols-4">
          <div className="flex flex-col gap-1.5">
            <label htmlFor="redeem-kind" className="text-[12px] font-medium text-secondary">{ta("kindLabel")}</label>
            <select
              id="redeem-kind"
              value={bKind}
              onChange={(e) => setBKind(e.target.value as "wallet" | "plan")}
              className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
            >
              <option value="wallet">{ta("walletCreditsOption")}</option>
              <option value="plan">{ta("subscriptionPlanOption")}</option>
            </select>
          </div>
          <Input label={ta("codeCountLabel")} type="number" min="1" max="1000" value={bCount} onChange={(e) => setBCount(e.target.value)} className="tabular-mono" required />
          <Input label={ta("codeExpiresAt")} type="datetime-local" value={bExpires} onChange={(e) => setBExpires(e.target.value)} containerClassName="md:col-span-2" />
          {bKind === "wallet" ? (
            <Input label={ta("amountWithCurLabel").replace("{cur}", currency || ta("currencyBase"))} value={bAmount} onChange={(e) => setBAmount(e.target.value)} className="tabular-mono" containerClassName="md:col-span-2" required />
          ) : (
            <div className="flex flex-col gap-1.5 md:col-span-2">
              <label htmlFor="redeem-plan" className="text-[12px] font-medium text-secondary">{ta("targetPlanLabel")}</label>
              <select
                id="redeem-plan"
                value={bPlanId || plans[0]?.id || ""}
                onChange={(e) => setBPlanId(e.target.value)}
                className="h-9 rounded-control border border-hairline bg-panel px-2.5 text-[14px] text-primary"
              >
                {plans.map((p) => (
                  <option key={p.id} value={p.id}>{p.name} (v{p.revision})</option>
                ))}
              </select>
            </div>
          )}
          <div className="flex items-end md:col-span-4 md:justify-end">
            <Button type="submit" variant="primary">{ta("generateCodesBtn")}</Button>
          </div>
        </form>
        {mintedCsv ? (
          <div className="mt-3">
            <CodeBlock code={mintedCsv} copyLabel={ta("copyCsvLabel")} copiedLabel={ta("copiedLabel")} />
          </div>
        ) : null}
      </Panel>

      <Panel>
        <PanelHeader title={ta("redemptionBatchesTitle")} />
        <div className="overflow-x-auto p-4 md:p-5">
          <DataTable
            columns={batchCols}
            rows={batches}
            rowKey={(r) => r.id}
            emptyMessage={ta("redeemBatchesEmpty")}
            framed={false}
          />
        </div>
      </Panel>
    </div>
  );
}
