import { useEffect, useState } from "react";
import { apiRequest } from "@/lib/api";
import type { PublicAnnouncement } from "./types";

export function usePortalAnnouncements(active: boolean) {
  const [items, setItems] = useState<PublicAnnouncement[]>([]);

  useEffect(() => {
    if (!active) {
      setItems([]);
      return;
    }
    let current = true;
    void apiRequest<{ data?: PublicAnnouncement[] }>("/api/v1/public/announcements")
      .then((response) => { if (current) setItems(response.data ?? []); })
      .catch(() => { if (current) setItems([]); });
    return () => { current = false; };
  }, [active]);

  return items;
}

export function announcementTone(level: PublicAnnouncement["level"]) {
  return level === "critical" ? "danger" : level === "warning" ? "warning" : "accent";
}
