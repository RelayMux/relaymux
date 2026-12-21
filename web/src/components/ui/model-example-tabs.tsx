import { useI18n } from "@/i18n";
import { CodeBlock } from "./code-block";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "./tabs";

const languages = [["curl", "cURL"], ["python", "Python"], ["typescript", "TypeScript"]] as const;
export function ModelExampleTabs({ snippets }: { snippets: Record<(typeof languages)[number][0], string> }) {
  const { t } = useI18n();
  return (
    <section className="space-y-2">
      <h2 className="text-base font-semibold">{t("docs.apiExamples")}</h2>
      <Tabs defaultValue="curl">
        <TabsList aria-label={t("docs.apiExamples")}>
          {languages.map(([id, label]) => <TabsTrigger key={id} value={id}>{label}</TabsTrigger>)}
        </TabsList>
        {languages.map(([id]) => <TabsContent key={id} value={id} className="pt-2"><CodeBlock code={snippets[id]} /></TabsContent>)}
      </Tabs>
    </section>
  );
}
