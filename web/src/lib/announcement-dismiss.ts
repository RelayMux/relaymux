import { useSyncExternalStore } from "react";
export interface AnnouncementIdentity {
  id: string;
  title: string;
  body: string;
  created_at?: string;
  updated_at?: string;
}

const storageKey = "relaymux:portal:dismissed_announcements:v1";
const dismissEvent = "portal:announcements-dismissed";
const maxDismissed = 200;

type DismissedAnnouncements = Readonly<Record<string, string>>;
type Dismissal = [id: string, fingerprint: string];

const empty: DismissedAnnouncements = Object.freeze({});
let snapshot = empty;
let observedStorage: string | null = null;
let retained: Dismissal[] = [];
let sessionOnly: Dismissal[] = [];

export function announcementFingerprint(item: AnnouncementIdentity): string {
  return item.updated_at || (item.created_at || "") + "|" + item.title + "|" + item.body;
}

function readEntries(raw: string | null): Dismissal[] {
  if (!raw) return [];
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return [];
    if (Object.values(parsed).some((value) => typeof value !== "string")) return [];
    // A flat string record contains alternating key/value tokens. Reading the
    // serialized order keeps numeric IDs in dismissal order as well.
    const strings = raw.match(/"(?:[^"\\]|\\.)*"/g) ?? [];
    const entries: Dismissal[] = [];
    for (let i = 0; i < strings.length; i += 2) {
      entries.push([JSON.parse(strings[i]), JSON.parse(strings[i + 1])]);
    }
    return entries.slice(-maxDismissed);
  } catch {
    return [];
  }
}

function publishSnapshot() {
  snapshot = Object.freeze(Object.fromEntries([...sessionOnly, ...retained]));
}

export function readDismissedAnnouncements(): DismissedAnnouncements {
  if (typeof window === "undefined") return empty;
  try {
    const raw = window.localStorage.getItem(storageKey);
    if (raw !== observedStorage) {
      observedStorage = raw;
      retained = readEntries(raw);
      sessionOnly = [];
      publishSnapshot();
    }
  } catch {
    // Storage can be unavailable even when the window is present.
  }
  return snapshot;
}

export function isAnnouncementDismissed(item: AnnouncementIdentity, map: DismissedAnnouncements): boolean {
  return Object.hasOwn(map, item.id) && map[item.id] === announcementFingerprint(item);
}

function dismissItems(items: readonly AnnouncementIdentity[], all: boolean) {
  if (typeof window === "undefined" || items.length === 0) return;
  readDismissedAnnouncements();
  const next = new Map(retained);
  const selected = new Set<string>();
  for (const item of items) {
    selected.add(item.id);
    next.delete(item.id);
    next.set(item.id, announcementFingerprint(item));
  }
  const entries = [...next];
  retained = entries.slice(-maxDismissed);
  // Mark all must close the whole list, including items beyond the storage cap.
  sessionOnly = all
    ? entries.slice(0, -maxDismissed).filter(([id]) => selected.has(id))
    : sessionOnly.filter(([id]) => !selected.has(id));
  publishSnapshot();
  try {
    const raw = JSON.stringify(Object.fromEntries(retained), retained.map(([id]) => id));
    window.localStorage.setItem(storageKey, raw);
    observedStorage = raw;
  } catch {
    // The current tab can still reflect the action when persistence fails.
  }
  window.dispatchEvent(new Event(dismissEvent));
}

export function dismissAnnouncement(item: AnnouncementIdentity) {
  dismissItems([item], false);
}

export function dismissAllAnnouncements(items: readonly AnnouncementIdentity[]) {
  dismissItems(items, true);
}

export function countUnreadAnnouncements(items: readonly AnnouncementIdentity[], map: DismissedAnnouncements): number {
  return items.reduce((unread, item) => unread + Number(!isAnnouncementDismissed(item, map)), 0);
}

export function subscribeDismissedAnnouncements(listener: () => void): () => void {
  if (typeof window === "undefined") return () => undefined;
  function onStorage(event: StorageEvent) {
    if (event.key === storageKey || event.key === null) listener();
  }
  window.addEventListener(dismissEvent, listener);
  window.addEventListener("storage", onStorage);
  return () => {
    window.removeEventListener(dismissEvent, listener);
    window.removeEventListener("storage", onStorage);
  };
}

export function useDismissedAnnouncements(): DismissedAnnouncements {
  return useSyncExternalStore(subscribeDismissedAnnouncements, readDismissedAnnouncements, () => empty);
}
