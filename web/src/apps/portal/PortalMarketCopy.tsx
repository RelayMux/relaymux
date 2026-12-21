import { Check, Copy, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui";
import { useI18n } from "@/i18n";
import { useMarketText } from "@/i18n/market";

type CopyState = "idle" | "copied" | "failed";

export function CopyModelIdButton({
  modelId,
  testId = "portal-model-copy",
}: {
  modelId: string;
  testId?: string;
}) {
  const { t } = useI18n();
  const mtx = useMarketText();
  const [copyState, setCopyState] = useState<CopyState>("idle");
  const timerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    };
  }, []);

  async function handleCopy() {
    let ok = false;
    try {
      if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(modelId);
        ok = true;
      }
    } catch {
      ok = false;
    }
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    setCopyState(ok ? "copied" : "failed");
    timerRef.current = window.setTimeout(() => setCopyState("idle"), ok ? 1600 : 2400);
  }

  const label =
    copyState === "copied"
      ? t("common.copied")
      : copyState === "failed"
        ? t("common.copyFailed")
        : t("common.copy");
  const ariaLabel =
    copyState === "idle" ? mtx("market.copyIdAria").replace("{model}", modelId) : label;

  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      data-testid={testId}
      onClick={(event) => {
        event.stopPropagation();
        void handleCopy();
      }}
      aria-label={ariaLabel}
      title={ariaLabel}
    >
      {copyState === "copied" ? (
        <Check className="h-3.5 w-3.5 text-positive-fg" />
      ) : copyState === "failed" ? (
        <X className="h-3.5 w-3.5 text-negative-fg" />
      ) : (
        <Copy className="h-3.5 w-3.5" />
      )}
      <span aria-live="polite">{label}</span>
    </Button>
  );
}
