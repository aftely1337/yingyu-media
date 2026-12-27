import { PLAYBACK_SPEEDS, type PlaybackSpeed } from "./videoPlayerModel";

// Device-local watch state shared by the flat list, the player, the detail page
// and the queue / watch-later pages. Every account gets its own storage key and
// only stable ids plus playback preferences are stored: no titles, file names,
// media links, tokens or server paths.
export type WatchEntry = {
  workId: string;
  itemId: string;
};

// Only playable (VTT / SRT) subtitles are remembered; the URL is never stored.
export type SubtitlePreference = {
  language: string;
  ext: string;
} | null;

export type PlaybackPreferences = {
  volume: number;
  muted: boolean;
  speed: number;
  autoNext: boolean;
  subtitle: SubtitlePreference;
};

export type WatchSnapshot = {
  queue: WatchEntry[];
  watchLater: WatchEntry[];
  prefs: PlaybackPreferences;
};

export const WATCH_STORAGE_PREFIX = "91:v2:watch:";
export const WATCH_STORAGE_VERSION = 1;
export const MAX_QUEUE_ENTRIES = 100;
export const MAX_WATCH_LATER_ENTRIES = 200;
export const DEFAULT_PLAYBACK_PREFERENCES: PlaybackPreferences = {
  volume: 1,
  muted: false,
  speed: 1,
  autoNext: true,
  subtitle: null,
};

const MAX_ID_LENGTH = 160;
const MAX_LANGUAGE_LENGTH = 32;
const CONTROL_CHARS = /[\u0000-\u001f\u007f]/;

function freezeEntry(entry: WatchEntry): WatchEntry {
  return Object.freeze({ workId: entry.workId, itemId: entry.itemId });
}

function freezePreferences(prefs: PlaybackPreferences): PlaybackPreferences {
  return Object.freeze({
    volume: prefs.volume,
    muted: prefs.muted,
    speed: prefs.speed,
    autoNext: prefs.autoNext,
    subtitle: prefs.subtitle ? Object.freeze({ ...prefs.subtitle }) : null,
  });
}

function freezeSnapshot(snapshot: WatchSnapshot): WatchSnapshot {
  return Object.freeze({
    queue: Object.freeze(snapshot.queue.map(freezeEntry)) as WatchEntry[],
    watchLater: Object.freeze(snapshot.watchLater.map(freezeEntry)) as WatchEntry[],
    prefs: freezePreferences(snapshot.prefs),
  });
}

export const EMPTY_WATCH_SNAPSHOT: WatchSnapshot = freezeSnapshot({
  queue: [],
  watchLater: [],
  prefs: DEFAULT_PLAYBACK_PREFERENCES,
});

export function accountStorageKey(userId: number | null | undefined): string | null {
  if (typeof userId !== "number" || !Number.isInteger(userId) || userId <= 0) return null;
  return `${WATCH_STORAGE_PREFIX}${userId}`;
}

export function entryKey(entry: WatchEntry): string {
  return `${entry.workId}\u0000${entry.itemId}`;
}

export function sameWatchEntry(left: WatchEntry | null | undefined, right: WatchEntry | null | undefined): boolean {
  return Boolean(left && right && left.workId === right.workId && left.itemId === right.itemId);
}

function sanitizeId(value: unknown): string {
  if (typeof value !== "string") return "";
  const trimmed = value.trim();
  if (!trimmed || trimmed.length > MAX_ID_LENGTH || CONTROL_CHARS.test(trimmed)) return "";
  return trimmed;
}

export function normalizeWatchEntry(value: unknown): WatchEntry | null {
  if (!value || typeof value !== "object") return null;
  const record = value as { workId?: unknown; itemId?: unknown };
  const workId = sanitizeId(record.workId);
  const itemId = sanitizeId(record.itemId);
  if (!workId || !itemId) return null;
  return { workId, itemId };
}

function sanitizeEntries(raw: unknown, max: number): WatchEntry[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const entries: WatchEntry[] = [];
  for (const item of raw) {
    const entry = normalizeWatchEntry(item);
    if (!entry) continue;
    const key = entryKey(entry);
    if (seen.has(key)) continue;
    seen.add(key);
    entries.push(entry);
    if (entries.length >= max) break;
  }
  return entries;
}

export function normalizeSubtitleExt(ext: unknown): string {
  if (typeof ext !== "string") return "";
  return ext.trim().toLowerCase().replace(/^\./, "");
}

