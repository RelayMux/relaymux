import { apiRequest } from "@/lib/api";
import type {
  ConsoleConfig,
  PortalApiKey,
  PortalOrder,
  PortalOverview,
  PortalPlan,
  PortalPublicModel,
} from "./types";

export const DEFAULT_CONSOLE_CONFIG: ConsoleConfig = {
  registration_enabled: false,
  portal_modules: {
    overview: true,
    models: true,
    keys: true,
    usage: true,
    tasks: true,
    billing: true,
    playground: true,
  },
};

export interface PortalWorkspaceData {
  overview: PortalOverview | null;
  keys: PortalApiKey[];
  orders: PortalOrder[];
  plans: PortalPlan[];
  models: PortalPublicModel[];
}

export async function loadPortalWorkspace(
  pm: ConsoleConfig["portal_modules"],
): Promise<PortalWorkspaceData> {
  const [ov, keyRes, orderRes, planRes, modelRes] = (await Promise.all([
    pm.overview
      ? apiRequest<PortalOverview>("/api/v1/portal/overview").catch(() => null)
      : Promise.resolve(null),
    pm.keys
      ? apiRequest<{ data?: PortalApiKey[] }>("/api/v1/portal/keys").catch(() => ({}))
      : Promise.resolve({}),
    pm.billing
      ? apiRequest<{ data?: PortalOrder[] }>("/api/v1/portal/orders").catch(() => ({}))
      : Promise.resolve({}),
    pm.billing
      ? apiRequest<{ data?: PortalPlan[] }>("/api/v1/public/plans").catch(() => ({}))
      : Promise.resolve({}),
    pm.overview
      ? apiRequest<{ data?: PortalPublicModel[] }>("/api/v1/public/models").catch(() => ({}))
      : Promise.resolve({}),
  ])) as [
    PortalOverview | null,
    { data?: PortalApiKey[] },
    { data?: PortalOrder[] },
    { data?: PortalPlan[] },
    { data?: PortalPublicModel[] },
  ];
  return {
    overview: ov,
    keys: keyRes.data ?? [],
    orders: orderRes.data ?? [],
    plans: planRes.data ?? [],
    models: modelRes.data ?? [],
  };
}
