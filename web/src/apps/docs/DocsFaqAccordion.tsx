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
    <section id="faq" data-testid="docs-faq" aria-labelledby="storefront-faq-title" className="min-w-0 space-y-4">
      <h2 id="storefront-faq-title" className="text-3xl font-bold tracking-tight md:text-4xl">{t("docs.faqTitle")}</h2>
      <Accordion items={accordionItems} type="single" />
    </section>
  );
}
