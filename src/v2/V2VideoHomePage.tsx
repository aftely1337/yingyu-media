import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { Link, useLocation, useSearchParams } from "react-router";
import {
  Bookmark,
  BookOpen,
  ChevronDown,
  Clock,
  Heart,
  History,
  Image as ImageIcon,
  Layers,
  LibraryBig,
  ListVideo,
  RefreshCw,
  RotateCcw,
  Search,
  Shuffle,
  Users,
  VideoOff,
  X,
} from "lucide-react";
import type {
  V2VideoFeedKind,
  V2VideoFeedParams,
  V2VideoFeedResult,
  V2VideoListItem,
  V2VideoListFacets,
  V2VideoListSort,
} from "@91/client";
import { ShortVideoIcon } from "@/components/icons/ShortVideoIcon";
import { client } from "@/client";
import { useOptionalAuth } from "@/admin/AuthContext";
import { errorMessage, useMediaQuery, usePageTitle } from "./hooks";
import { categoryLabel, formatBytes } from "./format";
import {
  VideoCard,
  effectiveMeta,
  useVideoMetaProbe,
} from "./VideoCard";
import { canHoverPreview, HOVER_PREVIEW_DELAY_MS } from "./quickPreview";
import { SearchAssistPanel, useSearchAssist } from "./SearchAssistPanel";
import {
  clearConditionMemory,
  normalizeConditions,
  type SearchConditionMap,
} from "./searchAssist";
import {
  findV2Snapshot,
  saveV2Snapshot,
  scheduleScrollRestore,
  type V2FeedSnapshot,
} from "./navigationMemory";
import { applyProgressOverrides } from "./progressOverrides";
import { loadPreviewEnabled } from "./previewSetting";
import { USER_DATA_CHANGED_EVENT } from "./userData";
import { useRecommendFeedback } from "./recommendFeedback";
import { RecommendFeedbackBar } from "./RecommendFeedbackBar";
import { useWatchAccount } from "./useWatchStore";
import { inQueue, inWatchLater } from "./watchStore";

const PAGE_SIZE = 24;

const VIDEO_SORTS: { value: V2VideoListSort | ""; label: string; shortLabel: string }[] = [
  { value: "", label: "默认排序（最热）", shortLabel: "默认排序" },
  { value: "hot", label: "最热", shortLabel: "最热" },
  { value: "latest", label: "最新", shortLabel: "最新" },
  { value: "recent", label: "最近观看", shortLabel: "最近观看" },
  { value: "title", label: "标题 A → Z", shortLabel: "标题 A→Z" },
  { value: "-title", label: "标题 Z → A", shortLabel: "标题 Z→A" },
  { value: "size", label: "体积大 → 小", shortLabel: "体积大→小" },
  { value: "-size", label: "体积小 → 大", shortLabel: "体积小→大" },
  { value: "id", label: "条目编号升序", shortLabel: "编号升序" },
  { value: "-id", label: "条目编号降序", shortLabel: "编号降序" },
];

const VIDEO_SORT_VALUES = new Set<string>(VIDEO_SORTS.map((entry) => entry.value));

const SECONDARY_LINKS = [
  { to: "/library?mediaType=image", label: "图库", key: "gallery", icon: ImageIcon },
  { to: "/library?category=comic", label: "漫画", key: "comic", icon: BookOpen },
  { to: "/library/collections", label: "合集", key: "collections", icon: Layers },
  { to: "/library/series", label: "系列", key: "series", icon: Layers },
  { to: "/library/subjects", label: "作者与来源", key: "subjects", icon: Users },
  { to: "/library/favorites", label: "我的收藏", key: "favorites", icon: Heart },
  { to: "/library/watch-later", label: "稍后观看", key: "watch-later", icon: Bookmark },
  { to: "/library/queue", label: "播放队列", key: "queue", icon: ListVideo },
  { to: "/library/history", label: "历史记录", key: "history", icon: History },
  { to: "/library", label: "作品库", key: "library", icon: LibraryBig },
];

// Desktop keeps the header's favorites/history/watch-later/queue (and the
// library nav) as the single entry points, so the home strip only carries
// media-type shortcuts.  Narrow screens keep common entries with shorts and
// fold the rest into an explicit 更多 menu instead of stacking rows.
const linksByKeys = (keys: string[]) =>
  keys.map((key) => SECONDARY_LINKS.find((entry) => entry.key === key)).filter((entry): entry is (typeof SECONDARY_LINKS)[number] => Boolean(entry));
const DESKTOP_LINKS = linksByKeys(["gallery", "comic", "collections", "series", "subjects"]);
const MOBILE_PRIMARY_LINKS = linksByKeys(["gallery", "comic", "collections", "favorites"]);
const MOBILE_MORE_LINKS = linksByKeys(["series", "subjects", "watch-later", "queue", "history"]);

type HomeTab = "recommend" | "latest";

type VideoHomeParams = {
  q: string;
  tag: string;
  sort: V2VideoListSort | "";
  category: string;
  treeCategory: string;
  tab: HomeTab;
};

type FeedState = {
  key: string;
  token: string;
  cursor: number;
  complete: boolean;
  items: V2VideoListItem[];
  total: number;
  totalBytes: number;
  facets: V2VideoListFacets;
};

const EMPTY_FACETS: V2VideoListFacets = { categories: [], treeCategories: [], tags: [] };

