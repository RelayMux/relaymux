import { Badge } from "@/components/ui";
import { useAdminText } from "./i18n";
import type { ProviderOwnership } from "./types";

export function ProviderOwnershipBadge({ owner, testId }: { owner: ProviderOwnership; testId: string }) {
  const ta = useAdminText();
  if (owner.compute_connection_id) {
    const ns = owner.compute_connection_namespace;
    return (
      <div className="flex flex-col items-start gap-1" data-testid={testId} data-owner="bound">
        <Badge tone="accent">{owner.compute_connection_name || owner.compute_connection_id}{ns ? ` · ${ns}` : ""}</Badge>
        {owner.proxy_name ? <Badge className="tabular-mono">{owner.proxy_name}</Badge> : null}
      </div>
    );
  }
  if (owner.is_orphan_modal) {
    return (
      <div className="flex flex-col items-start gap-0.5" data-testid={testId} data-owner="orphan">
        <Badge tone="warning" title={ta("m16OrphanModal")}>{ta("m16OrphanModal")}</Badge>
        <span className="tabular-mono text-[12px] text-fg-2">
          {owner.provider_host ? `${owner.provider_host} · ` : ""}{ta("m16NotIsolated")}
        </span>
      </div>
    );
  }
  return (
    <div data-testid={testId} data-owner="none">
      {owner.proxy_name ? <Badge className="tabular-mono">{owner.proxy_name}</Badge> : <span className="text-[12px] text-fg-2">—</span>}
    </div>
  );
}
