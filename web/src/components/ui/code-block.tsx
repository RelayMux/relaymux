import { Card } from "@arco-design/web-react";
import { Check, Copy, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useI18n } from "@/i18n";
import { cn } from "@/lib/cn";
import { Button } from "./button";

type CopyState = "idle" | "copied" | "error";

export function CodeBlock({
  code,
  copyLabel,
  copiedLabel,
  copyFailedLabel,
  className,
}: {
  code: string;
  copyLabel?: string;
  copiedLabel?: string;
  copyFailedLabel?: string;
  className?: string;
}) {
  const { t } = useI18n();
  const [copyState, setCopyState] = useState<CopyState>("idle");
  const timerRef = useRef<number | null>(null);
  const resolvedCopyLabel = copyLabel ?? t("common.copy");
  const resolvedCopiedLabel = copiedLabel ?? t("common.copied");
  const resolvedFailedLabel = copyFailedLabel ?? t("common.copyFailed");

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    };
  }, []);

  async function handleCopy() {
    let nextState: CopyState;
    try {
      await navigator.clipboard.writeText(code);
      nextState = "copied";
    } catch {
      nextState = "error";
    }
    setCopyState(nextState);
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setCopyState("idle"), 1600);
  }

  const copied = copyState === "copied";
  const failed = copyState === "error";
  const label = copied ? resolvedCopiedLabel : failed ? resolvedFailedLabel : resolvedCopyLabel;

  return (
    <Card
      className={cn("relative overflow-hidden", className)}
      bodyStyle={{ padding: 0 }}
    >
      <div className="absolute top-2 right-2 z-10">
        <Button
          size="sm"
          variant="secondary"
          onClick={handleCopy}
          aria-label={label}
          className="transition-all"
        >
          {copied ? (
            <Check className="h-3.5 w-3.5 text-arco-success-6 transition-all" />
          ) : failed ? (
            <X className="h-3.5 w-3.5 text-arco-danger-6 transition-all" />
          ) : (
            <Copy className="h-3.5 w-3.5 transition-all" />
          )}
          <span aria-live="polite">{label}</span>
        </Button>
      </div>
      <div className="bg-arco-fill-2 text-arco-text-1">
        <pre className="overflow-x-auto p-4 pr-20">
          <code>{code}</code>
        </pre>
      </div>
    </Card>
  );
}