export function subtitlePreferenceFromTrack(track: { language?: string; ext: string }): SubtitlePreference {
  const ext = normalizeSubtitleExt(track.ext);
  if (ext !== "vtt" && ext !== "srt") return null;
  const rawLanguage = typeof track.language === "string" ? track.language : "";
  const language = rawLanguage.replace(CONTROL_CHARS, "").trim().slice(0, MAX_LANGUAGE_LENGTH);
  return { language, ext };
}

function sanitizeSubtitlePreference(raw: unknown): SubtitlePreference {
  if (!raw || typeof raw !== "object") return null;
  const record = raw as { language?: unknown; ext?: unknown };
  const ext = normalizeSubtitleExt(record.ext);
  if (ext !== "vtt" && ext !== "srt") return null;
  const rawLanguage = typeof record.language === "string" ? record.language : "";
  return {
    language: rawLanguage.replace(CONTROL_CHARS, "").trim().slice(0, MAX_LANGUAGE_LENGTH),
    ext,
  };
}

function sanitizeSpeed(raw: unknown): PlaybackSpeed {
  if (typeof raw === "number" && (PLAYBACK_SPEEDS as readonly number[]).includes(raw)) {
    return raw as PlaybackSpeed;
  }
  return 1;
}

function sanitizePreferences(raw: unknown): PlaybackPreferences {
  if (!raw || typeof raw !== "object") return { ...DEFAULT_PLAYBACK_PREFERENCES };
  const record = raw as Record<string, unknown>;
  const volume = typeof record.volume === "number" && Number.isFinite(record.volume)
    ? Math.min(1, Math.max(0, record.volume))
    : DEFAULT_PLAYBACK_PREFERENCES.volume;
  return {
    volume,
    muted: typeof record.muted === "boolean" ? record.muted : DEFAULT_PLAYBACK_PREFERENCES.muted,
    speed: sanitizeSpeed(record.speed),
    autoNext: typeof record.autoNext === "boolean" ? record.autoNext : DEFAULT_PLAYBACK_PREFERENCES.autoNext,
    subtitle: sanitizeSubtitlePreference(record.subtitle),
  };
}

function sanitizeContent(raw: unknown): WatchSnapshot {
  if (!raw || typeof raw !== "object") return EMPTY_WATCH_SNAPSHOT;
  const record = raw as Record<string, unknown>;
  return freezeSnapshot({
    queue: sanitizeEntries(record.queue, MAX_QUEUE_ENTRIES),
    watchLater: sanitizeEntries(record.watchLater, MAX_WATCH_LATER_ENTRIES),
    prefs: sanitizePreferences(record.prefs),
  });
}

function sanitizeStored(raw: unknown): WatchSnapshot {
  if (!raw || typeof raw !== "object") return EMPTY_WATCH_SNAPSHOT;
  const record = raw as { version?: unknown };
  if (record.version !== WATCH_STORAGE_VERSION) return EMPTY_WATCH_SNAPSHOT;
  return sanitizeContent(raw);
}

function localStorageOrNull(): Storage | null {
  try {
    if (typeof window === "undefined") return null;
    return window.localStorage ?? null;
  } catch {
    return null;
  }
}

const snapshotCache = new Map<string, WatchSnapshot>();
const listeners = new Set<() => void>();
let storageListenerBound = false;

function emitWatchChange(): void {
  for (const listener of Array.from(listeners)) {
    try {
      listener();
    } catch {
      /* a broken subscriber must not block the others */
    }
  }
}

function onStorageEvent(event: StorageEvent): void {
  if (event.key === null) snapshotCache.clear();
  else if (event.key.startsWith(WATCH_STORAGE_PREFIX)) snapshotCache.delete(event.key);
  else return;
  emitWatchChange();
}

export function subscribeWatchStore(listener: () => void): () => void {
  listeners.add(listener);
  if (!storageListenerBound && typeof window !== "undefined") {
    window.addEventListener("storage", onStorageEvent);
    storageListenerBound = true;
  }
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && storageListenerBound && typeof window !== "undefined") {
      window.removeEventListener("storage", onStorageEvent);
      storageListenerBound = false;
    }
  };
}

