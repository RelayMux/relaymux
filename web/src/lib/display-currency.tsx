import { useEffect, useState, type ReactNode } from "react";
import { DisplayCurrencyContext, type Currency, type DisplayFX } from "./display-currency-context";
import { setLedgerIdentity } from "./api";

type CatalogCurrency = { currency: Currency | ""; generation?: string; fx?: DisplayFX };
const storagePrefix = "relaymux-display-currency:";

export function DisplayCurrencyProvider({ children, surface }: { children: ReactNode; surface: string }) {
  const [site, setSite] = useState<CatalogCurrency>({ currency: "" });
  const [scope, setScope] = useState<string | null>(null);
  const [stored, setStored] = useState<Currency | "">("");
  useEffect(() => {
    const controller = new AbortController();
    const options = { cache: "no-store", signal: controller.signal } as const;
    async function update() {
      try {
        const [currency, session] = await Promise.all([
          fetch("/api/v1/public/display-currency", options),
          fetch("/api/v1/auth/session", options),
        ]);
        if (!currency.ok || !session.ok) return;
        const user = (await session.json()).user?.id;
        const key = storagePrefix + (typeof user === "string" ? user : "anonymous");
        if (!controller.signal.aborted) {
          const next = await currency.json() as CatalogCurrency;
          if (controller.signal.aborted) return;
          setLedgerIdentity(next.currency, next.generation ?? "");
          setSite(next);
          setScope(key);
          try {
            const storedValue = localStorage.getItem(key);
            setStored(storedValue === "USD" || storedValue === "CNY" ? storedValue : "");
          } catch {
            setStored("");
          }
        }
      } catch {
        // The original amount remains usable when the display quote is unreachable.
      }
    }
    void update();
    return () => { controller.abort(); setLedgerIdentity("", ""); };
  }, [surface]);

  function select(currency: Currency) {
    setStored(currency);
    if (!scope) return;
    try {
      localStorage.setItem(scope, currency);
    } catch {
      // The switch remains usable for the current page.
    }
  }

  return <DisplayCurrencyContext.Provider value={{ currency: site.currency, selected: stored || site.currency, fx: site.fx, select }}>{children}</DisplayCurrencyContext.Provider>;
}
