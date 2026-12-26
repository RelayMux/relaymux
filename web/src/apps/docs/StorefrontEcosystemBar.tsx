import { ClientProductIcon } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { CLIENT_TEMPLATE_LABELS, clientTemplateLabel } from "./m6-clients";
import { StorefrontLink } from "./NavDropdown";

const clients = ["openai-sdk", "anthropic-sdk", "gemini-sdk", "claude-code", "cursor", "cline", "opencode", "mcp"] as const;

export function StorefrontEcosystemBar({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  return (
    <section data-sf-reveal="" data-testid="storefront-ecosystem" aria-label={ts("sfCompatibility")}
      className="border-y border-border">
      <div className="overflow-x-auto">
        <ul className="mx-auto flex w-max min-w-full flex-nowrap items-center justify-center gap-5 px-2 py-4 sm:gap-7 lg:gap-9">
          {clients.map((id) => (
            <li key={id}>
              <StorefrontLink href={id === "mcp" ? "/docs#mcp" : `/docs?client=${id}#client-config`}
                onNavigate={onNavigate} className="inline-flex items-center gap-2 rounded px-1 py-1 text-sm font-semibold whitespace-nowrap text-fg-2 hover:text-primary">
                <ClientProductIcon clientId={id} size="sm" />
                <span>{clientTemplateLabel(CLIENT_TEMPLATE_LABELS[id], t, ts)}</span>
              </StorefrontLink>
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}
