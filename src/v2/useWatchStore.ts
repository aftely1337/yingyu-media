import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import type { V2VideoEpisode } from "@91/client";
import { client } from "@/client";
import { useOptionalAuth } from "@/admin/AuthContext";
import {
  accountStorageKey,
  addQueueEntry,
  clearQueue,
  clearWatchLater,
  getWatchSnapshot,
  removeQueueEntry,
  removeWatchLaterEntry,
  subscribeWatchStore,
  toggleQueueEntry,
  toggleWatchLaterEntry,
  updatePlaybackPreferences,
  type PlaybackPreferences,
  type WatchEntry,
  type WatchSnapshot,
} from "./watchStore";

export type WatchAccount = {
  userId: number | null;
  ready: boolean;
  snapshot: WatchSnapshot;
  addToQueue: (entry: WatchEntry) => WatchSnapshot | null;
  removeFromQueue: (entry: WatchEntry) => WatchSnapshot | null;
  toggleQueue: (entry: WatchEntry) => { snapshot: WatchSnapshot; added: boolean } | null;
  clearQueue: () => WatchSnapshot | null;
  toggleWatchLater: (entry: WatchEntry) => { snapshot: WatchSnapshot; added: boolean } | null;
  removeWatchLater: (entry: WatchEntry) => WatchSnapshot | null;
  clearWatchLater: () => WatchSnapshot | null;
  updatePrefs: (patch: Partial<PlaybackPreferences>) => WatchSnapshot | null;
};

// Subscribes to the device-local store for the signed-in account. A missing or
// invalid account id never reads or writes shared storage; actions are skipped
// instead, and switching accounts switches to that account's own key.
export function useWatchAccount(): WatchAccount {
  const auth = useOptionalAuth();
  const rawUserId = auth?.userId;
  const userId = typeof rawUserId === "number" && Number.isInteger(rawUserId) && rawUserId > 0 ? rawUserId : null;
  const userIdRef = useRef<number | null>(userId);
  userIdRef.current = accountStorageKey(userId) ? userId : null;

  const subscribe = useCallback((listener: () => void) => subscribeWatchStore(listener), []);
  const getSnapshot = useCallback(() => getWatchSnapshot(userId), [userId]);
  const snapshot = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);

  const addToQueue = useCallback((entry: WatchEntry) => addQueueEntry(userIdRef.current, entry), []);
  const removeFromQueue = useCallback((entry: WatchEntry) => removeQueueEntry(userIdRef.current, entry), []);
  const toggleQueue = useCallback((entry: WatchEntry) => toggleQueueEntry(userIdRef.current, entry), []);
  const clearQueueEntries = useCallback(() => clearQueue(userIdRef.current), []);
  const toggleWatchLater = useCallback((entry: WatchEntry) => toggleWatchLaterEntry(userIdRef.current, entry), []);
  const removeWatchLater = useCallback((entry: WatchEntry) => removeWatchLaterEntry(userIdRef.current, entry), []);
  const clearLater = useCallback(() => clearWatchLater(userIdRef.current), []);
  const updatePrefs = useCallback(
    (patch: Partial<PlaybackPreferences>) => updatePlaybackPreferences(userIdRef.current, patch),
    [],
  );

  return useMemo<WatchAccount>(() => ({
    userId,
    ready: userIdRef.current !== null,
    snapshot,
    addToQueue,
    removeFromQueue,
    toggleQueue,
    clearQueue: clearQueueEntries,
    toggleWatchLater,
    removeWatchLater,
    clearWatchLater: clearLater,
    updatePrefs,
  }), [
    userId,
    snapshot,
    addToQueue,
    removeFromQueue,
    toggleQueue,
    clearQueueEntries,
    toggleWatchLater,
    removeWatchLater,
    clearLater,
    updatePrefs,
  ]);
}

export type WatchEntryDetail = {
  status: "loading" | "ready" | "unavailable";
  workTitle?: string;
  fileName?: string;
  episodeIndex?: number;
  episodeCount?: number;
};

type KnownWork = {
  workId: string;
  title: string;
  episodes: V2VideoEpisode[];
};

type WorkInfo = {
  title: string;
  episodes: V2VideoEpisode[];
};

type WorkResolution =
  | { status: "ready"; work: WorkInfo }
  | { status: "error" };

// Resolves the display names for stored {workId, itemId} entries on demand.
// Only ids are stored; titles and file names always come from the authenticated
// API. Each work is requested at most once per resolution round, so missing or
// forbidden entries become "unavailable" without retry loops.
export function useWatchEntryDetails(
  entries: ReadonlyArray<WatchEntry>,
  knownWork?: KnownWork | null,
): { details: Map<string, WatchEntryDetail>; reload: () => void } {
  const workIdsKey = useMemo(
    () => Array.from(new Set(entries.map((entry) => entry.workId))).sort().join("\u0000"),
    [entries],
  );
  const [works, setWorks] = useState<Record<string, WorkResolution>>({});
  const attemptedRef = useRef<Set<string>>(new Set());
  const tokenRef = useRef(0);
  const [nonce, setNonce] = useState(0);
  const knownWorkId = knownWork?.workId ?? "";

  useEffect(() => {
    const ids = workIdsKey ? workIdsKey.split("\u0000") : [];
    const pending = ids.filter((workId) => workId !== knownWorkId && !attemptedRef.current.has(workId));
    if (!pending.length) return;
    const token = tokenRef.current;
    for (const workId of pending) attemptedRef.current.add(workId);
    void (async () => {
      for (const workId of pending) {
        if (tokenRef.current !== token) return;
        let resolution: WorkResolution;
        try {
          const data = await client.v2.videoWork(workId);
          resolution = {
            status: "ready",
            work: {
              title: data.title,
              episodes: Array.isArray(data.episodes) ? data.episodes : [],
            },
          };
        } catch {
          resolution = { status: "error" };
        }
        if (tokenRef.current !== token) return;
        setWorks((previous) => (previous[workId] ? previous : { ...previous, [workId]: resolution }));
      }
    })();
  }, [workIdsKey, knownWorkId, nonce]);

  const reload = useCallback(() => {
    tokenRef.current += 1;
    attemptedRef.current.clear();
    setWorks({});
    setNonce((value) => value + 1);
  }, []);

  const knownEpisodes = knownWork?.episodes;
  const knownTitle = knownWork?.title ?? "";
  const details = useMemo(() => {
    const map = new Map<string, WatchEntryDetail>();
    for (const entry of entries) {
      const key = `${entry.workId}\u0000${entry.itemId}`;
      if (map.has(key)) continue;
      let info: WorkResolution | undefined;
      if (knownWork && entry.workId === knownWorkId) {
        info = { status: "ready", work: { title: knownTitle, episodes: knownEpisodes ?? [] } };
      } else {
        info = works[entry.workId];
      }
      if (!info) {
        map.set(key, { status: "loading" });
        continue;
      }
      if (info.status !== "ready") {
        map.set(key, { status: "unavailable" });
        continue;
      }
      const index = info.work.episodes.findIndex((episode) => episode.itemId === entry.itemId);
      if (index < 0) {
        map.set(key, { status: "unavailable" });
        continue;
      }
      map.set(key, {
        status: "ready",
        workTitle: info.work.title,
        fileName: info.work.episodes[index].fileName,
        episodeIndex: index + 1,
        episodeCount: info.work.episodes.length,
      });
    }
    return map;
  }, [entries, works, knownWorkId, knownTitle, knownEpisodes, knownWork]);

  return { details, reload };
}