function parseVideoHomeParams(searchParams: URLSearchParams): VideoHomeParams {
  const q = (searchParams.get("q") ?? "").trim().slice(0, 200);
  const tag = (searchParams.get("tag") ?? "").trim().slice(0, 120);
  const rawSort = (searchParams.get("sort") ?? "").trim();
  const sort = (VIDEO_SORT_VALUES.has(rawSort) ? rawSort : "") as V2VideoListSort | "";
  const category = (searchParams.get("category") ?? "").trim().slice(0, 120);
  const treeCategory = (searchParams.get("treeCategory") ?? "").trim().slice(0, 120);
  const tab: HomeTab = searchParams.get("tab") === "latest" ? "latest" : "recommend";
  return { q, tag, sort, category, treeCategory, tab };
}

function serializeVideoHomeParams(state: VideoHomeParams): URLSearchParams {
  const params = new URLSearchParams();
  if (state.q) params.set("q", state.q);
  if (state.tag) params.set("tag", state.tag);
  if (state.sort) params.set("sort", state.sort);
  if (state.category) params.set("category", state.category);
  if (state.treeCategory) params.set("treeCategory", state.treeCategory);
  if (state.tab === "latest") params.set("tab", "latest");
  return params;
}

function homeConditionMap(params: VideoHomeParams): SearchConditionMap {
  return normalizeConditions({
    q: params.q,
    tag: params.tag,
    category: params.category,
    treeCategory: params.treeCategory,
    sort: params.sort,
    tab: params.tab === "latest" ? "latest" : "",
  });
}

function applyHomeConditions(saved: SearchConditionMap): VideoHomeParams {
  const query = new URLSearchParams();
  for (const key of ["q", "tag", "category", "treeCategory", "sort", "tab"]) {
    const value = saved[key];
    if (typeof value === "string" && value.trim()) query.set(key, value.trim());
  }
  return parseVideoHomeParams(query);
}

function filtersActive(params: VideoHomeParams): boolean {
  return Boolean(params.q || params.tag || params.category || params.treeCategory);
}

function feedKindFor(params: VideoHomeParams): V2VideoFeedKind {
  if (filtersActive(params) || params.sort) return "list";
  return params.tab;
}

function feedQuery(params: VideoHomeParams): V2VideoFeedParams {
  const kind = feedKindFor(params);
  return {
    kind,
    q: params.q || undefined,
    tag: params.tag || undefined,
    category: params.category || undefined,
    treeCategory: params.treeCategory || undefined,
    sort: params.sort || undefined,
  };
}

function feedKey(params: VideoHomeParams, userId: number): string {
  return [
    userId,
    feedKindFor(params),
    params.q,
    params.tag,
    params.category,
    params.treeCategory,
    params.sort,
  ].join("\u0000");
}

function feedStateFromResult(key: string, result: V2VideoFeedResult, base: V2VideoListItem[] = []): FeedState {
  const seen = new Set(base.map((item) => item.itemId));
  const merged = [...base];
  for (const item of result.items) {
    if (seen.has(item.itemId)) continue;
    seen.add(item.itemId);
    merged.push(item);
  }
  return {
    key,
    token: result.feedToken,
    cursor: result.nextCursor,
    complete: result.complete,
    items: applyProgressOverrides(merged),
    total: result.total,
    totalBytes: result.totalBytes,
    facets: {
      categories: result.facets.categories ?? [],
      treeCategories: result.facets.treeCategories ?? [],
      tags: result.facets.tags ?? [],
    },
  };
}

function toFeedSnapshot(feed: FeedState): V2FeedSnapshot {
  return {
    key: feed.key,
    token: feed.token,
    cursor: feed.cursor,
    complete: feed.complete,
    items: feed.items,
    total: feed.total,
    totalBytes: feed.totalBytes,
    facets: feed.facets,
  };
}

function isExpiredFeedError(error: unknown): boolean {
  return Boolean(error && typeof error === "object" && (error as { status?: number }).status === 410);
}

async function fetchFeedRange(
  query: V2VideoFeedParams,
  token: string,
  targetCursor: number,
): Promise<FeedState | null> {
  let cursor = 0;
  let feedToken = token;
  let complete = false;
  let items: V2VideoListItem[] = [];
  let total = 0;
  let totalBytes = 0;
  let facets: V2VideoListFacets = EMPTY_FACETS;
  let guard = 0;
  while (cursor < targetCursor && !complete && guard < 12) {
    guard += 1;
    const count = Math.min(PAGE_SIZE, Math.max(1, targetCursor - cursor));
    const result = await client.v2.videoFeed({ ...query, feedToken, cursor, count });
    const seen = new Set(items.map((item) => item.itemId));
    for (const item of result.items) {
      if (!seen.has(item.itemId)) items.push(item);
    }
    total = result.total;
    totalBytes = result.totalBytes;
    facets = {
      categories: result.facets.categories ?? [],
      treeCategories: result.facets.treeCategories ?? [],
      tags: result.facets.tags ?? [],
    };
    feedToken = result.feedToken;
    complete = result.complete;
    if (result.nextCursor <= cursor) break;
    cursor = result.nextCursor;
  }
  return {
    key: "",
    token: feedToken,
    cursor,
    complete,
    items: applyProgressOverrides(items),
    total,
    totalBytes,
    facets,
  };
}

function VideoSkeletonGrid() {
  return (
    <div className="v2-vhome-grid" aria-hidden="true">
      {Array.from({ length: 12 }, (_, index) => (
        <div className="v2-vhome-card-wrap" key={index}>
          <div className="v2-vhome-card v2-vhome-card--skeleton">
            <div className="v2-vhome-cover" />
            <div className="v2-vhome-body">
              <span className="v2-skeleton-line" />
              <span className="v2-skeleton-line v2-skeleton-line--short" />
            </div>
          </div>
        </div>
      ))}
    </div>
  );
}

