import { type FormEvent, useState } from "react";
import { Button, Input, Panel, PanelHeader } from "@/components/ui";
import { useAdminResourcesText } from "./resources";

export function ConsoleRedeemLinkCard({ url, disabled, normalizeUrl, onChange, onSave }: {
  url: string;
  disabled: boolean;
  normalizeUrl: (raw: string) => string | null;
  onChange: (url: string) => void;
  onSave: (url: string) => Promise<void>;
}) {
  const tr = useAdminResourcesText();
  const [invalid, setInvalid] = useState(false);

  function submit(event: FormEvent) {
    event.preventDefault();
    if (disabled) return;
    const next = normalizeUrl(url);
    setInvalid(next === null);
    if (next !== null) void onSave(next);
  }

  return (
    <Panel>
      <form onSubmit={submit}>
        <PanelHeader title={tr("resourcesRedeemLinkTitle")} subtitle={tr("resourcesRedeemLinkHint")}
          action={<Button type="submit" variant="secondary" size="sm" disabled={disabled}>
            {tr("resourcesRedeemLinkSave")}
          </Button>}
        />
        <div className="p-4 md:p-5">
          <Input label={tr("resourcesRedeemLinkLabel")} inputMode="url" value={url} disabled={disabled}
            data-testid="console-redeem-purchase-url"
            aria-invalid={invalid || undefined}
            aria-describedby={invalid ? "console-redeem-link-error" : undefined}
            onChange={(event) => {
              setInvalid(false);
              onChange(event.target.value);
            }}
          />
          {invalid ? (
            <p id="console-redeem-link-error" role="alert" className="mt-1 text-[12px] text-negative-fg">
              {tr("resourcesFooterInvalid")}
            </p>
          ) : null}
        </div>
      </form>
    </Panel>
  );
}
