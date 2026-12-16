import { Check, Copy } from "lucide-react";
import { useState } from "react";
import { cn } from "@/lib/cn";
import { Button } from "./button";

export function CodeBlock({
  code,
  copyLabel = "Copy",
  copiedLabel = "Copied",
  className,
}: {
  code: string;
  copyLabel?: string;
  copiedLabel?: string;
  className?: string;
}) {
  const [copied, setCopied] = useState(false);

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(code);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    } catch {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  }

  return (
    <div
      className={cn(
        "relative overflow-hidden rounded-control border border-hairline bg-code",
        className,
      )}
    >
      <div className="absolute top-2 right-2 z-10">
        <Button
          size="sm"
          variant="secondary"
          onClick={handleCopy}
          aria-label={copied ? copiedLabel : copyLabel}
        >
          {copied ? <Check className="h-3.5 w-3.5 text-healthy" /> : <Copy className="h-3.5 w-3.5" />}
          <span>{copied ? copiedLabel : copyLabel}</span>
        </Button>
      </div>
      <pre className="overflow-x-auto p-3.5 pr-20 text-[12px] leading-5 text-primary tabular-mono">
        <code>{code}</code>
      </pre>
    </div>
  );
}