export default function V2VideoHomePage() {
  const userId = useOptionalAuth()?.userId ?? 0;
  return <VideoHome key={userId} userId={userId} />;
}

function VideoHome({ userId }: { userId: number }) {
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const params = useMemo(() => parseVideoHomeParams(searchParams), [searchParams]);
  const paramsKey = `${params.q}\u0000${params.tag}\u0000${params.sort}\u0000${params.category}\u0000${params.treeCategory}\u0000${params.tab}`;
  const assistUserId = userId > 0 ? userId : null;
  const queryKey = feedKey(params, userId);
  const recommendSurface = feedKindFor(params) === "recommend";
  const feedback = useRecommendFeedback(userId > 0 ? userId : null);

  usePageTitle(params.q ? `搜索「${params.q}」· 全部视频` : "全部视频");

  const [feed, setFeed] = useState<FeedState | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [revision, setRevision] = useState(0);
  const [searchInput, setSearchInput] = useState(params.q);
  const metaMap = useVideoMetaProbe(feed?.items);
  const [coverErrors, setCoverErrors] = useState<Record<string, boolean>>({});
  const [previewEnabled, setPreviewEnabled] = useState(false);
  const [hoveredItemId, setHoveredItemId] = useState<string | null>(null);
  const rawItems = feed?.items ?? [];
  const items = recommendSurface && feedback.enabled
    ? rawItems.filter((item) => !feedback.hiddenIds.has(item.workId))
    : rawItems;
  const hiddenFeedCount = rawItems.length - items.length;
  const watch = useWatchAccount();
  type HomeToast = { id: number; text: string; actionLabel?: string; action?: () => void };
  const [toast, setToast] = useState<HomeToast | null>(null);
  const toastSeqRef = useRef(0);

  const requestSeqRef = useRef(0);
  const autoFillRef = useRef<{ key: string; attempts: number }>({ key: "", attempts: 0 });
  const paramsRef = useRef(params);
  paramsRef.current = params;
  const feedRef = useRef<FeedState | null>(null);
  const setFeedState = useCallback((next: FeedState | null) => {
    feedRef.current = next;
    setFeed(next);
  }, []);
  const leavingRef = useRef(false);
  const scrollRestoredMarkerRef = useRef("");
  const restoredMarkersRef = useRef<Set<string>>(new Set());
  const pendingTopRef = useRef(false);
  const prevParamsKeyRef = useRef(paramsKey);
  const openedFocusRef = useRef<string | null>(null);
  const loadingMoreRef = useRef(false);
  const refreshAfterAppendRef = useRef(false);
  const refreshCurrentRef = useRef<() => void>(() => {});
  const loadMoreRef = useRef<() => void>(() => {});
  const sentinelRef = useRef<HTMLDivElement>(null);
  const hoverTimerRef = useRef<number | null>(null);
  const narrowHome = useMediaQuery("(max-width: 960px)");
  const compactSortLabels = useMediaQuery("(max-width: 560px)");
  const [moreOpen, setMoreOpen] = useState(false);
  const moreLinksRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    setSearchInput(params.q);
  }, [params.q]);

  useEffect(() => {
    if (prevParamsKeyRef.current === paramsKey) return;
    prevParamsKeyRef.current = paramsKey;
    pendingTopRef.current = true;
  }, [paramsKey]);

  useEffect(() => {
    let cancelled = false;
    void loadPreviewEnabled().then((enabled) => {
      if (!cancelled) setPreviewEnabled(enabled);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const applyResponse = useCallback(
    (seq: number, key: string, result: V2VideoFeedResult, base: V2VideoListItem[] = []) => {
      if (seq !== requestSeqRef.current) return;
      setFeedState(feedStateFromResult(key, result, base));
      setLoading(false);
      setLoadingMore(false);
      loadingMoreRef.current = false;
    },
    [setFeedState],
  );

  // Refresh the already loaded prefix in the background so resume badges
  // reflect progress saved by the player, without changing batch boundaries.
  const refreshCurrent = useCallback(async () => {
    const current = feedRef.current;
    if (!current) return;
    const currentParams = paramsRef.current;
    const key = feedKey(currentParams, userId);
    if (current.key !== key) return;
    const query = feedQuery(currentParams);
    const seq = ++requestSeqRef.current;
    try {
      let refreshed: FeedState | null = null;
      if (current.token) {
        try {
          refreshed = await fetchFeedRange(query, current.token, current.cursor);
        } catch (err) {
          if (!isExpiredFeedError(err)) throw err;
          refreshed = null;
        }
      }
      if (seq !== requestSeqRef.current) return;
      if (refreshed) {
        refreshed.key = key;
        setFeedState(refreshed);
        setLoading(false);
        setError(null);
        return;
      }
      const fresh = await client.v2.videoFeed({ ...query, count: PAGE_SIZE });
      if (seq !== requestSeqRef.current) return;
      setFeedState(feedStateFromResult(key, fresh));
      setLoading(false);
      setError(null);
    } catch (err) {
      if (seq !== requestSeqRef.current) return;
      // Keep the visible items on a background refresh failure; only surface an
      // error when the grid has nothing to show.
      if (!feedRef.current) setError(err);
      setLoading(false);
    }
  }, [setFeedState]);
  refreshCurrentRef.current = () => {
    void refreshCurrent();
  };

  // Primary feed load for the current query. Restores the exact saved feed for
  // this history entry first (return positioning), then refreshes progress.
  useEffect(() => {
    refreshAfterAppendRef.current = false;
    const key = queryKey;
    const currentParams = paramsRef.current;
    const query = feedQuery(currentParams);
    const marker = `${location.key}:${location.search}:${key}`;
    setError(null);
    setLoadingMore(false);
    loadingMoreRef.current = false;
    if (!restoredMarkersRef.current.has(marker)) {
      restoredMarkersRef.current.add(marker);
      const snapshot = findV2Snapshot(location.key, "/", location.search);
      if (snapshot?.feed && snapshot.feed.key === key && snapshot.feed.items.length > 0) {
        const restored: FeedState = {
          ...snapshot.feed,
          items: applyProgressOverrides(snapshot.feed.items),
          facets: {
            categories: snapshot.feed.facets.categories ?? [],
            treeCategories: snapshot.feed.facets.treeCategories ?? [],
            tags: snapshot.feed.facets.tags ?? [],
          },
        };
        setFeedState(restored);
        setLoading(false);
        void refreshCurrent();
        return;
      }
    }
    const current = feedRef.current;
    if (current && current.key === key) {
      setLoading(false);
      void refreshCurrent();
      return;
    }
    const seq = ++requestSeqRef.current;
    setLoading(true);
    client.v2.videoFeed({ ...query, count: PAGE_SIZE }).then(
      (result) => applyResponse(seq, key, result),
      (err) => {
        if (seq !== requestSeqRef.current) return;
        setError(err);
        setLoading(false);
      },
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [paramsKey, revision, location.key, location.search]);

  const loadMore = useCallback(async () => {
    const current = feedRef.current;
    if (!current || current.complete || !current.token || loadingMoreRef.current) return;
    const currentParams = paramsRef.current;
    if (current.key !== feedKey(currentParams, userId)) return;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    const seq = ++requestSeqRef.current;
    try {
      const result = await client.v2.videoFeed({
        ...feedQuery(currentParams),
        feedToken: current.token,
        cursor: current.cursor,
        count: PAGE_SIZE,
      });
      if (seq !== requestSeqRef.current) return;
      const base = feedRef.current?.items ?? current.items;
      setFeedState(feedStateFromResult(current.key, result, base));
    } catch (err) {
      if (seq !== requestSeqRef.current) return;
      refreshAfterAppendRef.current = false;
      if (isExpiredFeedError(err)) {
        setLoading(true);
        try {
          const fresh = await client.v2.videoFeed({ ...feedQuery(currentParams), count: PAGE_SIZE });
          applyResponse(seq, current.key, fresh);
          return;
        } catch (freshErr) {
          if (seq !== requestSeqRef.current) return;
          setLoading(false);
          setError(freshErr);
        }
      } else {
        setError(err);
      }
    } finally {
      if (seq === requestSeqRef.current) {
        loadingMoreRef.current = false;
        setLoadingMore(false);
        if (refreshAfterAppendRef.current && !leavingRef.current) {
          refreshAfterAppendRef.current = false;
          refreshCurrentRef.current();
        }
      }
    }
  }, [applyResponse, setFeedState]);
  loadMoreRef.current = () => {
    void loadMore();
  };

  // Local dismissals can remove cards from the first page. Pull a bounded
  // number of next pages so the recommendation grid refills instead of leaving
  // holes; once the feed is complete or still short, the compact state below
  // explains what is hidden.
  useEffect(() => {
    if (!recommendSurface || !feedback.enabled || !feed || feed.complete || !feed.token) return;
    if (loading || loadingMore || error || hiddenFeedCount <= 0 || items.length >= PAGE_SIZE) return;
    const key = `${feed.key}:${feed.token}`;
    if (autoFillRef.current.key !== key) autoFillRef.current = { key, attempts: 0 };
    if (autoFillRef.current.attempts >= 4) return;
    autoFillRef.current.attempts += 1;
    void loadMore();
  }, [recommendSurface, feedback.enabled, feed, hiddenFeedCount, items.length, loading, loadingMore, error, loadMore]);

  // Infinite scroll: load the next cursor batch before the sentinel reaches
  // the viewport. Browsers without IntersectionObserver keep the button.
  useEffect(() => {
    const sentinel = sentinelRef.current;
    if (!sentinel || typeof IntersectionObserver === "undefined") return;
    if (!feed || feed.complete || !feed.token) return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) loadMoreRef.current();
      },
      { rootMargin: "600px 0px" },
    );
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, [feed]);

  // Refresh resume badges when playback progress/user data changes.
  useEffect(() => {
    const refresh = () => {
      if (!feedRef.current) return;
      // Focus during a tap must not invalidate the in-flight cursor request.
      if (loadingMoreRef.current) refreshAfterAppendRef.current = true;
      else refreshCurrentRef.current();
    };
    const onVisibility = () => {
      if (document.visibilityState === "visible") refresh();
    };
    window.addEventListener(USER_DATA_CHANGED_EVENT, refresh);
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      requestSeqRef.current++;
      window.removeEventListener(USER_DATA_CHANGED_EVENT, refresh);
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, []);

  const updateParams = useCallback(
    (patch: Partial<VideoHomeParams>, options: { replace?: boolean } = {}) => {
      const next: VideoHomeParams = { ...paramsRef.current, ...patch };
      setSearchParams(serializeVideoHomeParams(next), { replace: options.replace });
    },
    [setSearchParams],
  );

  const currentSearchConditions = useMemo(() => homeConditionMap(params), [params]);
  const assistVisibleItems = useMemo(() => feed?.items ?? [], [feed]);
  const applyAssistQuery = useCallback((query: string) => {
    setSearchInput(query);
    updateParams({ q: query });
  }, [updateParams]);
  const restoreAssistConditions = useCallback((saved: SearchConditionMap) => {
    const restored = applyHomeConditions(saved);
    setSearchInput(restored.q);
    updateParams(restored);
  }, [updateParams]);
  const resetAssistConditions = useCallback(() => {
    setSearchInput("");
    updateParams({ q: "", tag: "", category: "", treeCategory: "", sort: "", tab: "recommend" });
  }, [updateParams]);
  const assist = useSearchAssist({
    userId: assistUserId,
    scope: "video-home",
    inputValue: searchInput,
    currentConditions: currentSearchConditions,
    visibleItems: assistVisibleItems,
    onApplyQuery: applyAssistQuery,
    onRestoreConditions: restoreAssistConditions,
    onResetConditions: resetAssistConditions,
  });

  // Keep a scroll + feed snapshot for the current history entry so returning
  // from a video restores the same loaded items, scroll offset and focus.
  useEffect(() => {
    leavingRef.current = false;
    let frame = 0;
    const onScroll = () => {
      if (frame) return;
      frame = window.requestAnimationFrame(() => {
        frame = 0;
        if (leavingRef.current) return;
        const marker = `${location.key}:${location.search}`;
        const existing = findV2Snapshot(location.key, "/", location.search);
        if (existing && scrollRestoredMarkerRef.current !== marker) return;
        const currentFeed = feedRef.current;
        saveV2Snapshot({
          key: location.key,
          path: "/",
          search: location.search,
          scrollY: window.scrollY,
          focusId: existing?.focusId ?? openedFocusRef.current ?? null,
          feed: currentFeed ? toFeedSnapshot(currentFeed) : existing?.feed ?? null,
        });
      });
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      if (frame) window.cancelAnimationFrame(frame);
      window.removeEventListener("scroll", onScroll);
    };
  }, [location.key, location.search]);

  useEffect(() => {
    if (!feed || loading) return;
    const marker = `${location.key}:${location.search}`;
    if (scrollRestoredMarkerRef.current === marker) return;
    scrollRestoredMarkerRef.current = marker;
    const snapshot = findV2Snapshot(location.key, "/", location.search);
    if (snapshot) {
      pendingTopRef.current = false;
      scheduleScrollRestore(snapshot.scrollY, snapshot.focusId, "videos-heading");
      return;
    }
    if (pendingTopRef.current) {
      pendingTopRef.current = false;
      scheduleScrollRestore(0, "videos-heading", "v2-main");
    }
  }, [feed, loading, location.key, location.search]);

  const submitSearch = (event: FormEvent) => {
    event.preventDefault();
    const query = searchInput.trim().slice(0, 200);
    assist.recordSearch(query);
    setSearchInput(query);
    updateParams({ q: query });
    assist.close();
  };

  const clearSearch = () => {
    setSearchInput("");
    updateParams({ q: "" });
    assist.close();
  };

  const resetFilters = () => {
    clearConditionMemory(assistUserId, "video-home");
    assist.close();
    setSearchInput("");
    updateParams({ q: "", tag: "", category: "", treeCategory: "" });
  };

  const switchTab = (tab: HomeTab) => {
    const clearingFilters = Boolean(params.q || params.tag || params.category || params.treeCategory);
    setSearchInput("");
    updateParams({
      tab,
      q: "",
      tag: "",
      category: "",
      treeCategory: "",
      ...(clearingFilters ? { sort: "" } : {}),
    });
  };

  const refreshRecommend = () => {
    // Explicit refresh re-ranks new feedback; history restoration keeps its token.
    setFeedState(null);
    setRevision((value) => value + 1);
  };

  const handleOpen = (item: V2VideoListItem) => {
    leavingRef.current = true;
    openedFocusRef.current = `video-card-${item.itemId}`;
    saveV2Snapshot({
      key: location.key,
      path: "/",
      search: location.search,
      scrollY: window.scrollY,
      focusId: `video-card-${item.itemId}`,
      feed: feedRef.current ? toFeedSnapshot(feedRef.current) : null,
    });
  };

  const handleCoverError = useCallback((itemId: string) => {
    setCoverErrors((previous) => (previous[itemId] ? previous : { ...previous, [itemId]: true }));
  }, []);

  const clearHoverTimer = () => {
    if (hoverTimerRef.current !== null) {
      window.clearTimeout(hoverTimerRef.current);
      hoverTimerRef.current = null;
    }
  };

  const handlePreviewStart = useCallback(
    (item: V2VideoListItem) => {
      if (!previewEnabled || !canHoverPreview()) return;
      clearHoverTimer();
      hoverTimerRef.current = window.setTimeout(() => {
        hoverTimerRef.current = null;
        setHoveredItemId(item.itemId);
      }, HOVER_PREVIEW_DELAY_MS);
    },
    [previewEnabled],
  );

  const handlePreviewEnd = useCallback(() => {
    clearHoverTimer();
    setHoveredItemId(null);
  }, []);

  const showToast = useCallback((text: string, actionLabel?: string, action?: () => void) => {
    toastSeqRef.current += 1;
    setToast({ id: toastSeqRef.current, text, actionLabel, action });
  }, []);

  useEffect(() => {
    if (!toast) return;
    const timer = window.setTimeout(() => {
      setToast((current) => (current && current.id === toast.id ? null : current));
    }, 5200);
    return () => window.clearTimeout(timer);
  }, [toast]);

  const handleDismiss = useCallback((item: V2VideoListItem) => {
    feedback.hide(item.workId);
    handlePreviewEnd();
    showToast(`已隐藏此推荐：${item.workTitle}`, "撤销", () => {
      feedback.restore(item.workId);
      showToast(`已恢复推荐：${item.workTitle}`);
    });
    window.requestAnimationFrame(() => {
      document.getElementById("video-home-watch-undo")?.focus({ preventScroll: true });
    });
  }, [feedback, handlePreviewEnd, showToast]);

  useEffect(() => {
    setToast(null);
  }, [watch.userId]);

  const handleToggleWatchLater = useCallback((item: V2VideoListItem) => {
    const result = watch.toggleWatchLater({ workId: item.workId, itemId: item.itemId });
    if (!result) {
      showToast("当前账号未就绪，稍后观看未保存到本设备");
      return;
    }
    showToast(result.added
      ? `已加入稍后观看：${item.workTitle}（仅保存在本设备当前账号）`
      : `已移出稍后观看：${item.workTitle}`);
  }, [showToast, watch]);

  const handleToggleQueue = useCallback((item: V2VideoListItem) => {
    const result = watch.toggleQueue({ workId: item.workId, itemId: item.itemId });
    if (!result) {
      showToast("当前账号未就绪，播放队列未保存到本设备");
      return;
    }
    showToast(result.added
      ? `已加入播放队列：${item.workTitle}（仅保存在本设备当前账号）`
      : `已移出播放队列：${item.workTitle}`);
  }, [showToast, watch]);

  useEffect(() => () => clearHoverTimer(), []);

  useEffect(() => {
    if (!moreOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      if (moreLinksRef.current?.contains(event.target as Node)) return;
      setMoreOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setMoreOpen(false);
      document.getElementById("home-more-links-btn")?.focus({ preventScroll: true });
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [moreOpen]);

  useEffect(() => {
    if (!narrowHome) setMoreOpen(false);
  }, [narrowHome]);

  const combined = new URLSearchParams({ mediaType: "video" });
  if (searchInput.trim()) combined.set("q", searchInput.trim());
  if (params.tag) combined.set("tag", params.tag);
  if (params.category) combined.set("category", params.category);
  if (params.treeCategory) combined.set("treeCategory", params.treeCategory);
  if (params.sort) combined.set("sort", params.sort);
  else if (!combined.has("q")) combined.set("sort", params.tab === "latest" ? "latest" : "recommend");
  const hasFilters = filtersActive(params);
  const kind = feedKindFor(params);
  const facets = feed?.facets ?? EMPTY_FACETS;
  const categories = facets.categories ?? [];
  const treeCategories = facets.treeCategories ?? [];
  const tags = (facets.tags ?? []).slice(0, 18);
  const showSkeleton = loading && !feed;
  const showGrid = !error && items.length > 0;
  const replacingFeed = loading || feed?.key !== queryKey;
  const showAllHidden = !loading && !error && feed !== null && rawItems.length > 0 && items.length === 0 && recommendSurface && feedback.enabled && hiddenFeedCount > 0;
  const showEmpty = !loading && !error && feed !== null && items.length === 0 && !showAllHidden;
  const showRefreshRound = !hasFilters && !params.sort && params.tab === "recommend";

  return (
    <div className="v2-vhome" id="v2-video-home">
      <header className="v2-vhome-head">
        <div className="v2-vhome-head__copy">
          <div className="v2-eyebrow">LOCAL VIDEO LIBRARY</div>
          <h1 id="videos-heading" tabIndex={-1}>
            全部视频
          </h1>
          <p className="v2-vhome-summary" aria-live="polite" data-testid="video-home-summary">
            {feed
              ? `${hasFilters ? "筛选后 " : "共 "}${feed.total} 条视频 · ${formatBytes(feed.totalBytes)}${
                  loading || loadingMore ? " · 更新中…" : ""
                }`
              : loading
                ? "正在读取视频列表…"
                : ""}
          </p>
        </div>
        <div className="v2-vhome-head__actions">
          <Link
            to="/shorts"
            className="v2-vhome-shorts-entry"
            id="home-shorts-entry"
            data-entry="shorts"
            aria-label="刷短视频，进入沉浸式播放"
          >
            <ShortVideoIcon size={16} />
            <span>刷短视频</span>
          </Link>
          <nav className="v2-vhome-links" aria-label="次入口">
          {(() => {
            const renderLink = (entry: (typeof SECONDARY_LINKS)[number]) => {
              const Icon = entry.icon;
              return (
                <Link key={entry.key} to={entry.to} className="v2-vhome-link" data-entry={entry.key}>
                  <Icon size={14} aria-hidden="true" />
                  <span>{entry.label}</span>
                </Link>
              );
            };
            if (!narrowHome) return DESKTOP_LINKS.map(renderLink);
            return (
              <>
                {MOBILE_PRIMARY_LINKS.map(renderLink)}
                <div className="v2-vhome-links-more" ref={moreLinksRef}>
                  <button
                    type="button"
                    id="home-more-links-btn"
                    className="v2-vhome-link v2-vhome-links-more-btn"
                    aria-haspopup="menu"
                    aria-expanded={moreOpen}
                    aria-controls="home-more-links-menu"
                    onClick={() => setMoreOpen((value) => !value)}
                  >
                    <span>更多</span>
                    <ChevronDown size={13} aria-hidden="true" />
                  </button>
                  {moreOpen && (
                    <div
                      className="v2-vhome-more-menu"
                      id="home-more-links-menu"
                      role="menu"
                      aria-label="更多入口"
                    >
                      {MOBILE_MORE_LINKS.map((entry) => {
                        const Icon = entry.icon;
                        return (
                          <Link
                            key={entry.key}
                            to={entry.to}
                            role="menuitem"
                            className="v2-vhome-more-menu__item"
                            data-entry={entry.key}
                            onClick={() => setMoreOpen(false)}
                          >
                            <Icon size={14} aria-hidden="true" />
                            <span>{entry.label}</span>
                          </Link>
                        );
                      })}
                    </div>
                  )}
                </div>
              </>
            );
          })()}
          </nav>
        </div>
      </header>

      <div className="v2-vhome-tabs" role="tablist" aria-label="首页视频推荐">
        <button
          type="button"
          role="tab"
          id="video-home-tab-recommend"
          aria-selected={!hasFilters && !params.sort && params.tab === "recommend"}
          className={`v2-vhome-tab${!hasFilters && !params.sort && params.tab === "recommend" ? " is-active" : ""}`}
          onClick={() => switchTab("recommend")}
        >
          <Shuffle size={14} aria-hidden="true" /> 为你推荐
        </button>
        <button
          type="button"
          role="tab"
          id="video-home-tab-latest"
          aria-selected={!hasFilters && !params.sort && params.tab === "latest"}
          className={`v2-vhome-tab${!hasFilters && !params.sort && params.tab === "latest" ? " is-active" : ""}`}
          onClick={() => switchTab("latest")}
        >
          <Clock size={14} aria-hidden="true" /> 最新视频
        </button>
        {hasFilters && (
          <span className="v2-vhome-tabs__note" data-testid="video-home-filtered">
            {kind === "list" ? "搜索结果" : "筛选结果"}
          </span>
        )}
        {showRefreshRound && (
          <button
            type="button"
            id="video-home-refresh"
            className="v2-vhome-tabs__refresh"
            onClick={refreshRecommend}
            disabled={loading}
          >
            <RefreshCw size={14} aria-hidden="true" /> 换一批
          </button>
        )}
      </div>

      {recommendSurface && feedback.enabled && (
        <RecommendFeedbackBar feedback={feedback} idPrefix="home" inlineUndo={false} />
      )}

      <form className="v2-vhome-controls" role="search" onSubmit={submitSearch} ref={assist.rootRef}>
        <div className="v2-vhome-search">
          <Search size={16} aria-hidden="true" />
          <input
            id="video-home-search"
            type="search"
            value={searchInput}
            onChange={(event) => {
              setSearchInput(event.target.value);
              assist.noteInputChange();
            }}
            onFocus={assist.openPanel}
            onKeyDown={assist.onKeyDown}
            placeholder="搜索标题、文件名、目录、作者…"
            aria-label="搜索视频"
            autoComplete="off"
            spellCheck={false}
            enterKeyHint="search"
            inputMode="search"
            aria-autocomplete="list"
            aria-expanded={assist.open}
            aria-controls="video-home-search-assist-panel"
          />
          {searchInput && (
            <button type="button" className="v2-vhome-search__clear" aria-label="清空搜索" onClick={clearSearch}>
              <X size={14} aria-hidden="true" />
            </button>
          )}
          <SearchAssistPanel assist={assist} idPrefix="video-home-search-assist" />
          <Link className="v2-text-btn v2-combined-link" to={`/library?${combined}`} aria-label="在作品库组合筛选视频">组合筛选</Link>
          <button type="submit" className="v2-button v2-button--primary v2-button--sm">
            搜索
          </button>
        </div>
        <label className="v2-vhome-select">
          <span>排序</span>
          <select
            id="video-home-sort"
            aria-label="排序方式"
            value={params.sort}
            onChange={(event) => updateParams({ sort: event.target.value as V2VideoListSort | "" })}
          >
            {VIDEO_SORTS.map((entry) => (
              <option key={entry.value || "default"} value={entry.value}>
                {!entry.value && params.q ? "相关度" : compactSortLabels ? entry.shortLabel : entry.label}
              </option>
            ))}
          </select>
        </label>
        <label className="v2-vhome-select">
          <span>类别</span>
          <select
            id="video-home-category"
            aria-label="类别筛选"
            value={params.category}
            onChange={(event) => updateParams({ category: event.target.value })}
          >
            <option value="">全部类别</option>
            {categories.map((entry) => (
              <option key={entry.value} value={entry.value}>
                {categoryLabel(entry.value)}（{entry.count}）
              </option>
            ))}
            {params.category && !categories.some((entry) => entry.value === params.category) && (
              <option value={params.category}>{categoryLabel(params.category)}</option>
            )}
          </select>
        </label>
        {treeCategories.length > 0 && (
          <label className="v2-vhome-select">
            <span>大类</span>
            <select
              id="video-home-tree-category"
              aria-label="大类筛选"
              value={params.treeCategory}
              onChange={(event) => updateParams({ treeCategory: event.target.value })}
            >
              <option value="">全部大类</option>
              {treeCategories.map((entry) => (
                <option key={entry.value} value={entry.value}>
                  {entry.label ?? entry.value}（{entry.count}）
                </option>
              ))}
              {params.treeCategory && !treeCategories.some((entry) => entry.value === params.treeCategory) && (
                <option value={params.treeCategory}>{params.treeCategory}</option>
              )}
            </select>
          </label>
        )}
        {hasFilters && (
          <button type="button" className="v2-text-btn v2-vhome-reset" onClick={resetFilters}>
            <RotateCcw size={14} aria-hidden="true" /> 清除筛选
          </button>
        )}
      </form>

      {tags.length > 0 && (
        <div className="v2-vhome-tags" id="video-home-tags" aria-label="标签筛选">
          {tags.map((entry) => {
            const active = params.tag === entry.value;
            return (
              <button
                key={entry.value}
                type="button"
                className={`v2-vhome-tag${active ? " is-active" : ""}`}
                aria-pressed={active}
                data-tag={entry.value}
                onClick={() => updateParams({ tag: active ? "" : entry.value })}
              >
                <span>{categoryLabel(entry.value)}</span>
                <em>{entry.count}</em>
              </button>
            );
          })}
        </div>
      )}

      {error ? (
        <div className="v2-vhome-error" role="alert" id="home-error">
          <span>读取视频列表失败：{errorMessage(error)}</span>
          <button
            type="button"
            className="v2-button v2-button--outline v2-button--sm"
            onClick={() => setRevision((value) => value + 1)}
          >
            <RotateCcw size={14} aria-hidden="true" /> 重试
          </button>
        </div>
      ) : null}

      {showSkeleton ? <VideoSkeletonGrid /> : null}

      {showAllHidden ? (
        <div className="v2-empty v2-vhome-empty v2-feedback-empty" id="home-feedback-empty">
          <div className="v2-empty__icon">
            <VideoOff size={22} aria-hidden="true" />
          </div>
          <h2>推荐已按本浏览器偏好隐藏</h2>
          <p>已隐藏 {hiddenFeedCount} 条推荐；搜索、最新视频和作品库不受影响。</p>
          <div className="v2-empty__actions">
            <button type="button" className="v2-button v2-button--primary v2-button--sm" onClick={feedback.restoreAll}>
              <RotateCcw size={14} aria-hidden="true" /> 全部恢复
            </button>
          </div>
        </div>
      ) : null}

      {showEmpty && feed ? (
        <div className="v2-empty v2-vhome-empty" id="home-empty">
          <div className="v2-empty__icon">
            <VideoOff size={22} aria-hidden="true" />
          </div>
          <h2>{hasFilters ? "没有匹配的视频" : "暂无可见本地视频"}</h2>
          <p>
            {hasFilters
              ? "当前搜索或筛选条件下没有可见视频文件，可以清除筛选后查看全部视频。"
              : "本地库暂时没有准入的视频文件；可前往作品库查看图片、漫画或合集。"}
          </p>
          <div className="v2-empty__actions">
            {hasFilters ? (
              <button type="button" className="v2-button v2-button--primary v2-button--sm" onClick={resetFilters}>
                <RotateCcw size={14} aria-hidden="true" /> 清除筛选
              </button>
            ) : (
              <Link to="/library" className="v2-button v2-button--primary v2-button--sm">
                打开作品库
              </Link>
            )}
          </div>
        </div>
      ) : null}

      {showGrid && feed ? (
        <>
          <div
            className={`v2-vhome-grid${replacingFeed ? " is-loading" : ""}`}
            id="video-home-grid"
            inert={replacingFeed}
            aria-busy={replacingFeed || loadingMore}
            data-total={feed.total}
            data-loaded={items.length}
            data-kind={feed.key.split("\u0000")[0]}
          >
            {items.map((item, index) => (
              <VideoCard
                key={item.itemId}
                item={item}
                query={params.q}
                index={index}
                meta={effectiveMeta(item, metaMap)}
                coverFailed={Boolean(coverErrors[item.itemId])}
                previewEnabled={previewEnabled}
                previewing={hoveredItemId === item.itemId}
                queued={inQueue(watch.snapshot.queue, { workId: item.workId, itemId: item.itemId })}
                watchLater={inWatchLater(watch.snapshot.watchLater, { workId: item.workId, itemId: item.itemId })}
                onCoverError={handleCoverError}
                onOpen={handleOpen}
                onPreviewStart={handlePreviewStart}
                onPreviewEnd={handlePreviewEnd}
                onToggleQueue={handleToggleQueue}
                onToggleWatchLater={handleToggleWatchLater}
                onDismiss={recommendSurface && feedback.enabled ? handleDismiss : undefined}
              />
            ))}
          </div>
          <div ref={sentinelRef} id="video-home-sentinel" className="v2-vhome-sentinel" aria-hidden="true" />
          {!feed.complete && feed.token ? (
            <div className="v2-vhome-more">
              <button
                type="button"
                id="video-home-load-more"
                className="v2-button v2-button--outline v2-button--sm"
                disabled={loadingMore}
                onClick={() => loadMoreRef.current()}
              >
                {loadingMore ? "正在加载…" : "加载更多"}
              </button>
              <span className="v2-vhome-pageinfo">
                {hiddenFeedCount > 0
                  ? `已显示 ${items.length} 条 / 共 ${feed.total} 条 · 已隐藏 ${hiddenFeedCount} 条`
                  : `已加载 ${feed.items.length} / ${feed.total} 条`}
              </span>
            </div>
          ) : (
            <p className="v2-vhome-end" id="video-home-end" data-complete="true">
              {hiddenFeedCount > 0
                ? `已显示 ${items.length} 条视频 · 已隐藏 ${hiddenFeedCount} 条`
                : `已显示全部 ${feed.total} 条视频`}
            </p>
          )}
        </>
      ) : null}

      {toast && (
        <div className="v2-fixed-toast" id="video-home-watch-status" role="status" aria-live="polite" aria-atomic="true">
          <span>{toast.text}</span>
          {toast.action && (
            <button
              type="button"
              id="video-home-watch-undo"
              className="v2-fixed-toast__action"
              onClick={() => {
                const action = toast.action;
                setToast(null);
                action?.();
              }}
            >
              {toast.actionLabel}
            </button>
          )}
        </div>
      )}
    </div>
  );
}