function readStoredSnapshot(key: string): WatchSnapshot {
  const cached = snapshotCache.get(key);
  if (cached) return cached;
  let snapshot = EMPTY_WATCH_SNAPSHOT;
  const storage = localStorageOrNull();
  if (storage) {
    try {
      const raw = storage.getItem(key);
      if (raw) snapshot = sanitizeStored(JSON.parse(raw));
    } catch {
      snapshot = EMPTY_WATCH_SNAPSHOT;
    }
  }
  snapshotCache.set(key, snapshot);
  return snapshot;
}

function writeSnapshot(key: string, next: WatchSnapshot): WatchSnapshot {
  const snapshot = freezeSnapshot(sanitizeContent(next));
  // Keep the in-memory snapshot even when storage is denied (private mode,
  // quota, policy): the action still works for this session and nothing throws.
  snapshotCache.set(key, snapshot);
  const storage = localStorageOrNull();
  if (storage) {
    try {
      storage.setItem(key, JSON.stringify({
        version: WATCH_STORAGE_VERSION,
        queue: snapshot.queue,
        watchLater: snapshot.watchLater,
        prefs: snapshot.prefs,
      }));
    } catch {
      /* storage unavailable: skip persisting instead of retrying in a loop */
    }
  }
  emitWatchChange();
  return snapshot;
}

export function getWatchSnapshot(userId: number | null | undefined): WatchSnapshot {
  const key = accountStorageKey(userId);
  if (!key) return EMPTY_WATCH_SNAPSHOT;
  return readStoredSnapshot(key);
}

function updateWatchSnapshot(
  userId: number | null | undefined,
  updater: (current: WatchSnapshot) => WatchSnapshot | null,
): WatchSnapshot | null {
  const key = accountStorageKey(userId);
  if (!key) return null;
  const current = readStoredSnapshot(key);
  const next = updater(current);
  if (!next) return current;
  return writeSnapshot(key, next);
}

export function inQueue(queue: ReadonlyArray<WatchEntry>, entry: WatchEntry | null | undefined): boolean {
  if (!entry) return false;
  return queue.some((item) => sameWatchEntry(item, entry));
}

export function inWatchLater(list: ReadonlyArray<WatchEntry>, entry: WatchEntry | null | undefined): boolean {
  if (!entry) return false;
  return list.some((item) => sameWatchEntry(item, entry));
}

// Queue order is append-only and de-duplicated. A full queue drops its oldest
// entry so the newest request is never silently lost.
export function appendQueueEntry(snapshot: WatchSnapshot, rawEntry: unknown): WatchSnapshot | null {
  const entry = normalizeWatchEntry(rawEntry);
  if (!entry) return null;
  if (inQueue(snapshot.queue, entry)) return null;
  const next = [...snapshot.queue, entry];
  return { ...snapshot, queue: next.length > MAX_QUEUE_ENTRIES ? next.slice(next.length - MAX_QUEUE_ENTRIES) : next };
}

export function addQueueEntry(userId: number | null | undefined, entry: WatchEntry): WatchSnapshot | null {
  return updateWatchSnapshot(userId, (current) => appendQueueEntry(current, entry));
}

export function removeQueueEntry(userId: number | null | undefined, entry: WatchEntry): WatchSnapshot | null {
  return updateWatchSnapshot(userId, (current) => {
    if (!inQueue(current.queue, entry)) return null;
    return { ...current, queue: current.queue.filter((item) => !sameWatchEntry(item, entry)) };
  });
}

export function toggleQueueEntry(
  userId: number | null | undefined,
  entry: WatchEntry,
): { snapshot: WatchSnapshot; added: boolean } | null {
  const normalized = normalizeWatchEntry(entry);
  if (!normalized) return null;
  let added = false;
  const snapshot = updateWatchSnapshot(userId, (current) => {
    if (inQueue(current.queue, normalized)) {
      added = false;
      return { ...current, queue: current.queue.filter((item) => !sameWatchEntry(item, normalized)) };
    }
    added = true;
    const next = [...current.queue, normalized];
    return { ...current, queue: next.length > MAX_QUEUE_ENTRIES ? next.slice(next.length - MAX_QUEUE_ENTRIES) : next };
  });
  return snapshot ? { snapshot, added } : null;
}

export function clearQueue(userId: number | null | undefined): WatchSnapshot | null {
  return updateWatchSnapshot(userId, (current) => (current.queue.length ? { ...current, queue: [] } : null));
}

