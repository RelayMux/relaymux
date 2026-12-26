import { AppWindow, Box, Terminal } from "lucide-react";
import type { CSSProperties } from "react";
import { cn } from "@/lib/cn";
import {
  CLIENT_PRODUCT_ASSETS,
  MODEL_VENDOR_ASSETS,
  resolveClientProductIcon,
  resolveModelVendorIcon,
  type BrandSvgAsset,
  type ModelVendorIconHints,
} from "./brand-icon-registry";

export type BrandIconSize = "sm" | "md" | "lg";

const SIZE_CLASSES: Record<BrandIconSize, string> = {
  sm: "size-4",
  md: "size-5",
  lg: "size-6",
};

const FALLBACK_GLYPH_CLASSES: Record<BrandIconSize, string> = {
  sm: "size-3.5",
  md: "size-4",
  lg: "size-5",
};

function BrandSvgContent({
  asset,
  kind,
  iconId,
}: {
  asset: BrandSvgAsset;
  kind: "vendor" | "client";
  iconId: string;
}) {
  if (asset.mode === "color") {
    return (
      <img
        src={asset.src}
        alt=""
        aria-hidden="true"
        draggable={false}
        decoding="async"
        data-brand-kind={kind}
        data-brand-icon={iconId}
        data-brand-mode="color"
        className="block size-full object-contain"
      />
    );
  }
  const maskStyle: CSSProperties = {
    WebkitMaskImage: `url("${asset.src}")`,
    maskImage: `url("${asset.src}")`,
    WebkitMaskRepeat: "no-repeat",
    maskRepeat: "no-repeat",
    WebkitMaskPosition: "center",
    maskPosition: "center",
    WebkitMaskSize: "contain",
    maskSize: "contain",
  };
  return (
    <span
      aria-hidden="true"
      data-brand-kind={kind}
      data-brand-icon={iconId}
      data-brand-mode="mask"
      className="block size-full bg-current"
      style={maskStyle}
    />
  );
}

export function ModelVendorIcon({
  modelId,
  series,
  displayName,
  size = "sm",
  className,
}: {
  modelId: string | null | undefined;
  size?: BrandIconSize;
  className?: string;
} & ModelVendorIconHints) {
  const iconId = resolveModelVendorIcon(modelId, { series, displayName });
  const asset = iconId ? MODEL_VENDOR_ASSETS[iconId] : null;
  const sizeClass = SIZE_CLASSES[size];

  if (!asset || !iconId) {
    return (
      <span
        aria-hidden="true"
        data-brand-kind="vendor"
        data-brand-icon="fallback"
        data-brand-mode="fallback"
        className={cn(
          "inline-flex shrink-0 items-center justify-center rounded-sm bg-hover text-fg-3",
          sizeClass,
          className,
        )}
      >
        <Box aria-hidden="true" className={FALLBACK_GLYPH_CLASSES[size]} />
      </span>
    );
  }

  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-flex shrink-0 items-center justify-center",
        sizeClass,
        asset.mode === "mask" ? "text-fg" : undefined,
        className,
      )}
    >
      <BrandSvgContent asset={asset} kind="vendor" iconId={iconId} />
    </span>
  );
}

export function ClientProductIcon({
  clientId,
  size = "sm",
  className,
}: {
  clientId: string | null | undefined;
  size?: BrandIconSize;
  className?: string;
}) {
  const iconId = resolveClientProductIcon(clientId);
  const sizeClass = SIZE_CLASSES[size];

  if (iconId === "curl") {
    return (
      <span
        aria-hidden="true"
        data-brand-kind="client"
        data-brand-icon="curl"
        data-brand-mode="lucide"
        className={cn(
          "inline-flex shrink-0 items-center justify-center text-fg-2",
          sizeClass,
          className,
        )}
      >
        <Terminal aria-hidden="true" className={FALLBACK_GLYPH_CLASSES[size]} />
      </span>
    );
  }

  const asset = iconId ? CLIENT_PRODUCT_ASSETS[iconId] : null;
  if (!asset || !iconId) {
    return (
      <span
        aria-hidden="true"
        data-brand-kind="client"
        data-brand-icon="fallback"
        data-brand-mode="fallback"
        className={cn(
          "inline-flex shrink-0 items-center justify-center rounded-sm bg-hover text-fg-3",
          sizeClass,
          className,
        )}
      >
        <AppWindow aria-hidden="true" className={FALLBACK_GLYPH_CLASSES[size]} />
      </span>
    );
  }

  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-flex shrink-0 items-center justify-center",
        sizeClass,
        asset.mode === "mask" ? "text-fg" : undefined,
        className,
      )}
    >
      <BrandSvgContent asset={asset} kind="client" iconId={iconId} />
    </span>
  );
}
