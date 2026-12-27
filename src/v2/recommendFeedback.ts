import { useCallback, useEffect, useMemo, useState } from "react";

// Local-only "not interested" feedback for recommendation surfaces. The
// browser keeps at most FEEDBACK_MAX_ENTRIES work IDs and timestamps under a
// positive account ID; it never stores titles, paths or tokens. Account
// identity is required, so unknown identities never share a fallback bucket.

export const FEEDBACK_STORAGE_PREFIX = "v2:recommend-feedback:";
export const FEEDBACK_CHANGED_EVENT = "v2:recommend-feedback-changed";
export const FEEDBACK_MAX_ENTRIES = 80;
export const FEEDBACK_TTL_MS = 30 * 24 * 60 * 60 * 1000;
const FUTURE_SKEW_MS = 5 * 60 * 1000;
const WORK_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/;

export type RecommendFeedbackEntry = { workId: string; at: number };
export type RecommendFeedbackSnapshot = { entries: RecommendFeedbackEntry[]; persistent: boolean };

type MemoryState = { entries: RecommendFeedbackEntry[]; dirty: boolean };
const memory = new Map<number, MemoryState>();

function validUserId(userId: number | null | undefined): userId is number {
  return typeof userId === "number" && Number.isInteger(userId) && userId > 0;
}

function validWorkId(workId: unknown): workId is string {
  return typeof workId === "string" && WORK_ID_PATTERN.test(workId);
}

function cloneEntries(entries: RecommendFeedbackEntry[]): RecommendFeedbackEntry[] {
  return entries.map((entry) => ({ workId: entry.workId, at: entry.at }));
}

function normalizeEntries(raw: unknown, now: number): RecommendFeedbackEntry[] {
  if (!Array.isArray(raw)) return [];
  const byId = new Map<string, number>();
  for (const item of raw) {
    if (!item || typeof item !== "object") continue;
    const workId = (item as { workId?: unknown }).workId;
    const at = (item as { at?: unknown }).at;
    if (!validWorkId(workId) || typeof at !== "number" || !Number.isFinite(at)) continue;
    const timestamp = Math.trunc(at);
    if (timestamp <= now - FEEDBACK_TTL_MS || timestamp > now + FUTURE_SKEW_MS) continue;
    const previous = byId.get(workId);
    if (previous === undefined || timestamp > previous) byId.set(workId, timestamp);
  }
  return Array.from(byId.entries())
    .map(([workId, at]) => ({ workId, at }))
    .sort((left, right) => right.at - left.at || left.workId.localeCompare(right.workId))
    .slice(0, FEEDBACK_MAX_ENTRIES);
}

function safeStorage(): Storage | null {
  try {
    if (typeof window === "undefined") return null;
    return window.localStorage;
  } catch {
    return null;
  }
}

export function feedbackStorageKey(userId: number): string {
  return `${FEEDBACK_STORAGE_PREFIX}${userId}`;
}

function emitChanged(userId: number): void {
  if (typeof window === "undefined") return;
  if (typeof CustomEvent === "function") {
    window.dispatchEvent(new CustomEvent(FEEDBACK_CHANGED_EVENT, { detail: { userId } }));
  } else {
    window.dispatchEvent(new Event(FEEDBACK_CHANGED_EVENT));
  }
}

export function readRecommendFeedback(
  userId: number | null | undefined,
  now = Date.now(),
): RecommendFeedbackSnapshot {
  if (!validUserId(userId)) return { entries: [], persistent: false };
  const cached = memory.get(userId);
  if (cached?.dirty) return { entries: cloneEntries(cached.entries), persistent: false };
  const storage = safeStorage();
  if (!storage) return { entries: cloneEntries(cached?.entries ?? []), persistent: false };
  try {
    const raw = storage.getItem(feedbackStorageKey(userId));
    if (!raw) return { entries: [], persistent: true };
    let parsed: unknown = [];
    try {
      parsed = JSON.parse(raw);
    } catch {
      parsed = [];
    }
    return { entries: normalizeEntries(parsed, now), persistent: true };
  } catch {
    return { entries: cloneEntries(cached?.entries ?? []), persistent: false };
  }
}

function persistEntries(
  userId: number,
  rawEntries: RecommendFeedbackEntry[],
  now = Date.now(),
): RecommendFeedbackSnapshot {
  const entries = normalizeEntries(rawEntries, now);
  let persistent = false;
  const storage = safeStorage();
  if (storage) {
    try {
      storage.setItem(feedbackStorageKey(userId), JSON.stringify(entries));
      persistent = true;
    } catch {
      persistent = false;
    }
  }
  memory.set(userId, { entries, dirty: !persistent });
  emitChanged(userId);
  return { entries: cloneEntries(entries), persistent };
}

export function hideRecommendFeedbackWork(
  userId: number | null | undefined,
  workId: unknown,
  now = Date.now(),
): RecommendFeedbackSnapshot | null {
  if (!validUserId(userId) || !validWorkId(workId)) return null;
  const current = readRecommendFeedback(userId, now);
  const entries = normalizeEntries(
    [{ workId, at: now }, ...current.entries.filter((entry) => entry.workId !== workId)],
    now,
  );
  return persistEntries(userId, entries, now);
}

export function restoreRecommendFeedbackWork(
  userId: number | null | undefined,
  workId: unknown,
  now = Date.now(),
): RecommendFeedbackSnapshot | null {
  if (!validUserId(userId) || !validWorkId(workId)) return null;
  const current = readRecommendFeedback(userId, now);
  return persistEntries(userId, current.entries.filter((entry) => entry.workId !== workId), now);
}

