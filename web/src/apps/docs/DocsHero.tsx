import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";

export function DocsHero({ brand }: { brand: BrandConfig }) {
  const { t } = useI18n();

  return (
    <PageHeader
      title={
        <h1
          style={{ margin: 0, fontSize: "inherit", lineHeight: "inherit" }}
          className="min-w-0 whitespace-normal break-words tracking-[-0.02em]"
        >
          {t("docs.title")}
        </h1>
      }
      subtitle={
        <p className="m-0 max-w-3xl whitespace-normal text-[14px] leading-6 text-arco-text-2">
          {brand.description}
        </p>
      }
    />
  );
}
