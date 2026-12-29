import { apiRequest } from "@/lib/api";
import type {
  ConsoleConfig,
  PortalApiKey,
  PortalOrder,
  PortalOverview,
  PortalPlan,
  PortalPublicModel,
  PortalRemainingSub,
} from "./types";

export const DEFAULT_CONSOLE_CONFIG: ConsoleConfig = {
  registration_enabled: false,
  online_checkout_enabled: false,
  redeem_purchase_url: "",
  portal_modules: {
    overview: true,
    models: true,
    keys: true,
    usage: true,
    tasks: true,
    billing: true,
    plans: true,
    playground: true,
  },
};

export interface PortalWorkspaceData {
  overview: PortalOverview | null;
  billingSummary: BillingSubscriptionSummary | null;
  keys: PortalApiKey[];
  orders: PortalOrder[];
  plans: PortalPlan[];
  models: PortalPublicModel[];
}

export interface BillingSubscriptionSummary {
  base_currency: string;
  active_subscription: PortalRemainingSub | null;
  active_subscriptions?: PortalRemainingSub[];
}

export async function loadPortalWorkspace(
  pm: ConsoleConfig["portal_modules"],
): Promise<PortalWorkspaceData> {
  const [ov, keyRes, orderRes, planRes, modelRes, billingSummary] = await Promise.all([
    pm.overview
      ? apiRequest<PortalOverview>("/api/v1/portal/overview").catch(() => null)
      : Promise.resolve(null),
    pm.keys
      ? apiRequest<{ data?: PortalApiKey[] }>("/api/v1/portal/keys").catch(() => null)
      : null,
    pm.billing
      ? apiRequest<{ data?: PortalOrder[] }>("/api/v1/portal/orders").catch(() => null)
      : null,
    pm.billing && pm.plans
      ? apiRequest<{ data?: PortalPlan[] }>("/api/v1/public/plans").catch(() => null)
      : null,
    pm.overview
      ? apiRequest<{ data?: PortalPublicModel[] }>("/api/v1/public/models").catch(() => null)
      : null,
    pm.billing && !pm.plans && !pm.overview
      ? apiRequest<BillingSubscriptionSummary>("/api/v1/portal/subscriptions?summary=active").catch(() => null)
      : null,
  ]);
  return {
    overview: ov,
    billingSummary,
    keys: keyRes?.data ?? [],
    orders: orderRes?.data ?? [],
    plans: planRes?.data ?? [],
    models: modelRes?.data ?? [],
  };
}
