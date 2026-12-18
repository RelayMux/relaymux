import { PageHeader } from "@/components/ui/pro-layout";
import { useI18n } from "@/i18n";
import type { BrandConfig } from "@/lib/brand";

export function DocsHero({ brand }: { brand: BrandConfig }) {
  const { t } = useI18n();

  return <PageHeader title={t("docs.title")} subtitle={brand.description} />;
}
