import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useLocation } from "react-router";
import type {
  V2HistoryClearResult,
  V2HistoryRecordKind,
  V2HistoryRecordResult,
  V2UserSummary,
} from "@91/client";
import { VideoWrites } from "./videoWrites";
import { client } from "@/client";
import { useOptionalAuth } from "@/admin/AuthContext";

export type RecordHistoryInput = {
  workId: string;
  kind: V2HistoryRecordKind;
  itemId?: string;
};

type UserDataContextValue = {
  summary: V2UserSummary | null;
  loading: boolean;
  error: string | null;
  historyEpoch: number;
  videoWrites: VideoWrites | null;
  refresh: () => void;
  recordHistory: (input: RecordHistoryInput) => Promise<V2HistoryRecordResult | null>;
  clearHistory: () => Promise<V2HistoryClearResult>;
};

const DEFAULT_CONTEXT: UserDataContextValue = {
  summary: null,
  loading: false,
  error: null,
  historyEpoch: 0,
  videoWrites: null,
  refresh: () => {},
  recordHistory: async () => null,
  clearHistory: async () => {
    throw new Error("用户数据上下文不可用");
  },
};

const UserDataContext = createContext<UserDataContextValue>(DEFAULT_CONTEXT);

export const USER_DATA_CHANGED_EVENT = "v2:user-data-changed";

export function notifyUserDataChanged(): void {
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event(USER_DATA_CHANGED_EVENT));
  }
}

export function useUserData(): UserDataContextValue {
  return useContext(UserDataContext);
}

export function UserDataProvider({ children }: { children: ReactNode }) {
  const location = useLocation();
  const auth = useOptionalAuth();
  const userId = auth?.userId ?? null;
  const userIdRef = useRef(userId);
  userIdRef.current = userId;
  const previousUserRef = useRef<number | null | undefined>(undefined);
  const [summary, setSummary] = useState<V2UserSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [historyEpoch, setHistoryEpoch] = useState(0);
  // Even before summary resolves, protect the authenticated write. Epoch 0
  // saves progress only and cannot create or revive a history record.
  const videoWrites = useMemo(() => userId
    ? new VideoWrites(userId, historyEpoch) : null, [userId, historyEpoch]);
  useLayoutEffect(() => videoWrites?.activate(), [videoWrites]);
  const epochRef = useRef(0);
  const generationRef = useRef(0);

  const applySummary = useCallback((next: V2UserSummary) => {
    if (next.historyEpoch < epochRef.current) return;
    setSummary(next);
    if (next.historyEpoch > 0) {
      epochRef.current = next.historyEpoch;
      setHistoryEpoch(next.historyEpoch);
    }
  }, []);

  const refresh = useCallback(() => {
    const generation = ++generationRef.current;
    const requestUser = userIdRef.current;
    setLoading(true);
    client.v2.summary().then(
      (next) => {
        if (generationRef.current !== generation || userIdRef.current !== requestUser) return;
        applySummary(next);
        setError(null);
        setLoading(false);
      },
      () => {
        if (generationRef.current !== generation || userIdRef.current !== requestUser) return;
        setError("收藏与历史计数读取失败");
        setLoading(false);
      },
    );
  }, [applySummary]);

  // Refresh on route changes so counts follow navigation and a stale epoch
  // from another session is replaced before the next activity. A changed
  // account identity drops the previous user's counts before reloading.
  useEffect(() => {
    const previous = previousUserRef.current;
    const changed = previous !== undefined && previous !== userId;
    previousUserRef.current = userId;
    if (changed) {
      generationRef.current++;
      epochRef.current = 0;
      setHistoryEpoch(0);
      setSummary(null);
      setError(null);
    }
    refresh();
  }, [location.pathname, userId, refresh]);

  useEffect(() => {
    const onFocus = () => refresh();
    const onVisibility = () => {
      if (document.visibilityState === "visible") refresh();
    };
    const onChanged = () => refresh();
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener(USER_DATA_CHANGED_EVENT, onChanged);
    return () => {
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener(USER_DATA_CHANGED_EVENT, onChanged);
    };
  }, [refresh]);

  // Every explicit activity first reads the current epoch from the server.
  // That keeps a new action after another session cleared history recordable,
  // while an activity that races the clear still carries the old epoch and is
  // ignored by the server instead of resurrecting cleared rows.
  const recordHistory = useCallback(async (input: RecordHistoryInput) => {
    const requestUser = userIdRef.current;
    let epoch = epochRef.current;
    try {
      const latest = await client.v2.summary();
      if (userIdRef.current !== requestUser) return null;
      applySummary(latest);
      epoch = latest.historyEpoch;
      setError(null);
    } catch {
      /* fall back to the last known epoch */
    }
    // An account switch while summary() was in flight must not write the old
    // activity into the newly logged-in account using the new session cookie.
    if (userIdRef.current !== requestUser) return null;
    try {
      const result = await client.v2.recordHistory({
        workId: input.workId,
        kind: input.kind,
        ...(input.itemId ? { itemId: input.itemId } : {}),
        ...(epoch > 0 ? { historyEpoch: epoch } : {}),
      });
      if (userIdRef.current !== requestUser) return null;
      if (result.historyEpoch > epochRef.current) {
        epochRef.current = result.historyEpoch;
        setHistoryEpoch(result.historyEpoch);
      }
      if (result.recorded) refresh();
      return result;
    } catch {
      return null;
    }
  }, [applySummary, refresh]);

  const clearHistory = useCallback(async () => {
    const requestUser = userIdRef.current;
    const result = await client.v2.clearHistory();
    if (userIdRef.current !== requestUser) return result;
    epochRef.current = result.historyEpoch;
    setHistoryEpoch(result.historyEpoch);
    refresh();
    return result;
  }, [refresh]);

  const value = useMemo<UserDataContextValue>(() => ({
    summary,
    loading,
    error,
    historyEpoch,
    videoWrites,
    refresh,
    recordHistory,
    clearHistory,
  }), [summary, loading, error, historyEpoch, videoWrites, refresh, recordHistory, clearHistory]);

  return <UserDataContext.Provider value={value}>{children}</UserDataContext.Provider>;
}