// Watch later is newest-first, separate from favorites and playback history.
export function toggleWatchLaterEntry(
  userId: number | null | undefined,
  entry: WatchEntry,
): { snapshot: WatchSnapshot; added: boolean } | null {
  const normalized = normalizeWatchEntry(entry);
  if (!normalized) return null;
  let added = false;
  const snapshot = updateWatchSnapshot(userId, (current) => {
    if (inWatchLater(current.watchLater, normalized)) {
      added = false;
      return { ...current, watchLater: current.watchLater.filter((item) => !sameWatchEntry(item, normalized)) };
    }
    added = true;
    return {
      ...current,
      watchLater: [normalized, ...current.watchLater].slice(0, MAX_WATCH_LATER_ENTRIES),
    };
  });
  return snapshot ? { snapshot, added } : null;
}

export function removeWatchLaterEntry(userId: number | null | undefined, entry: WatchEntry): WatchSnapshot | null {
  return updateWatchSnapshot(userId, (current) => {
    if (!inWatchLater(current.watchLater, entry)) return null;
    return { ...current, watchLater: current.watchLater.filter((item) => !sameWatchEntry(item, entry)) };
  });
}

export function clearWatchLater(userId: number | null | undefined): WatchSnapshot | null {
  return updateWatchSnapshot(userId, (current) => (current.watchLater.length ? { ...current, watchLater: [] } : null));
}

export function updatePlaybackPreferences(
  userId: number | null | undefined,
  patch: Partial<PlaybackPreferences>,
): WatchSnapshot | null {
  return updateWatchSnapshot(userId, (current) => {
    const nextPrefs = sanitizePreferences({ ...current.prefs, ...patch });
    return { ...current, prefs: nextPrefs };
  });
}

// The entry that follows the current one: the next queue slot when the current
// item is queued, otherwise the queue head. The last queued item has no next.
export function nextQueueEntry(queue: ReadonlyArray<WatchEntry>, current: WatchEntry): WatchEntry | null {
  if (!queue.length) return null;
  const index = queue.findIndex((item) => sameWatchEntry(item, current));
  if (index >= 0) return queue[index + 1] ?? null;
  return queue.find((item) => !sameWatchEntry(item, current)) ?? null;
}

export function queueCandidatesAfter(queue: ReadonlyArray<WatchEntry>, current: WatchEntry): WatchEntry[] {
  const index = queue.findIndex((item) => sameWatchEntry(item, current));
  if (index >= 0) return queue.slice(index + 1);
  return queue.filter((item) => !sameWatchEntry(item, current));
}

// Checks each candidate once in order and returns the first playable entry.
// Failed permission / lookup checks are skipped without wrapping or looping.
export async function findNextPlayableQueueEntry(
  queue: ReadonlyArray<WatchEntry>,
  current: WatchEntry,
  isPlayable: (entry: WatchEntry) => Promise<boolean> | boolean,
): Promise<{ next: WatchEntry | null; skipped: WatchEntry[] }> {
  const skipped: WatchEntry[] = [];
  for (const candidate of queueCandidatesAfter(queue, current)) {
    let ok = false;
    try {
      ok = await isPlayable(candidate);
    } catch {
      ok = false;
    }
    if (ok) return { next: candidate, skipped };
    skipped.push(candidate);
  }
  return { next: null, skipped };
}

// Picks a playable subtitle matching the remembered language / format. When the
// remembered language is not offered in a playable format, nothing is applied.
export function pickPreferredSubtitleIndex(
  tracks: ReadonlyArray<{ language?: string; ext: string }>,
  pref: SubtitlePreference,
): number {
  if (!pref) return -1;
  const playable = tracks
    .map((track, index) => ({ track, index }))
    .filter(({ track }) => {
      const ext = normalizeSubtitleExt(track.ext);
      return ext === "vtt" || ext === "srt";
    });
  if (!playable.length) return -1;
  const language = pref.language.trim().toLowerCase();
  const ext = normalizeSubtitleExt(pref.ext);
  if (language) {
    const exact = playable.find(({ track }) =>
      normalizeSubtitleExt(track.ext) === ext && (track.language ?? "").trim().toLowerCase() === language);
    if (exact) return exact.index;
    const sameLanguage = playable.find(({ track }) => (track.language ?? "").trim().toLowerCase() === language);
    return sameLanguage ? sameLanguage.index : -1;
  }
  const sameExt = playable.find(({ track }) => normalizeSubtitleExt(track.ext) === ext);
  return sameExt ? sameExt.index : playable[0].index;
}

export function resetWatchStoreForTests(): void {
  snapshotCache.clear();
}
