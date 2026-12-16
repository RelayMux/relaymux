import {
  BarChart3,
  Download,
  GitBranch,
  Palette,
  Plug,
  Plus,
  Server,
  Users,
} from "lucide-react";
import { useState } from "react";
import { AppShell, type NavItem } from "@/components/shell/app-shell";
import { Button, EmptyState } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";
import { adminText, type AdminMessageKey } from "./i18n";
import { MarginAnalyticsView } from "./MarginAnalyticsView";
import { ModelsRoutesView } from "./ModelsRoutesView";

export default function AdminApp({
  brand,
  onNavigate,
}: {
  brand: BrandConfig;
  onNavigate: (path: string) => void;
}) {
  const { locale } = useI18n();
  const ta = (key: AdminMessageKey) => adminText(locale, key);
  const [section, setSection] = useState("models");

  const navItems: NavItem[] = [
    { id: "models", label: ta("modelsRoutes"), icon: <GitBranch className="h-4 w-4" /> },
    { id: "providers", label: ta("providersCosts"), icon: <Server className="h-4 w-4" /> },
    { id: "analytics", label: ta("marginAnalytics"), icon: <BarChart3 className="h-4 w-4" /> },
    { id: "plans", label: ta("plansUsers"), icon: <Users className="h-4 w-4" /> },
    { id: "plugins", label: ta("plugins"), icon: <Plug className="h-4 w-4" /> },
    { id: "brand", label: ta("whiteLabelBrand"), icon: <Palette className="h-4 w-4" /> },
  ];

  const activeNav = navItems.find((n) => n.id === section) ?? navItems[0];

  return (
    <AppShell
      brand={brand}
      consoleLabel={ta("breadcrumbRoot")}
      breadcrumbRoot={ta("breadcrumbRoot")}
      breadcrumbCurrent={activeNav.label}
      navItems={navItems}
      activeNavId={section}
      onSelectNav={setSection}
      searchPlaceholder="Search models, routes, providers..."
      onNavigateSurface={onNavigate}
      topRightSlot={
        section === "analytics" ? (
          <Button variant="primary" size="default">
            <Download className="h-3.5 w-3.5" />
            <span>{ta("exportCsv")}</span>
          </Button>
        ) : (
          <Button variant="primary" size="default">
            <Plus className="h-3.5 w-3.5" />
            <span>{ta("addModel")}</span>
          </Button>
        )
      }
    >
      {section === "models" ? (
        <ModelsRoutesView ta={ta} />
      ) : section === "analytics" ? (
        <MarginAnalyticsView />
      ) : (
        <div className="mx-auto max-w-[1320px] p-4 md:p-6">
          <EmptyState
            title={activeNav.label}
            description="M0 admin control plane skeleton active. Full provider management, subscription rules, plugin marketplace, and live white-label editor land in M1–M3."
            action={
              <Button variant="secondary" onClick={() => setSection("models")}>
                Open Models & Routes
              </Button>
            }
          />
        </div>
      )}
    </AppShell>
  );
}
