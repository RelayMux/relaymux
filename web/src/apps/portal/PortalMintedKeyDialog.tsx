import { Check, Copy } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Button, Input, Modal } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useSurfaceText } from "@/i18n/surface";

type CopyState = "idle" | "copied" | "failed";

export function PortalMintedKeyDialog({
  secret,
  onClose,
}: {
  secret: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const tx = useSurfaceText();
  const [copyState, setCopyState] = useState<CopyState>("idle");
  const attemptRef = useRef(0);

  useEffect(() => {
    return () => {
      attemptRef.current += 1;
    };
  }, []);

  function selectSecretForManualCopy() {
    const input = document.getElementById("portal-minted-key-value");
    if (input instanceof HTMLInputElement) {
      input.focus();
      input.select();
    }
  }

  async function handleCopy() {
    const attempt = ++attemptRef.current;
    setCopyState("idle");
    try {
      if (typeof navigator === "undefined" || !navigator.clipboard?.writeText) {
        throw new Error("Clipboard API unavailable");
      }
      await navigator.clipboard.writeText(secret);
      if (attempt !== attemptRef.current) return;
      setCopyState("copied");
    } catch {
      if (attempt !== attemptRef.current) return;
      setCopyState("failed");
      selectSecretForManualCopy();
    }
  }

  return (
    <Modal
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={tx("surface.mintedKeyTitle")}
      description={tx("surface.mintedKeyDescription")}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} data-testid="portal-minted-key-done">
            {tx("surface.mintedKeyDone")}
          </Button>
          <Button
            variant="primary"
            onClick={() => void handleCopy()}
            data-testid="portal-copy-key"
          >
            {copyState === "copied" ? (
              <Check aria-hidden="true" className="h-4 w-4" />
            ) : (
              <Copy aria-hidden="true" className="h-4 w-4" />
            )}
            <span>{copyState === "copied" ? t("common.copied") : tx("surface.copyApiKey")}</span>
          </Button>
        </>
      }
    >
      <div data-testid="minted-key-secret" className="space-y-3">
        <Input
          id="portal-minted-key-value"
          label={tx("surface.mintedKeyValueLabel")}
          value={secret}
          readOnly
          spellCheck={false}
          autoComplete="off"
          autoCapitalize="off"
          autoCorrect="off"
          data-testid="portal-minted-key-value"
          className="tabular-mono text-[13px]"
          onFocus={(e) => e.currentTarget.select()}
        />
        <p role="status" aria-live="polite" className="min-h-5 text-[13px] text-arco-success-6">
          {copyState === "copied" ? tx("surface.apiKeyCopied") : null}
        </p>
        {copyState === "failed" ? (
          <div
            role="alert"
            className="rounded-arco-medium border border-arco-danger-light-2 bg-arco-danger-light-1 px-3.5 py-2.5 text-[14px] text-arco-danger-6"
          >
            {tx("surface.apiKeyCopyFailed")}
          </div>
        ) : null}
      </div>
    </Modal>
  );
}
