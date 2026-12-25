import type { AdminMessageKey, useAdminText } from "./i18n";
import type { ComputeBillingAllocation, ComputeBillingSnapshot } from "./types-compute";

type Text = ReturnType<typeof useAdminText>;

export const currentBillingPeriod = () => new Date().toISOString().slice(0, 7);

export function formatComputeUSD(micro: string): string {
  const value = BigInt(micro);
  const absolute = value < 0n ? -value : value;
  const fraction = String(absolute % 1_000_000n).padStart(6, "0").replace(/0+$/, "").padEnd(2, "0");
  return (value < 0n ? "-$" : "$") + (absolute / 1_000_000n).toString() + "." + fraction;
}

export function billingStatus(bill?: ComputeBillingSnapshot): AdminMessageKey {
  if (!bill || bill.sync_state === "pending") return "billingPending";
  return bill.sync_state === "failed" ? "billingFailed" : "billingSynced";
}

export function billingBasis(bill: NonNullable<ComputeBillingSnapshot["summary"]>): AdminMessageKey {
  return bill.amount_basis === "adjusted" ? "billingAdjusted" : "billingMetered";
}

export function billingTotal(bill: NonNullable<ComputeBillingSnapshot["summary"]>): string {
  return formatComputeUSD(bill.amount_basis === "adjusted" ? bill.adjusted_micro : bill.metered_micro);
}

export function billingAllocation(ta: Text, allocation?: ComputeBillingAllocation): string {
  if (allocation?.metered_micro !== undefined) return formatComputeUSD(allocation.metered_micro) + " USD";
  if (allocation?.detail_status === "no_permission") {
    return ta("billingNoDeploymentDetail") + " · " + ta("billingNoPermission");
  }
  return ta("billingNoDeploymentDetail");
}

export function billingResourceLabel(kind: string): AdminMessageKey {
  switch (kind) {
    case "app": return "billingResourceApp";
    case "pod": return "billingResourcePod";
    case "serverless": return "billingResourceEndpoint";
    default: return "billingUnattributed";
  }
}
