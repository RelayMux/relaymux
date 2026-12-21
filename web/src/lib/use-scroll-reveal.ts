import { useEffect, useRef } from "react";

export function useScrollReveal() {
  const root = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const container = root.current;
    if (!container || typeof IntersectionObserver === "undefined") return;
    const preference = window.matchMedia("(prefers-reduced-motion: reduce)");
    const targets = [...container.querySelectorAll<HTMLElement>("[data-sf-reveal]")];
    const seen = new Set<HTMLElement>();
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting || preference.matches) continue;
        const node = entry.target as HTMLElement;
        node.dataset.sfReveal = "entered";
        seen.add(node);
        observer.unobserve(node);
      }
    });

    function observe() {
      observer.disconnect();
      for (const node of targets) {
        if (preference.matches) {
          node.dataset.sfReveal = "";
        } else if (!seen.has(node) && node.getBoundingClientRect().top >= window.innerHeight) {
          node.dataset.sfReveal = "pending";
          observer.observe(node);
        } else {
          node.dataset.sfReveal = "";
          seen.add(node);
        }
      }
    }

    observe();
    preference.addEventListener("change", observe);
    return () => {
      observer.disconnect();
      preference.removeEventListener("change", observe);
      for (const node of targets) node.dataset.sfReveal = "";
    };
  }, []);

  return root;
}