export function restoreAllRecommendFeedback(
  userId: number | null | undefined,
  now = Date.now(),
): RecommendFeedbackSnapshot | null {
  if (!validUserId(userId)) return null;
  return persistEntries(userId, [], now);
}

export function resetRecommendFeedbackMemoryForTests(): void {
  memory.clear();
}

export type UseRecommendFeedbackResult = {
  enabled: boolean;
  entries: RecommendFeedbackEntry[];
  hiddenIds: Set<string>;
  storageWarning: boolean;
  lastHidden: string | null;
  hide: (workId: string) => void;
  restore: (workId: string) => void;
  restoreAll: () => void;
  undoLast: () => void;
};

type HookState = {
  userId: number | null;
  entries: RecommendFeedbackEntry[];
  persistent: boolean;
  lastHidden: string | null;
  warning: boolean;
};

export function useRecommendFeedback(userId: number | null | undefined): UseRecommendFeedbackResult {
  const targetUser = validUserId(userId) ? userId : null;
  const [state, setState] = useState<HookState>(() => {
    const snapshot = readRecommendFeedback(targetUser);
    return {
      userId: targetUser,
      entries: snapshot.entries,
      persistent: snapshot.persistent,
      lastHidden: null,
      warning: targetUser !== null && !snapshot.persistent,
    };
  });

  useEffect(() => {
    const snapshot = readRecommendFeedback(targetUser);
    setState((previous) => ({
      userId: targetUser,
      entries: snapshot.entries,
      persistent: snapshot.persistent,
      lastHidden: previous.userId === targetUser ? previous.lastHidden : null,
      warning: targetUser !== null && !snapshot.persistent,
    }));
    if (targetUser === null || typeof window === "undefined") return;
    const sync = (event: Event) => {
      const detail = (event as CustomEvent<{ userId?: number }>).detail;
      if (detail && typeof detail.userId === "number" && detail.userId !== targetUser) return;
      const next = readRecommendFeedback(targetUser);
      setState((previous) => {
        if (previous.userId !== targetUser) return previous;
        return {
          ...previous,
          entries: next.entries,
          persistent: next.persistent,
          warning: previous.warning || !next.persistent,
        };
      });
    };
    const onStorage = (event: StorageEvent) => {
      if (event.key && event.key !== feedbackStorageKey(targetUser)) return;
      const next = readRecommendFeedback(targetUser);
      setState((previous) => {
        if (previous.userId !== targetUser) return previous;
        return { ...previous, entries: next.entries, persistent: next.persistent };
      });
    };
    window.addEventListener(FEEDBACK_CHANGED_EVENT, sync);
    window.addEventListener("storage", onStorage);
    return () => {
      window.removeEventListener(FEEDBACK_CHANGED_EVENT, sync);
      window.removeEventListener("storage", onStorage);
    };
  }, [targetUser]);

  const current = state.userId === targetUser
    ? state
    : { userId: targetUser, entries: [], persistent: false, lastHidden: null, warning: false };
  const enabled = targetUser !== null;

  const hide = useCallback((workId: string) => {
    if (targetUser === null) return;
    const snapshot = hideRecommendFeedbackWork(targetUser, workId);
    if (!snapshot) return;
    setState((previous) => previous.userId === targetUser ? {
      ...previous,
      entries: snapshot.entries,
      persistent: snapshot.persistent,
      lastHidden: workId,
      warning: previous.warning || !snapshot.persistent,
    } : previous);
  }, [targetUser]);

  const restore = useCallback((workId: string) => {
    if (targetUser === null) return;
    const snapshot = restoreRecommendFeedbackWork(targetUser, workId);
    if (!snapshot) return;
    setState((previous) => previous.userId === targetUser ? {
      ...previous,
      entries: snapshot.entries,
      persistent: snapshot.persistent,
      lastHidden: previous.lastHidden === workId ? null : previous.lastHidden,
      warning: previous.warning || !snapshot.persistent,
    } : previous);
  }, [targetUser]);

  const restoreAll = useCallback(() => {
    if (targetUser === null) return;
    const snapshot = restoreAllRecommendFeedback(targetUser);
    if (!snapshot) return;
    setState((previous) => previous.userId === targetUser ? {
      ...previous,
      entries: snapshot.entries,
      persistent: snapshot.persistent,
      lastHidden: null,
      warning: previous.warning || !snapshot.persistent,
    } : previous);
  }, [targetUser]);

  const undoLast = useCallback(() => {
    if (targetUser === null || current.lastHidden === null) return;
    const snapshot = restoreRecommendFeedbackWork(targetUser, current.lastHidden);
    if (!snapshot) return;
    setState((previous) => previous.userId === targetUser ? {
      ...previous,
      entries: snapshot.entries,
      persistent: snapshot.persistent,
      lastHidden: null,
      warning: previous.warning || !snapshot.persistent,
    } : previous);
  }, [current.lastHidden, targetUser]);

  const hiddenIds = useMemo(
    () => new Set(current.entries.map((entry) => entry.workId)),
    [current.entries],
  );

  return {
    enabled,
    entries: current.entries,
    hiddenIds,
    storageWarning: enabled && current.warning,
    lastHidden: enabled ? current.lastHidden : null,
    hide,
    restore,
    restoreAll,
    undoLast,
  };
}
