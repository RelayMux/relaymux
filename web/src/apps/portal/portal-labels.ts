import type { SurfaceKey } from "@/i18n/en-surface";

export const TABLE_PAGE_SIZE_OPTIONS = [20, 50, 100];

const STATUS_KEYS: Record<string, SurfaceKey> = {
  active: "surface.statusActive",
  disabled: "surface.statusDisabled",
  revoked: "surface.statusRevoked",
  expired: "surface.statusExpired",
  pending: "surface.statusPending",
  paid: "surface.statusPaid",
  cancelled: "surface.statusCancelled",
  completed: "surface.statusCompleted",
  failed: "surface.statusFailed",
  queued: "surface.statusQueued",
  submitting: "surface.statusSubmitting",
  in_progress: "surface.statusInProgress",
};

const FUNDING_KEYS: Record<string, SurfaceKey> = {
  wallet: "surface.fundingWallet",
  subscription: "surface.fundingSubscription",
};

const ROLE_KEYS: Record<string, SurfaceKey> = {
  admin: "surface.roleAdmin",
  user: "surface.roleUser",
};

type SurfaceTranslate = (key: SurfaceKey) => string;

export function statusLabel(value: string, tx: SurfaceTranslate): string {
  const key = STATUS_KEYS[value];
  return key ? tx(key) : value;
}

export function fundingLabel(value: string, tx: SurfaceTranslate): string {
  const key = FUNDING_KEYS[value];
  return key ? tx(key) : value || tx("surface.fundingWallet");
}

export function roleLabel(value: string, tx: SurfaceTranslate): string {
  const key = ROLE_KEYS[value];
  return key ? tx(key) : value;
}
