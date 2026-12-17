import { Accordion, type AccordionItem } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { DocsFaqItem } from "./m6-types";

export function DocsFaqAccordion({ items }: { items: DocsFaqItem[] }) {
  const { t } = useI18n();
  if (items.length === 0) return null;
  const accordionItems: AccordionItem[] = items.map((item, index) => ({
    id: `faq-${index}`,
    title: item.question,
    content: <p className="whitespace-pre-wrap">{item.answer}</p>,
  }));

  return (
    <section data-testid="docs-faq" className="min-w-0 space-y-3">
      <div>
        <h2 className="text-[16px] font-semibold text-primary">{t("docs.faqTitle")}</h2>
        <p className="mt-1 text-[14px] text-secondary">{t("docs.faqSubtitle")}</p>
      </div>
      <Accordion items={accordionItems} type="single" />
    </section>
  );
}
