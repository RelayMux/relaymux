import {
  CreditCard,
  KeyRound,
  Layers,
  LayoutGrid,
  ListChecks,
  Play,
  ReceiptText,
  ShieldCheck,
  type LucideIcon,
} from "lucide-react";
import { createElement, type ReactNode } from "react";
import type { NavItem } from "@/components/shell/app-shell";
import type { MessageKey } from "@/i18n/en";
import { resolveSubSection } from "@/lib/router";
import type { ConsoleConfig } from "./types";

export const PORTAL_ROUTES = [
  "overview",
  "models",
  "pricing",
  "keys",
  "usage",
  "tasks",
  "playground",
  "billing",
  "account",
] as const;

export type PortalSection =
  | "overview"
  | "models"
  | "keys"
  | "usage"
  | "tasks"
  | "playground"
  | "billing"
  | "account";

export function resolvePortalSection(pathname: string): PortalSection {
  const raw = resolveSubSection(pathname, "portal", PORTAL_ROUTES, "overview");
  return raw === "pricing" ? "models" : (raw as PortalSection);
}

export function isPortalRegisterRoute(pathname: string): boolean {
  return pathname.split("?")[0].split("#")[0].replace(/\/+$/, "") === "/portal/register";
}

export interface PortalNavMeta {
  label: string;
  icon: ReactNode;
}

const ICONS: Record<PortalSection, LucideIcon> = {
  overview: LayoutGrid,
  models: Layers,
  keys: KeyRound,
  usage: ReceiptText,
  tasks: ListChecks,
  playground: Play,
  billing: CreditCard,
  account: ShieldCheck,
};

function navIcon(section: PortalSection): ReactNode {
  return createElement(ICONS[section], { className: "h-4 w-4" });
}

export function buildPortalNavigation(
  t: (key: MessageKey) => string,
  mods: ConsoleConfig["portal_modules"],
): {
  meta: Record<PortalSection, PortalNavMeta>;
  navItems: NavItem[];
  activeNavFor: (section: PortalSection) => PortalNavMeta;
} {
  const meta: Record<PortalSection, PortalNavMeta> = {
    overview: { label: t("portal.overview"), icon: navIcon("overview") },
    models: { label: t("portal.modelsPricing"), icon: navIcon("models") },
    keys: { label: t("portal.apiKeys"), icon: navIcon("keys") },
    usage: { label: t("portal.usageLedger"), icon: navIcon("usage") },
    tasks: { label: t("portal.tasks"), icon: navIcon("tasks") },
    playground: { label: t("portal.playground"), icon: navIcon("playground") },
    billing: { label: t("portal.billingRedeem"), icon: navIcon("billing") },
    account: { label: t("portal.account"), icon: navIcon("account") },
  };
  const workspaceGroup = t("portal.groupWorkspace");
  const billingGroup = t("portal.groupBillingAccount");
  const navItems: NavItem[] = [];
  const addNav = (id: PortalSection, group: string) =>
    navItems.push({ id, ...meta[id], group });
  if (mods.overview) addNav("overview", workspaceGroup);
  if (mods.models) addNav("models", workspaceGroup);
  if (mods.keys) addNav("keys", workspaceGroup);
  if (mods.usage) addNav("usage", workspaceGroup);
  if (mods.tasks) addNav("tasks", workspaceGroup);
  if (mods.playground) addNav("playground", workspaceGroup);
  if (mods.billing) addNav("billing", billingGroup);
  addNav("account", billingGroup);
  return {
    meta,
    navItems,
    activeNavFor: (section) => navItems.find((n) => n.id === section) ?? meta[section],
  };
}
