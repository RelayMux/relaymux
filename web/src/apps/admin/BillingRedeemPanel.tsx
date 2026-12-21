import { Ban, Download, Ticket } from "lucide-react";
import { type FormEvent, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Button,
  CodeBlock,
  DataTable,
  Drawer,
  Input,
  Panel,
  PanelHeader,
  type ColumnDef,
} from "@/components/ui";
import { Select, SelectOption } from "@/components/ui/form-controls";
import { ApiError, apiRequest, formatMicroAmount } from "@/lib/api";
import { adminEnumLabel } from "./adminEnums";
import { useCommerceText } from "./commerceI18n";
import { RedeemCodeRowsPanel } from "./RedeemCodeRowsPanel";
import type { AdminPlan, AdminRedeemBatch } from "./types";

function downloadCodeFile(filename: string, data: string, contentType: string) {
  const url = URL.createObjectURL(new Blob([data], { type: contentType }));
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  document.body.append(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function BillingRedeemPanel({
  plans,
  currency,
}: {
  plans: AdminPlan[];
  currency: string;
}) {
  const ta = useCommerceText();
  const [batches, setBatches] = useState<AdminRedeemBatch[]>([]);
  const [msg, setMsg] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [bKind, setBKind] = useState<"wallet" | "plan">("wallet");
  const [bAmount, setBAmount] = useState("10");
  const [bPlanId, setBPlanId] = useState("");
  const [bCount, setBCount] = useState("5");
  const [bExpires, setBExpires] = useState("");
  const [creating, setCreating] = useState(false);
  const [mintErr, setMintErr] = useState("");
  const [mintedBatch, setMintedBatch] = useState<{ id: string; codes: string[]; csv: string } | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [rowsRefreshToken, setRowsRefreshToken] = useState(0);

  const loadBatches = useCallback(async () => {
    try {
      const res = await apiRequest<{ data: AdminRedeemBatch[] }>(
        "/api/v1/admin/redeem-batches",
      );
      const list = res.data ?? [];
      setBatches(list);
      if (list.length > 0 && plans.length > 0) {
        setBPlanId((prev) => prev || plans[0].id);
      }
    } catch (err) {
      setErrMsg(
        err instanceof ApiError ? err.message : ta("commerceBatchesLoadFailed"),
      );
    }
  }, [plans, ta]);

  useEffect(() => {
    void loadBatches();
  }, [loadBatches]);

  function resetBatchDraft() {
    setBKind("wallet");
    setBAmount("10");
    setBPlanId(plans[0]?.id ?? "");
    setBCount("5");
    setBExpires("");
  }

  function openMintDrawer() {
    setMsg("");
    setErrMsg("");
    setMintErr("");
    resetBatchDraft();
    setDrawerOpen(true);
  }

  function closeMintDrawer() {
    if (creating) return;
    setDrawerOpen(false);
    setMintErr("");
    resetBatchDraft();
  }

  function handleDrawerOpenChange(next: boolean) {
    if (next || creating) return;
    closeMintDrawer();
  }

  async function handleCreateBatch(e: FormEvent) {
    e.preventDefault();
    if (creating) return;
    setErrMsg("");
    setMsg("");
    setMintErr("");
    setCreating(true);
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
      const res = await apiRequest<{ batch: AdminRedeemBatch; csv: string; codes: string[] }>(
        "/api/v1/admin/redeem-batches",
        {
          method: "POST",
          body:
            bKind === "wallet"
              ? { kind: "wallet", amount_micro: Math.round(Number(bAmount) * 1_000_000), ...common }
              : { kind: "plan", plan_id: targetPlan, ...common },
        },
      );
      setMintedBatch({ id: res.batch.id, csv: res.csv, codes: res.codes });
      setMsg(
        ta("redeemGeneratedMsg").replace("{count}", String(res.codes.length)),
      );
      setDrawerOpen(false);
      resetBatchDraft();
      setRowsRefreshToken((token) => token + 1);
      await loadBatches();
    } catch (err) {
      setMintErr(err instanceof ApiError ? err.message : ta("redeemCreateFailed"));
    } finally {
      setCreating(false);
    }
  }

  async function handleRevokeBatch(id: string) {
    if (revokingId !== null) return;
    setErrMsg("");
    setMsg("");
    setRevokingId(id);
    try {
      await apiRequest(`/api/v1/admin/redeem-batches/${id}/revoke`, {
        method: "POST",
      });
      setMsg(ta("redeemRevokedMsg").replace("{id}", id));
      setRowsRefreshToken((token) => token + 1);
      await loadBatches();
    } catch (err) {
      setErrMsg(err instanceof ApiError ? err.message : ta("redeemRevokeFailed"));
    } finally {
      setRevokingId(null);
    }
  }

  const batchCols: ColumnDef<AdminRedeemBatch>[] = [
    {
      key: "id",
      header: ta("batchIdCol"),
      mono: true,
      sortable: true,
      sortValue: (r) => r.id,
      cell: (r) => r.id,
    },
    {
      key: "kind",
      header: ta("kindLabel"),
      sortable: true,
      sortValue: (r) => r.kind,
      cell: (r) => <Badge>{adminEnumLabel(ta, r.kind)}</Badge>,
    },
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
      sortable: true,
      sortValue: (r) => r.code_expires_at ?? "",
      cell: (r) =>
        r.code_expires_at ? new Date(r.code_expires_at).toLocaleString() : "--",
    },
    {
      key: "act",
      header: "",
      align: "right",
      hideable: false,
      cell: (r) => (
        <Button
          size="sm"
          variant="ghost"
          disabled={revokingId !== null}
          loading={revokingId === r.id}
          aria-label={ta("revokeBtn")}
          onClick={() => void handleRevokeBatch(r.id)}
        >
          <Ban className="h-3.5 w-3.5 text-negative-fg" />
        </Button>
      ),
    },
  ];

  const targetPlan = bPlanId || plans[0]?.id || "";

  return (
    <div className="space-y-6">
      {msg ? (
        <div
          role="status"
          aria-live="polite"
          className="rounded-md bg-positive-bg px-3 py-2 text-[14px] text-positive-fg"
        >
          {msg}
        </div>
      ) : null}
      {errMsg ? (
        <div
          role="alert"
          className="rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg"
        >
          {errMsg}
        </div>
      ) : null}

      {mintedBatch ? (
        <section className="space-y-2">
          <div>
            <h2 className="text-[16px] font-semibold text-fg">
              {ta("commerceMintOneTimeTitle")}
            </h2>
            <p className="mt-0.5 text-[13px] leading-5 text-fg-2">
              {ta("commerceMintOneTimeDesc")}
            </p>
          </div>
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" size="sm" data-testid="download-redeem-txt"
              onClick={() => downloadCodeFile(`${mintedBatch.id}.txt`, `${mintedBatch.codes.join("\n")}\n`, "text/plain;charset=utf-8")}>
              <Download className="h-3.5 w-3.5" aria-hidden="true" />
              {ta("commerceRedeemDownloadTxt")}
            </Button>
            <Button variant="secondary" size="sm" data-testid="download-redeem-csv"
              onClick={() => downloadCodeFile(`${mintedBatch.id}.csv`, mintedBatch.csv, "text/csv;charset=utf-8")}>
              <Download className="h-3.5 w-3.5" aria-hidden="true" />
              {ta("commerceRedeemDownloadCsv")}
            </Button>
          </div>
          <CodeBlock
            code={mintedBatch.csv}
            copyLabel={ta("copyCsvLabel")}
            copiedLabel={ta("copiedLabel")}
          />
        </section>
      ) : null}

      <Panel>
        <PanelHeader
          title={ta("redemptionBatchesTitle")}
          action={
            <Button
              size="sm"
              variant="primary"
              onClick={openMintDrawer}
              data-testid="create-batch"
            >
              <Ticket className="h-3.5 w-3.5" />
              <span>{ta("redeemMintTitle")}</span>
            </Button>
          }
        />
        <div className="p-4 md:p-5">
          <DataTable
            columns={batchCols}
            rows={batches}
            rowKey={(r) => r.id}
            emptyMessage={ta("redeemBatchesEmpty")}
            framed={false}
            enableColumnToggle
            pageSizeOptions={[20, 50, 100]}
          />
        </div>
      </Panel>

      <RedeemCodeRowsPanel
        refreshToken={rowsRefreshToken}
        currency={currency}
        onBatchesChanged={loadBatches}
      />

      <Drawer
        open={drawerOpen}
        onOpenChange={handleDrawerOpenChange}
        title={ta("redeemMintTitle")}
        subtitle={ta("commerceMintDrawerDesc")}
        footer={
          <>
            <Button variant="ghost" disabled={creating} onClick={closeMintDrawer}>
              {ta("cancel")}
            </Button>
            <Button
              type="submit"
              form="redeem-batch-form"
              variant="primary"
              loading={creating}
              disabled={bKind === "plan" && !targetPlan}
            >
              {ta("generateCodesBtn")}
            </Button>
          </>
        }
      >
        {mintErr ? (
          <div
            role="alert"
            className="mb-4 rounded-md bg-negative-bg px-3 py-2 text-[14px] text-negative-fg"
          >
            {mintErr}
          </div>
        ) : null}
        <form id="redeem-batch-form" onSubmit={handleCreateBatch} className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Select
            id="redeem-kind"
            label={ta("kindLabel")}
            value={bKind}
            onChange={(value) => setBKind(value as "wallet" | "plan")}
          >
            <SelectOption value="wallet">{ta("walletCreditsOption")}</SelectOption>
            <SelectOption value="plan">{ta("subscriptionPlanOption")}</SelectOption>
          </Select>
          <Input
            id="redeem-count"
            label={ta("codeCountLabel")}
            type="number"
            min="1"
            max="1000"
            value={bCount}
            onChange={(e) => setBCount(e.target.value)}
            className="tabular-mono"
            required
          />
          <Input
            id="redeem-expires"
            label={ta("codeExpiresAt")}
            type="datetime-local"
            value={bExpires}
            onChange={(e) => setBExpires(e.target.value)}
            containerClassName="sm:col-span-2"
          />
          {bKind === "wallet" ? (
            <Input
              id="redeem-amount"
              label={ta("amountWithCurLabel").replace("{cur}", currency || ta("currencyBase"))}
              value={bAmount}
              onChange={(e) => setBAmount(e.target.value)}
              className="tabular-mono"
              required
              containerClassName="sm:col-span-2"
            />
          ) : (
            <div className="sm:col-span-2">
              <Select
                id="redeem-plan"
                label={ta("targetPlanLabel")}
                value={targetPlan}
                onChange={setBPlanId}
                disabled={plans.length === 0}
              >
                {plans.map((p) => (
                  <SelectOption key={p.id} value={p.id}>
                    {p.name} (v{p.revision})
                  </SelectOption>
                ))}
              </Select>
            </div>
          )}
        </form>
      </Drawer>
    </div>
  );
}
