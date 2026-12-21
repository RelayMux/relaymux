import { ArrowRight } from "lucide-react";
import { Button } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";

export function DocsHero({ brand, modelCount, protocolCount, modalityCount, loading, onNavigate }: {
  brand: BrandConfig;
  modelCount: number;
  protocolCount: number;
  modalityCount: number;
  loading: boolean;
  onNavigate: (path: string) => void;
}) {
  const { locale, t } = useI18n();
  const counts = [
    { label: t("catalog.modelCount"), value: loading ? null : modelCount },
    { label: t("catalog.protocolCount"), value: protocolCount },
    { label: t("catalog.modalityCount"), value: loading ? null : modalityCount },
  ];
  return (
    <section className="space-y-6 border-b border-border py-10 sm:py-14">
      <div className="max-w-[850px] space-y-3">
        <h1 className="text-5xl leading-[1.08] font-bold tracking-(--tracking-display) md:text-6xl">{t("docs.title")}</h1>
        <p className="max-w-2xl text-base leading-relaxed text-fg-2">{brand.description}</p>
      </div>
      <div className="flex flex-wrap items-center gap-2.5">
        <Button variant="primary" size="lg" onClick={() => onNavigate("/portal/keys")}>
          {t("catalog.getKey")}<ArrowRight aria-hidden="true" className="size-4" />
        </Button>
        <Button variant="outline" size="lg" onClick={() => onNavigate("/docs/quickstart")}>{t("docs.quickstart")}</Button>
      </div>
      <dl className="grid max-w-2xl grid-cols-3 gap-3 pt-2 md:gap-8">
        {counts.map(({ label, value }) => (
          <div className="flex min-w-0 flex-col-reverse gap-1" key={label}>
            <dt className="break-words text-xs text-fg-2">{label}</dt>
            <dd className="text-2xl font-bold tabular-nums">{value?.toLocaleString(locale) ?? "—"}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}
