import { type FormEvent, useState } from "react";
import { Button, Input, Panel, PanelHeader } from "@/components/ui";
import { useAdminResourcesText } from "./resources";
import type { AdminFooterLinks } from "./types";

const fields = [
  { key: "terms_url", label: "resourcesFooterTerms" },
  { key: "privacy_url", label: "resourcesFooterPrivacy" },
  { key: "support_url", label: "resourcesFooterSupport" },
  { key: "community_url", label: "resourcesFooterCommunity" },
] as const;

export function ConsoleFooterLinksCard({ links, disabled, normalizeUrl, onChange, onSave }: {
  links: AdminFooterLinks;
  disabled: boolean;
  normalizeUrl: (raw: string) => string | null;
  onChange: (links: AdminFooterLinks) => void;
  onSave: (links: AdminFooterLinks) => Promise<void>;
}) {
  const tr = useAdminResourcesText();
  const [invalid, setInvalid] = useState<keyof AdminFooterLinks | null>(null);

  function submit(event: FormEvent) {
    event.preventDefault();
    const next: AdminFooterLinks = {};
    for (const { key } of fields) {
      const value = normalizeUrl(links[key] ?? "");
      if (value === null) {
        setInvalid(key);
        return;
      }
      if (value) next[key] = value;
    }
    setInvalid(null);
    void onSave(next);
  }

  return (
    <Panel>
      <form onSubmit={submit}>
        <PanelHeader
          title={tr("resourcesFooterTitle")}
          subtitle={tr("resourcesFooterDesc")}
          action={
            <Button type="submit" variant="secondary" size="sm" disabled={disabled}>
              {tr("resourcesFooterSave")}
            </Button>
          }
        />
        <div className="grid gap-4 p-4 sm:grid-cols-2 md:p-5">
          {fields.map(({ key, label }) => (
            <div key={key} className="min-w-0">
              <Input
                label={tr(label)}
                inputMode="url"
                value={links[key] ?? ""}
                disabled={disabled}
                aria-invalid={invalid === key || undefined}
                aria-describedby={invalid === key ? "console-footer-link-error" : undefined}
                onChange={(event) => {
                  if (invalid === key) setInvalid(null);
                  onChange({ ...links, [key]: event.target.value });
                }}
              />
              {invalid === key ? (
                <p id="console-footer-link-error" role="alert" className="mt-1 text-[12px] text-negative-fg">
                  {tr("resourcesFooterInvalid")}
                </p>
              ) : null}
            </div>
          ))}
        </div>
      </form>
    </Panel>
  );
}
