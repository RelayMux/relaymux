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

function validFooterUrl(raw: string): boolean {
  if (raw === "") return true;
  const authority = /^https?:\/\/([^/?#]+)/i.exec(raw)?.[1];
  if (!authority || authority.includes("@") || new TextEncoder().encode(raw).length > 512) return false;
  if (/[\p{White_Space}\p{Cc}<>"\\]|%(?![0-9a-f]{2})/iu.test(raw)) return false;
  try {
    const url = new URL(raw);
    if (url.search.includes(";")) return false;
    for (const param of url.searchParams.keys()) {
      const key = param.trim().toLowerCase();
      if (/^(key|auth|authorization)$|secret|token|password|passwd|credential|signature|api[_-]?key|access[_-]key|private[_-]key|[_-]key$/.test(key)) {
        return false;
      }
    }
    return true;
  } catch {
    return false;
  }
}

export function ConsoleFooterLinksCard({ links, disabled, onChange, onSave }: {
  links: AdminFooterLinks;
  disabled: boolean;
  onChange: (links: AdminFooterLinks) => void;
  onSave: (links: AdminFooterLinks) => Promise<void>;
}) {
  const tr = useAdminResourcesText();
  const [invalid, setInvalid] = useState<keyof AdminFooterLinks | null>(null);

  function submit(event: FormEvent) {
    event.preventDefault();
    const next: AdminFooterLinks = {};
    for (const { key } of fields) {
      const value = (links[key] ?? "").replace(/^\p{Z}+|\p{Z}+$/gu, "");
      if (!validFooterUrl(value)) {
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
