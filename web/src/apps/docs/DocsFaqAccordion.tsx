import { Accordion, type AccordionItem } from "@/components/ui";
import { useI18n } from "@/i18n";
import type { DocsFaqItem } from "./m6-types";

export function DocsFaqAccordion({ items }: { items: DocsFaqItem[] }) {
  const { t } = useI18n();
  if (items.length === 0) return null;

  const accordionItems: AccordionItem[] = items.map((item, index) => ({
    id: `faq-${index}`,
    title: item.question,
    content: <p className="m-0 whitespace-pre-wrap">{item.answer}</p>,
  }));

  return (
    <section data-testid="docs-faq" className="min-w-0 space-y-3">
      <div>
        <h2 className="text-base font-semibold text-fg">
          {t("docs.faqTitle")}
        </h2>
        <span className="text-fg-2 text-[14px]">
          {t("docs.faqSubtitle")}
        </span>
      </div>
      <Accordion items={accordionItems} type="single" />
    </section>
  );
}
