export type V2FeedSnapshot = {
  key: string;
  token: string;
  cursor: number;
  complete: boolean;
  items: import("@91/client").V2VideoListItem[];
  total: number;
  totalBytes: number;
  facets: import("@91/client").V2VideoListFacets;
};

export type V2ReturnSnapshot = {
  key: string;
  path: string;
  search: string;
  scrollY: number;
  focusId: string | null;
  videoWorkId?: string;
  homeFeature?: number;
  feed?: V2FeedSnapshot | null;
  savedAt: number;
};

const snapshots = new Map<string, V2ReturnSnapshot>();
let latestLibrary: V2ReturnSnapshot | null = null;
let lastLibrarySearch = "";

export function rememberLastLibrarySearch(search: string): void {
  lastLibrarySearch = search;
}

export function getLastLibrarySearch(): string {
  return lastLibrarySearch;
}

export function saveV2Snapshot(snapshot: Omit<V2ReturnSnapshot, "savedAt">): V2ReturnSnapshot {
  const entry: V2ReturnSnapshot = { ...snapshot, savedAt: Date.now() };
  if (snapshot.path === "/library") {
    latestLibrary = entry;
    lastLibrarySearch = snapshot.search;
  }
  if (snapshot.key) snapshots.set(snapshot.key, entry);
  return entry;
}

export function findV2Snapshot(key: string, path: string, search: string): V2ReturnSnapshot | null {
  const exact = key ? snapshots.get(key) : undefined;
  if (exact && exact.path === path && exact.search === search) return exact;
  if (path === "/library" && latestLibrary && latestLibrary.path === path && latestLibrary.search === search) {
    return latestLibrary;
  }
  return null;
}

export function clearV2Snapshots(): void {
  snapshots.clear();
  latestLibrary = null;
  lastLibrarySearch = "";
}

export function restoreFocusById(id: string | null, fallbackId?: string): boolean {
  if (typeof document === "undefined") return false;
  const tryFocus = (targetId: string | null): boolean => {
    if (!targetId) return false;
    const element = document.getElementById(targetId);
    if (!(element instanceof HTMLElement)) return false;
    element.focus({ preventScroll: true });
    return document.activeElement === element;
  };
  if (tryFocus(id)) return true;
  return fallbackId ? tryFocus(fallbackId) : false;
}

export function scheduleFocusRestore(id: string | null, fallbackId?: string): void {
  if (typeof window === "undefined") return;
  window.requestAnimationFrame(() => {
    if (!restoreFocusById(id, fallbackId)) {
      window.setTimeout(() => restoreFocusById(id, fallbackId), 40);
    }
  });
}

export function scheduleScrollRestore(y: number, focusId?: string | null, fallbackId?: string): void {
  if (typeof window === "undefined") return;
  const card = focusId && (document.getElementById(focusId) ?? document.getElementById(fallbackId ?? ""));
  if (card && card.matches("a.v2-video-history-card, a.v2-vhome-card")) {
    // Keep the saved position if a touch target is still exposed after reflow.
    // Move only the page, keeping nested scroll containers at their own offsets.
    const rect = card.getBoundingClientRect();
    const header = document.querySelector(".v2-header")?.getBoundingClientRect().bottom ?? 0;
    const top = rect.top + window.scrollY;
    const bottom = top + rect.height;
    const visible = Math.min(bottom - y, window.innerHeight) - Math.max(top - y, header);
    if (rect.height && visible < Math.min(44, rect.height)) {
      y = top - y < header ? Math.floor(top - header) : Math.ceil(bottom - window.innerHeight);
    }
    window.scrollTo({ top: Math.max(0, y), left: 0, behavior: "instant" });
    card.focus({ preventScroll: true });
    return;
  }
  const apply = () => {
    window.scrollTo({ top: Math.max(0, y), left: 0, behavior: "auto" });
    if (focusId) restoreFocusById(focusId, fallbackId);
  };
  window.requestAnimationFrame(() => {
    apply();
    window.requestAnimationFrame(() => {
      if (focusId) restoreFocusById(focusId, fallbackId);
    });
  });
}
