import { useCallback, useRef } from "react";
import { useAdminText, type AdminMessageKey } from "./i18n";

export function useStableAdminText(): (key: AdminMessageKey) => string {
  const ta = useAdminText();
  const ref = useRef(ta);
  ref.current = ta;
  return useCallback((key: AdminMessageKey) => ref.current(key), []);
}
