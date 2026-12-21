import { Check, ClipboardCopy, Copy, FileJson, Link2, Terminal } from "lucide-react";
import { Popover } from "radix-ui";
import { useState } from "react";
import { Button } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useStorefrontText } from "@/i18n/storefront";
import { useCopyFeedback } from "./m6-copy";

export function UseYourAgentPopover({ baseUrl }: { baseUrl: string }) {
  const { t } = useI18n();
  const ts = useStorefrontText();
  const { copiedKey, copyText } = useCopyFeedback();
  const [failed, setFailed] = useState("");
  const origin = window.location.origin;
  const discoveryUrl = `${origin}/llms.txt`;
  const mcpUrl = `${origin}/mcp`;
  const setup = ts("sfAgentInstructions").replace("{base}", baseUrl).replace("{llms}", discoveryUrl).replace("{mcp}", mcpUrl);
  const mcpConfig = JSON.stringify({ mcpServers: { relaymux: { type: "http", url: mcpUrl } } }, null, 2);
  const items = [
    { id: "prompt", icon: Terminal, label: ts("sfAgentPrompt"), value: setup },
    { id: "mcp", icon: FileJson, label: ts("sfAgentMcp"), value: mcpConfig },
    { id: "base", icon: Link2, label: ts("sfAgentBaseUrl"), value: baseUrl },
  ];

  async function copy(id: string, value: string) {
    setFailed("");
    if (!await copyText(id, value)) setFailed(id);
  }

  return (
    <Popover.Root onOpenChange={(open) => { if (!open) setFailed(""); }}>
      <Popover.Trigger asChild>
        <Button variant="outline" size="lg" data-testid="storefront-use-agent">
          <ClipboardCopy className="size-4" aria-hidden="true" />{ts("sfUseAgent")}
        </Button>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content align="start" sideOffset={8} collisionPadding={12} aria-label={ts("sfUseAgent")}
          className="sf-menu-in z-40 w-[min(320px,calc(100vw-24px))] rounded-xl border border-border-strong bg-card p-1.5 text-fg shadow-floating">
          {items.map(({ id, icon: Icon, label, value }) => (
            <button key={id} type="button" data-testid={`storefront-agent-copy-${id}`} onClick={() => void copy(id, value)}
              className="flex min-h-10 w-full cursor-pointer items-center gap-2 rounded-lg px-3 text-left text-sm font-medium hover:bg-hover">
              <Icon className="size-4 shrink-0 text-fg-3" aria-hidden="true" />
              <span className="min-w-0 flex-1">{label}</span>
              {copiedKey === id && failed !== id ? <Check className="size-4 shrink-0 text-positive-fg" aria-hidden="true" />
                : <Copy className="size-4 shrink-0 text-fg-3" aria-hidden="true" />}
              <span role="status" className={failed === id ? "text-xs text-negative-fg" : "sr-only"}>
                {failed === id ? t("common.copyFailed") : copiedKey === id ? t("common.copied") : ""}
              </span>
            </button>
          ))}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
