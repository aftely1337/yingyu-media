import { RelatedMedia } from "./RelatedMedia";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import {
  ArrowLeft,
  ArrowRight,
  ArrowUpRight,
  Bookmark,
  BookmarkCheck,
  BookOpen,
  ExternalLink,
  FolderOpen,
  Globe2,
  Heart,
  ImageOff,
  Info,
  Layers,
  List,
  ListCheck,
  ListPlus,
  Maximize2,
  Play,
  User,
} from "lucide-react";
import { client } from "@/client";
import { ViewportImage } from "./ViewportImage";
import { useIsolatedPreview } from "@/lib/isolatedPreview";
import type { V2Comic, V2ComicProgress, V2ItemSort, V2MediaType, V2VideoWork, V2WorkDetail, V2WorkItem, V2WorkItemsResult } from "@91/client";
import { errorMessage, useAsyncData, usePageTitle } from "./hooks";
import {
  EmptyState,
  MediaBadges,
  MediaIcon,
  PageError,
  PageLoading,
  Pagination,
  WorkRefRow,
} from "./shared";
import {
  categoryLabel,
  collectionLink,
  formatBytes,
  mediaTypeLabel,
  primaryMediaType,
  relationTypeLabel,
  seriesLink,
  subjectLink,
  subjectRoleLabel,
  workLink,
  workMediaSummary,
} from "./format";
import {
  detailTabNeedsItems,
  detailTabQuery,
  isComicWork,
  isMediaDetailTab,
  parseDetailParams,
  workDetailTabs,
  type DetailTab,
} from "./detailState";
import { ITEM_SORTS } from "./urlState";
import { getLastLibrarySearch, scheduleFocusRestore } from "./navigationMemory";
import { ImageViewer } from "./ImageViewer";
import { useImageFavorites } from "./useImageFavorites";
import { ComicReader } from "./ComicReader";
import { ComicOverviewCard, ComicReaderPanel } from "./ComicPanels";
import { VideoOverviewCard, videoLink } from "./VideoPanels";
import { navigationHistory } from "@/lib/navigationHistory";
import { useV2OverlayContext } from "./overlayContext";
import { useVideoWriteVersion } from "./videoWrites";
import { VideoPlayer } from "./VideoPlayer";
import { VideoReactionBar, VideoRecommendationsRail } from "./VideoSocial";
import { formatPlaybackTime, pickInitialEpisode } from "./videoPlayerModel";
import { notifyUserDataChanged, useUserData } from "./userData";
import { useWatchAccount } from "./useWatchStore";
import { inQueue, inWatchLater, type WatchEntry } from "./watchStore";

const ITEM_PAGE_SIZE = 24;
const MEDIA_TYPE_KEYS = new Set<string>(["image", "video", "audio", "document", "archive", "other"]);

export function DetailCover({
  workId,
  title,
  mediaType,
  className,
  decorative = false,
}: {
  workId: string;
  title: string;
  mediaType: string;
  className: string;
  decorative?: boolean;
}) {
  const currentWorkIdRef = useRef(workId);
  currentWorkIdRef.current = workId;
  const imgRef = useRef<HTMLImageElement | null>(null);
  const [cover, setCover] = useState<{ workId: string; state: "loading" | "loaded" | "error" }>({
    workId,
    state: "loading",
  });
  const state = cover.workId === workId ? cover.state : "loading";

  const mark = useCallback((targetWorkId: string, nextState: "loading" | "loaded" | "error") => {
    setCover((current) =>
      current.workId === targetWorkId && current.state === nextState
        ? current
        : { workId: targetWorkId, state: nextState }
    );
  }, []);

  // A cached cover can finish (or fail) before onLoad/onError is attached and
  // before passive effects run. Reset by work id and reconcile synchronously
  // after commit so a fast switch never keeps the previous work's status and
  // an already-complete image never stays stuck at opacity 0.
  useLayoutEffect(() => {
    mark(workId, "loading");
    const image = imgRef.current;
    if (image?.complete) {
      mark(workId, image.naturalWidth > 0 ? "loaded" : "error");
    }
  }, [workId, mark]);

  const markCurrent = (nextState: "loaded" | "error") => {
    if (currentWorkIdRef.current === workId) mark(workId, nextState);
  };

  if (state === "error") {
    return (
      <span className={`${className} v2-detail-cover-fallback v2-detail-cover-fallback--${mediaType || "other"}`} data-cover-state="error" aria-hidden="true">
        {mediaType ? <MediaIcon mediaType={mediaType} size={34} /> : <ImageOff size={34} aria-hidden="true" />}
      </span>
    );
  }
  return (
    <img
      key={workId}
      ref={imgRef}
      className={`${className}${state === "loaded" ? " is-loaded" : ""}`}
      data-cover-state={state}
      src={client.v2.workCoverUrl(workId)}
      alt={decorative ? "" : `${title} 封面`}
      loading="eager"
      fetchPriority="high"
      decoding="async"
      draggable={false}
      onLoad={() => markCurrent("loaded")}
      onError={() => markCurrent("error")}
    />
  );
}

export default function V2WorkDetailPage() {
  const { id = "" } = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();

  const playRequested = searchParams.get("play") === "1";
  const { playerOrigin } = useV2OverlayContext();
  const canReturn = playerOrigin && navigationHistory.backDelta(location.key, playerOrigin.key) === -1;
  const fromDetail = Boolean(canReturn && location.state?.v2PlayerFromDetail);
  const detailQuery = useAsyncData(() => client.v2.work(id), [id], Boolean(id));
  const detail = detailQuery.data?.workId === id ? detailQuery.data : null;
  usePageTitle(playRequested ? "视频播放" : detail ? detail.title : "作品详情");

  const comicEnabled = Boolean(id) && (detail ? isComicWork(detail) : false);
  const comicQuery = useAsyncData(
    () => client.v2.comic(id),
    [id, detail ? "detail-ready" : "detail-pending"],
    comicEnabled,
  );
  const progressQuery = useAsyncData(
    () => client.v2.comicProgress(id),
    [id, detail ? "detail-ready" : "detail-pending"],
    comicEnabled,
  );
  const comic = comicQuery.data;
  const comicProgress = progressQuery.data;
  const progressReloadRef = useRef(progressQuery.reload);
  progressReloadRef.current = progressQuery.reload;

  const hasVideoItems = Boolean(detail?.mediaTypes.some((entry) => entry.mediaType === "video" && entry.itemCount > 0));
  const videoEnabled = Boolean(id) && (detail ? hasVideoItems : false);
  const { recordHistory, videoWrites } = useUserData();
  const writeVersion = useVideoWriteVersion(videoWrites);
  const videoQuery = useAsyncData(
    () => client.v2.videoWork(id),
    [id, detail ? "detail-ready" : "detail-pending"],
    videoEnabled,
  );
  const [overviewOrigin, setOverviewOrigin] = useState<{
    key: string;
    video: V2VideoWork;
    targetId: string;
    top: number;
    scrollTop: number;
  } | null>(null);
  // Keep the list mounted while the post-playback progress refresh is in flight.
  const loadedVideo = videoQuery.data ?? (videoQuery.loading && overviewOrigin?.video.workId === id ? overviewOrigin.video : null);
  const video = useMemo(() => loadedVideo && videoWrites ? videoWrites.merge(loadedVideo) : loadedVideo,
    [loadedVideo, videoWrites, writeVersion]);
  const videoReloadRef = useRef(videoQuery.reload);
  videoReloadRef.current = videoQuery.reload;

  const detailTabs = useMemo(() => (detail ? workDetailTabs(detail) : []), [detail]);
  const params = useMemo(() => parseDetailParams(searchParams, detail), [searchParams, detail]);
  const { tab, page, sort } = params;

  useLayoutEffect(() => {
    window.scrollTo({ top: 0, left: 0, behavior: "auto" });
  }, [id]);

  const itemsEnabled = Boolean(id) && Boolean(detail) && detailTabNeedsItems(tab);
  const itemsQuery = useAsyncData(
    () =>
      client.v2.workItems(id, {
        page,
        pageSize: ITEM_PAGE_SIZE,
        ...(tab && MEDIA_TYPE_KEYS.has(tab) ? { mediaType: tab as V2MediaType } : {}),
        sort,
      }),
    [id, tab, page, sort, detail ? "detail-ready" : "detail-pending"],
    itemsEnabled,
  );
  const itemsData = itemsQuery.data;
  const items = itemsData?.items ?? [];

  const watch = useWatchAccount();
  const [watchNotice, setWatchNotice] = useState("");
  const favoriteQuery = useAsyncData(() => client.v2.workFavorite(id), [id], Boolean(id));
  const [favoriteOverride, setFavoriteOverride] = useState<{ workId: string; favorited: boolean } | null>(null);
  const [favoritePending, setFavoritePending] = useState(false);
  const [favoriteError, setFavoriteError] = useState<string | null>(null);
  const favoriteOpRef = useRef(0);
  const workFavorited = favoriteOverride && favoriteOverride.workId === id
    ? favoriteOverride.favorited
    : Boolean(favoriteQuery.data?.favorited);
  const favoriteBusy = favoritePending || (favoriteQuery.loading && !favoriteQuery.data && !favoriteOverride);

  useEffect(() => {
    favoriteOpRef.current += 1;
    setFavoriteOverride(null);
    setFavoritePending(false);
    setFavoriteError(null);
  }, [id]);

  useEffect(() => {
    setWatchNotice("");
  }, [id, watch.userId]);

  const toggleWorkFavorite = async () => {
    if (favoriteBusy) return;
    const next = !workFavorited;
    const workId = id;
    const op = ++favoriteOpRef.current;
    setFavoritePending(true);
    setFavoriteError(null);
    setFavoriteOverride({ workId, favorited: next });
    try {
      if (next) await client.v2.setWorkFavorite(workId);
      else await client.v2.deleteWorkFavorite(workId);
      notifyUserDataChanged();
      if (favoriteOpRef.current === op) setFavoriteError(null);
    } catch (error) {
      if (favoriteOpRef.current === op) {
        setFavoriteOverride({ workId, favorited: !next });
        setFavoriteError(errorMessage(error));
      }
    } finally {
      if (favoriteOpRef.current === op) setFavoritePending(false);
    }
  };

  const viewRecordedRef = useRef("");
  useEffect(() => {
    if (playRequested || !detail || detail.workId !== id) return;
    const key = `${id}:view`;
    if (viewRecordedRef.current === key) return;
    viewRecordedRef.current = key;
    void recordHistory({ workId: id, kind: "view" });
  }, [detail, id, recordHistory, playRequested]);

  const [viewerState, setViewerState] = useState<{ item: V2WorkItem; originId: string } | null>(null);
  const hasImageItems = Boolean(detail?.mediaTypes.some((entry) => entry.mediaType === "image" && entry.itemCount > 0));
  const imageFavorites = useImageFavorites(hasImageItems);
  const imageDeepLinkRef = useRef("");
  const imageParam = searchParams.get("image") ?? "";

  useEffect(() => {
    if (!imageParam) {
      imageDeepLinkRef.current = "";
      return;
    }
    if (!detail || !hasImageItems) return;
    const key = `${id}:${imageParam}`;
    if (imageDeepLinkRef.current === key) return;
    imageDeepLinkRef.current = key;
    let cancelled = false;
    client.v2.workItems(id, { mediaType: "image", sort: "order", page: 1, pageSize: 100 })
      .then((result) => {
        if (cancelled) return;
        const found = result.items.find((item) => item.itemId === imageParam);
        if (found) setViewerState({ item: found, originId: found.itemId });
      })
      .catch(() => {
        if (!cancelled) imageDeepLinkRef.current = "";
      });
    return () => { cancelled = true; };
  }, [detail, hasImageItems, id, imageParam]);

  const openImage = (item: V2WorkItem) => {
    setViewerState({ item, originId: item.itemId });
  };

  const closeViewer = () => {
    const originId = viewerState?.originId ?? null;
    setViewerState(null);
    imageDeepLinkRef.current = "";
    if (searchParams.has("image")) {
      const next = new URLSearchParams(searchParams);
      next.delete("image");
      setSearchParams(next, { replace: true, state: location.state });
    }
    scheduleFocusRestore(originId ? `media-open-${originId}` : null, "work-tab-panel");
  };

  const readRequested = searchParams.get("read") === "1";
  const [readerSession, setReaderSession] = useState<{ fromStart: boolean; chapterId: string } | null>(null);
  const readerOpen = Boolean(readerSession) && readRequested;
  const readerOriginRef = useRef<string | null>(null);
  const pendingReaderFocusRef = useRef<string | null>(null);
  const hadReaderSessionRef = useRef(false);
  const openingReaderRef = useRef(false);

  // Deep links and list links carry read=1 plus optional from/chapter; consume
  // those hints once and remove them from the address bar.
  useEffect(() => {
    if (readRequested && readerSession) {
      openingReaderRef.current = false;
      return;
    }
    if (readRequested && !readerSession) {
      // A header/chapter button may set the session and the read param in the
      // same tick; wait for that session instead of parsing an empty deep link.
      if (openingReaderRef.current) return;
      const fromStart = searchParams.get("from") === "start";
      const chapterId = searchParams.get("chapter") ?? "";
      setReaderSession({ fromStart, chapterId });
      if (searchParams.has("from") || searchParams.has("chapter")) {
        const next = new URLSearchParams(searchParams);
        next.delete("from");
        next.delete("chapter");
        setSearchParams(next, { replace: true, state: location.state });
      }
      return;
    }
    if (!readRequested && readerSession) {
      // Keep the session while the read param from the same click is still
      // navigating; otherwise the URL update would fall back to a resume.
      if (openingReaderRef.current) return;
      const fromList = Boolean(location.state && typeof location.state === "object" && "v2ReaderFromList" in location.state);
      if (readerOriginRef.current && !fromList) pendingReaderFocusRef.current = readerOriginRef.current;
      readerOriginRef.current = null;
      setReaderSession(null);
    }
  }, [readRequested, readerSession, searchParams, setSearchParams, location.state]);

  useEffect(() => {
    if (readerOpen) {
      hadReaderSessionRef.current = true;
      return;
    }
    if (hadReaderSessionRef.current) {
      hadReaderSessionRef.current = false;
      progressReloadRef.current();
    }
    const target = pendingReaderFocusRef.current;
    if (!target) return;
    pendingReaderFocusRef.current = null;
    scheduleFocusRestore(target, "work-start-reading-btn");
  }, [readerOpen]);

  const openReader = (options: { fromStart?: boolean; chapterId?: string; originId?: string } = {}) => {
    openingReaderRef.current = true;
    readerOriginRef.current = options.originId ?? "work-start-reading-btn";
    setReaderSession({ fromStart: Boolean(options.fromStart), chapterId: options.chapterId ?? "" });
    const next = new URLSearchParams(searchParams);
    next.set("read", "1");
    next.delete("from");
    next.delete("chapter");
    const baseState = location.state && typeof location.state === "object" ? location.state : {};
    setSearchParams(next, { replace: false, state: { ...baseState, v2ReaderFromDetail: true } });
  };

  const closeReader = () => {
    const state = location.state;
    const fromList = Boolean(state && typeof state === "object" && "v2ReaderFromList" in state);
    const fromDetail = Boolean(state && typeof state === "object" && "v2ReaderFromDetail" in state);
    const origin = readerOriginRef.current ?? "work-start-reading-btn";
    readerOriginRef.current = null;
    if (fromList || fromDetail) {
      if (fromDetail) pendingReaderFocusRef.current = origin;
      navigate(-1);
      return;
    }
    pendingReaderFocusRef.current = origin;
    const next = new URLSearchParams(searchParams);
    next.delete("read");
    next.delete("from");
    next.delete("chapter");
    setSearchParams(next, { replace: true, state: location.state });
  };

  const openReaderFromHeader = () => {
    const fromStart = !comicProgress?.saved || comicProgress.finished;
    openReader({ fromStart, originId: "work-start-reading-btn" });
  };

  const [playerSession, setPlayerSession] = useState<{ itemId: string } | null>(() =>
    playRequested ? { itemId: searchParams.get("item") ?? "" } : null,
  );
  const playerOpen = Boolean(playerSession) && playRequested;
  const rawState = location.state && typeof location.state === "object"
    ? location.state as Record<string, unknown>
    : null;
  // Set when the player's queue moves playback to another work: the target
  // episode travels in history state so the player starts on the exact item.
  const queueNavItem = typeof rawState?.v2WatchQueueItem === "string" ? rawState.v2WatchQueueItem : "";
  const queueNavMatches = Boolean(queueNavItem && searchParams.get("item") === queueNavItem);
  const playerInitialItemId = queueNavMatches ? queueNavItem : playerSession?.itemId ?? "";
  const playerOriginRef = useRef<string | null>(null);
  const pendingPlayerFocusRef = useRef<string | null>(null);
  const hadPlayerSessionRef = useRef(false);
  const openingPlayerRef = useRef(false);
  const idRef = useRef(id);
  const openQueuedSeqRef = useRef(0);
  idRef.current = id;

  // Deep links and history cards carry play=1 plus an optional item id. The
  // item stays in the address bar while open so a refresh reopens the same
  // episode and resumes from server progress.
  useEffect(() => {
    if (playRequested && playerSession) {
      openingPlayerRef.current = false;
      return;
    }
    if (playRequested && !playerSession) {
      if (openingPlayerRef.current) return;
      setPlayerSession({ itemId: searchParams.get("item") ?? "" });
      return;
    }
    if (!playRequested && playerSession) {
      if (openingPlayerRef.current) return;
      const fromList = Boolean(location.state && typeof location.state === "object" && "v2PlayerFromList" in location.state);
      if (playerOriginRef.current && !fromList) pendingPlayerFocusRef.current = playerOriginRef.current;
      playerOriginRef.current = null;
      setPlayerSession(null);
    }
  }, [playRequested, playerSession, searchParams, location.state]);

  useEffect(() => {
    if (!playRequested || !queueNavMatches) return;
    setPlayerSession((current) => (current && current.itemId === queueNavItem ? current : { itemId: queueNavItem }));
  }, [playRequested, queueNavMatches, queueNavItem]);

  useEffect(() => {
    if (playerOpen) {
      hadPlayerSessionRef.current = true;
      return;
    }
    if (hadPlayerSessionRef.current) {
      hadPlayerSessionRef.current = false;
      videoReloadRef.current();
    }
    const target = pendingPlayerFocusRef.current;
    if (!target) return;
    pendingPlayerFocusRef.current = null;
    if (!overviewOrigin) scheduleFocusRestore(target, "work-start-playing-btn");
  }, [playerOpen, overviewOrigin]);

  useLayoutEffect(() => {
    // Restore once, as soon as the dialog releases the page. A late progress
    // response must never undo a subsequent scroll or keyboard navigation.
    if (!overviewOrigin || playRequested || playerSession || location.key !== overviewOrigin.key) return;
    const list = document.getElementById("work-video-overview-list");
    const target = document.getElementById(overviewOrigin.targetId);
    if (!list || !target) {
      scheduleFocusRestore(null, "work-start-playing-btn");
      return;
    }
    list.scrollTop = overviewOrigin.scrollTop;
    const rect = target.getBoundingClientRect();
    const top = Math.min(overviewOrigin.top, window.innerHeight - rect.height);
    window.scrollBy({ top: rect.top - top, behavior: "instant" });
    target.focus({ preventScroll: true });
  }, [overviewOrigin, playRequested, playerSession, location.key]);

  useEffect(() => {
    if (overviewOrigin && !playRequested && !videoQuery.loading && videoQuery.data !== overviewOrigin.video) {
      setOverviewOrigin(null);
    }
  }, [overviewOrigin, playRequested, videoQuery.loading, videoQuery.data]);

  const openPlayer = (options: { itemId?: string; originId?: string } = {}) => {
    openingPlayerRef.current = true;
    playerOriginRef.current = options.originId ?? "work-start-playing-btn";
    const itemId = options.itemId ?? "";
    setPlayerSession({ itemId });
    const next = new URLSearchParams(searchParams);
    next.set("play", "1");
    if (itemId) next.set("item", itemId);
    else next.delete("item");
    const baseState = rawState ? { ...rawState } : {};
    delete baseState.v2WatchQueueItem;
    setSearchParams(next, { replace: false, state: { ...baseState, v2PlayerFromDetail: true } });
  };

  const closePlayer = () => {
    const origin = playerOriginRef.current ?? "work-start-playing-btn";
    playerOriginRef.current = null;
    if (canReturn) {
      if (fromDetail) pendingPlayerFocusRef.current = origin;
      navigate(-1);
      return;
    }
    pendingPlayerFocusRef.current = origin;
    const next = new URLSearchParams(searchParams);
    next.delete("play");
    next.delete("item");
    setSearchParams(next, { replace: true, state: location.state });
  };

  const returnsToWork = () => {
    if (canReturn) return (fromDetail && !queueNavItem) || playerOrigin.href === workLink(id);
    const remaining = new URLSearchParams(searchParams);
    remaining.delete("play");
    remaining.delete("item");
    return location.pathname === workLink(id) && !remaining.toString();
  };

  const updatePlayerItem = (itemId: string) => {
    if (!itemId || searchParams.get("play") !== "1" || searchParams.get("item") === itemId) return;
    const next = new URLSearchParams(searchParams);
    next.set("item", itemId);
    setSearchParams(next, { replace: true, state: location.state });
  };

  // The video query keeps its last result for one render while the route id
  // changes; only accept data that belongs to the current work before
  // deriving an item or issuing item-scoped requests (reaction/watch).
  const currentVideo = video && video.workId === id ? video : null;
  const openPlayerFromHeader = () => {
    const resume = pickInitialEpisode(currentVideo?.episodes ?? [], "");
    openPlayer({ itemId: resume?.itemId, originId: "work-start-playing-btn" });
  };
  const videoResume = pickInitialEpisode(currentVideo?.episodes ?? [], "");
  const videoResumeIndex = videoResume ? (currentVideo?.episodes ?? []).findIndex((episode) => episode.itemId === videoResume.itemId) : -1;
  const belongsToCurrentVideo = (itemId: string) => Boolean(
    itemId && currentVideo?.episodes.some((episode) => episode.itemId === itemId),
  );
  const routeItemId = searchParams.get("item") ?? "";
  const sessionItemId = playerSession?.itemId ?? "";
  const reactionItemId = [routeItemId, sessionItemId].find(belongsToCurrentVideo)
    || videoResume?.itemId
    || currentVideo?.episodes?.[0]?.itemId
    || "";
  const watchItemId = [routeItemId, sessionItemId].find(belongsToCurrentVideo)
    || videoResume?.itemId
    || currentVideo?.episodes?.[0]?.itemId
    || "";
  const watchTarget: WatchEntry | null = watchItemId ? { workId: id, itemId: watchItemId } : null;
  const workWatchedLater = inWatchLater(watch.snapshot.watchLater, watchTarget);
  const workQueued = inQueue(watch.snapshot.queue, watchTarget);

  const toggleWatchLaterForWork = () => {
    if (!watchTarget) return;
    const result = watch.toggleWatchLater(watchTarget);
    setWatchNotice(result
      ? result.added ? "已加入稍后观看（仅保存在本设备当前账号）" : "已移出稍后观看"
      : "当前账号未就绪，稍后观看未保存到本设备");
  };

  const toggleQueueForWork = () => {
    if (!watchTarget) return;
    const result = watch.toggleQueue(watchTarget);
    setWatchNotice(result
      ? result.added ? "已加入播放队列（仅保存在本设备当前账号）" : "已移出播放队列"
      : "当前账号未就绪，播放队列未保存到本设备");
  };

  // Called by the player when a queued item from another work should play.
  // The entry is re-checked with the authenticated API; unavailable entries
  // return false so the player can skip to the next one without a loop.
  const openQueuedEntry = async (entry: WatchEntry): Promise<boolean> => {
    const seq = ++openQueuedSeqRef.current;
    const fromId = id;
    let nextWork;
    try {
      nextWork = await client.v2.videoWork(entry.workId);
    } catch {
      // Preserve a real failure (e.g. 404/hidden) as "unavailable" so the
      // player can skip it, unless a newer request already took over.
      return seq !== openQueuedSeqRef.current || idRef.current !== fromId ? true : false;
    }
    // Only the latest still-current queue switch may navigate; a slower older
    // validation response must not pull playback back to its entry.
    if (seq !== openQueuedSeqRef.current || idRef.current !== fromId) return true;
    if (!nextWork.episodes.some((episode) => episode.itemId === entry.itemId)) return false;
    navigate(videoLink(entry.workId, entry.itemId), {
      replace: true,
      state: { ...(rawState ?? {}), v2WatchQueueItem: entry.itemId },
    });
    return true;
  };
  const headerPlayLabel = videoResume?.progress.saved
    ? videoResume.progress.finished
      ? "重新播放"
      : "继续播放"
    : "开始播放";

  const progressChapterTitle = comic && comicProgress?.saved
    ? (comic.chapters.find((chapter) => chapter.chapterId === comicProgress.chapterId)?.title
      ?? comic.chapters[comicProgress.chapterIndex]?.title
      ?? "")
    : "";
  const headerReaderLabel = comicProgress?.saved
    ? comicProgress.finished
      ? "重新阅读"
      : "继续阅读"
    : "开始阅读";
  const headerReaderMode = comicProgress?.saved
    ? comicProgress.finished ? "restart" : "resume"
    : "start";

  const replaceParams = (next: URLSearchParams) => {
    setSearchParams(next, { replace: true, state: location.state });
  };

  const setParams = (patch: { tab?: DetailTab; page?: number; sort?: V2ItemSort | "" }) => {
    replaceParams(detailTabQuery(searchParams, patch));
  };

  // Remove unavailable tabs from deep links and keep page/sort meaningful for
  // the selected tab.
  useEffect(() => {
    if (!detail) return;
    const tabs = workDetailTabs(detail);
    const requested = params.requestedTab;
    if (requested && !tabs.some((entry) => entry.key === requested)) {
      replaceParams(detailTabQuery(searchParams, { tab: "overview", page: 1 }));
      return;
    }
    if (!detailTabNeedsItems(tab) && searchParams.has("page")) {
      replaceParams(detailTabQuery(searchParams, { page: 1 }));
    }
  }, [detail, params.requestedTab, tab, searchParams]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!itemsData || !detailTabNeedsItems(tab)) return;
    const maxPage = Math.max(1, itemsData.totalPages);
    if (page > maxPage) {
      setParams({ page: maxPage });
    }
  }, [itemsData, page, tab]); // eslint-disable-line react-hooks/exhaustive-deps

  const goBack = () => {
    const state = location.state;
    if (state && typeof state === "object" && "v2Return" in state) {
      navigate(-1);
      return;
    }
    navigate(`/library${getLastLibrarySearch()}`);
  };

  const selectTab = (nextTab: DetailTab) => {
    if (nextTab === tab) return;
    setParams({ tab: nextTab, page: 1 });
  };

  const changePage = (next: number) => {
    if (!itemsData) return;
    const maxPage = Math.max(1, itemsData.totalPages);
    const target = Math.min(Math.max(1, next), maxPage);
    if (target === page) return;
    setParams({ page: target });
  };

  const detailPrimary = detail ? primaryMediaType(detail) : "";
  const hasAudioOrDocument = Boolean(detail?.mediaTypes.some(
    (entry) => (entry.mediaType === "audio" || entry.mediaType === "document") && entry.itemCount > 0,
  ));

  return (
    <div className="v2-work-detail-page">
      <div className="v2-container v2-work-detail-head">
        <div className="v2-work-detail-head__top">
          <button type="button" id="work-back-btn" className="v2-button v2-button--outline" onClick={goBack}>
            <ArrowLeft size={15} aria-hidden="true" /> 返回
          </button>
          <Link to="/library" className="v2-text-btn">返回作品库</Link>
        </div>

        {detailQuery.error ? (
          <div id="work-detail-error">
            <PageError message={errorMessage(detailQuery.error)} onRetry={detailQuery.reload} />
          </div>
        ) : !detail ? (
          <PageLoading />
        ) : (
          <>
            <div className={`v2-work-detail-hero v2-work-detail-hero--${detailPrimary || "empty"}`}>
              <div className="v2-work-detail-hero__backdrop" aria-hidden="true">
                <DetailCover
                  workId={detail.workId}
                  title={detail.title}
                  mediaType={detailPrimary}
                  className="v2-work-detail-hero__bg"
                  decorative
                />
                <span className="v2-work-detail-hero__shade" />
              </div>
              <div className="v2-work-detail-hero__poster">
                <DetailCover
                  workId={detail.workId}
                  title={detail.title}
                  mediaType={detailPrimary}
                  className="v2-work-detail-hero__cover"
                />
                <span className="v2-work-detail-hero__type">
                  <MediaIcon mediaType={detailPrimary || "other"} size={15} />
                  {detailPrimary ? mediaTypeLabel(detailPrimary) : "作品"}
                </span>
              </div>
              <div className="v2-work-detail-hero__info">
                <div className="v2-eyebrow">WORK · 作品详情</div>
                <h1 id="results-heading" tabIndex={-1}>{detail.title}</h1>
                <p className="v2-work-detail-head__meta">
                  {categoryLabel(detail.category)}
                  {detail.treeCategory ? ` · ${detail.treeCategory}` : ""}
                </p>
                <div className="v2-work-detail-head__stats" aria-live="polite">
                  <span id="work-item-count">文件 {detail.itemCount}</span>
                  <span id="work-total-bytes">体积 {formatBytes(detail.itemBytes)}</span>
                  <span>媒体类型 {detail.mediaTypes.length} 种</span>
                  {isComicWork(detail) && <span>漫画作品</span>}
                  {comic && comic.totalPages > 0 && (
                    <span id="work-comic-pages-stat">
                      {comic.chapters.length > 1 ? `${comic.chapters.length} 章` : "全一卷"} · {comic.totalPages} 页
                    </span>
                  )}
                  {video && video.total > 0 && (
                    <span id="work-video-episodes-stat">视频 {video.total} 集</span>
                  )}
                </div>
                <div className="v2-work-detail-head__badges">
                  <MediaBadges work={detail} />
                </div>
                <div className="v2-work-detail-links" id="work-detail-links">
                  {detail.subject && (
                    <Link
                      to={subjectLink(detail.subject.subjectId)}
                      id="work-subject-link"
                      className="v2-link-chip"
                    >
                      <User size={14} aria-hidden="true" />
                      {subjectRoleLabel(detail.subject.subjectType)} · {detail.subject.displayName}
                    </Link>
                  )}
                  {detail.series && (
                    <Link
                      to={seriesLink(detail.series.seriesId)}
                      id="work-series-link"
                      className="v2-link-chip"
                    >
                      <Layers size={14} aria-hidden="true" /> 系列 · {detail.series.title}
                    </Link>
                  )}
                  {detail.collections.map((collection) => (
                    <Link
                      key={collection.collectionId}
                      to={collectionLink(collection.collectionId)}
                      id={`work-collection-link-${collection.collectionId}`}
                      className="v2-link-chip"
                    >
                      <FolderOpen size={14} aria-hidden="true" /> 合集 · {collection.title}
                    </Link>
                  ))}
                  {!detail.subject && !detail.series && detail.collections.length === 0 && (
                    <span className="v2-meta-muted">未关联作者、来源、系列或合集</span>
                  )}
                </div>
                {isComicWork(detail) && (
                  <div className="v2-work-read-cta" id="work-read-cta">
                    <button
                      type="button"
                      id="work-start-reading-btn"
                      className="v2-button v2-button--primary"
                      data-mode={headerReaderMode}
                      disabled={Boolean(comic && comic.totalPages <= 0)}
                      onClick={openReaderFromHeader}
                    >
                      <BookOpen size={16} aria-hidden="true" /> {headerReaderLabel}
                    </button>
                    {comicProgress?.saved && (
                      <span className="v2-work-read-cta__meta" id="work-read-cta-meta">
                        {progressChapterTitle ? `${progressChapterTitle} · ` : ""}已读 {comicProgress.percent}%{comicProgress.finished ? " · 已读完" : ""}
                      </span>
                    )}
                  </div>
                )}
                {videoEnabled && (
                  <div className="v2-work-read-cta" id="work-play-cta">
                    <button
                      type="button"
                      id="work-start-playing-btn"
                      className="v2-button v2-button--primary"
                      data-mode={videoResume?.progress.saved ? (videoResume.progress.finished ? "restart" : "resume") : "start"}
                      disabled={Boolean(video && video.total <= 0)}
                      onClick={openPlayerFromHeader}
                    >
                      <Play size={16} aria-hidden="true" /> {headerPlayLabel}
                    </button>
                    {videoResume?.progress.saved && (
                      <span className="v2-work-read-cta__meta" id="work-play-cta-meta">
                        第 {videoResumeIndex + 1} 集 · 已看 {videoResume.progress.percent}%{videoResume.progress.finished ? " · 已看完" : ` · ${formatPlaybackTime(videoResume.progress.positionMs / 1000)}`}
                      </span>
                    )}
                  </div>
                )}
                <div className="v2-work-favorite-row" id="work-favorite-actions">
                  <button
                    type="button"
                    id="work-favorite-btn"
                    className={`v2-button v2-button--outline v2-work-favorite-btn${workFavorited ? " is-fav" : ""}`}
                    aria-pressed={workFavorited}
                    disabled={favoriteBusy}
                    onClick={() => { void toggleWorkFavorite(); }}
                  >
                    <Heart size={15} fill={workFavorited ? "currentColor" : "none"} aria-hidden="true" />
                    {favoriteBusy ? "正在更新收藏…" : workFavorited ? "已收藏作品" : "收藏作品"}
                  </button>
                  <button
                    type="button"
                    id="work-watch-later-btn"
                    className={`v2-button v2-button--outline v2-work-favorite-btn${workWatchedLater ? " is-fav" : ""}`}
                    aria-pressed={workWatchedLater}
                    disabled={!watchTarget}
                    onClick={toggleWatchLaterForWork}
                  >
                    {workWatchedLater
                      ? <BookmarkCheck size={15} aria-hidden="true" />
                      : <Bookmark size={15} aria-hidden="true" />}
                    {workWatchedLater ? "已加入稍后观看" : "稍后观看"}
                  </button>
                  <button
                    type="button"
                    id="work-queue-btn"
                    className={`v2-button v2-button--outline v2-work-favorite-btn${workQueued ? " is-fav" : ""}`}
                    aria-pressed={workQueued}
                    disabled={!watchTarget}
                    onClick={toggleQueueForWork}
                  >
                    {workQueued
                      ? <ListCheck size={15} aria-hidden="true" />
                      : <ListPlus size={15} aria-hidden="true" />}
                    {workQueued ? "已加入队列" : "加入队列"}
                  </button>
                  <Link to="/library/favorites" id="work-favorites-link" className="v2-text-btn">
                    我的收藏
                  </Link>
                  <Link to="/library/watch-later" id="work-watch-later-link" className="v2-text-btn">
                    稍后观看
                  </Link>
                  <Link to="/library/queue" id="work-queue-link" className="v2-text-btn">
                    播放队列
                  </Link>
                  <span className="v2-work-favorite-hint">收藏随账号保存；稍后观看与播放队列只保存在本设备浏览器并按当前账号隔离。</span>
                  {videoWrites?.warning(id) && <span className="v2-inline-error" role="alert">{videoWrites.warning(id)}</span>}
                  {watchNotice && (
                    <span id="work-watch-notice" className="v2-inline-note" role="status">{watchNotice}</span>
                  )}
                  {favoriteError && (
                    <span id="work-favorite-error" className="v2-inline-error" role="alert">{favoriteError}</span>
                  )}
                </div>
                {videoEnabled && reactionItemId && (
                  <VideoReactionBar workId={id} itemId={reactionItemId} />
                )}
                {hasAudioOrDocument && (
                  <p className="v2-work-detail-note">
                    音频与文档暂不支持在线播放，可在内容列表中查看文件信息。
                  </p>
                )}
              </div>
            </div>
          </>
        )}
      </div>

      {detail && (
        <div className="v2-container v2-work-detail-body">
          <section className="v2-detail-section v2-work-content-section" aria-labelledby="work-content-title">
            <div className="v2-work-tabs-row">
              <div>
                <div className="v2-eyebrow">CONTENTS · 作品内容</div>
                <h2 id="work-content-title">概览与内容</h2>
              </div>
              <div className="v2-work-tabs" role="tablist" aria-label="作品内容与元数据">
                {detailTabs.map((entry) => (
                  <button
                    key={entry.key}
                    type="button"
                    id={`work-tab-${entry.key}`}
                    role="tab"
                    aria-selected={tab === entry.key}
                    aria-controls="work-tab-panel"
                    className={tab === entry.key ? "is-active" : ""}
                    onClick={() => selectTab(entry.key)}
                  >
                    {entry.key === "overview" && <BookOpen size={13} aria-hidden="true" />}
                    {entry.key === "metadata" && <List size={13} aria-hidden="true" />}
                    {isMediaDetailTab(entry.key) && entry.key !== "all" && entry.key !== "comic" && (
                      <MediaIcon mediaType={entry.key} size={13} />
                    )}
                    {entry.label}
                    {entry.count !== undefined && <span>{entry.count}</span>}
                  </button>
                ))}
              </div>
            </div>

            <div
              className="v2-work-tab-panel"
              id="work-tab-panel"
              role="tabpanel"
              aria-labelledby={`work-tab-${tab}`}
            >
              {tab === "overview" && (
                <WorkOverview
                  detail={detail}
                  comic={comic}
                  comicProgress={comicProgress}
                  comicLoading={comicEnabled && comicQuery.loading}
                  comicError={comicEnabled ? comicQuery.error : null}
                  onRetryComic={comicQuery.reload}
                  onOpenReader={openReader}
                  video={video}
                  videoLoading={videoEnabled && videoQuery.loading}
                  videoError={videoEnabled ? videoQuery.error : null}
                  onRetryVideo={videoQuery.reload}
                  onPlayVideo={(itemId, trigger) => {
                    if (loadedVideo) setOverviewOrigin({
                      key: location.key,
                      video: loadedVideo,
                      targetId: trigger.id,
                      top: trigger.getBoundingClientRect().top,
                      scrollTop: document.getElementById("work-video-overview-list")?.scrollTop ?? 0,
                    });
                    openPlayer({ itemId, originId: trigger.id });
                  }}
                  onSelectTab={selectTab}
                />
              )}
              {tab === "metadata" && (
                <WorkMetadata
                  detail={detail}
                  comic={comic}
                  comicLoading={comicEnabled && comicQuery.loading}
                  video={video}
                  videoLoading={videoEnabled && videoQuery.loading}
                />
              )}
              {detailTabNeedsItems(tab) && (
                <WorkMediaPanel
                  detail={detail}
                  tab={tab}
                  items={items}
                  itemsData={itemsData}
                  itemsQuery={itemsQuery}
                  sort={sort}
                  favorites={imageFavorites.favorites}
                  comic={comic}
                  comicProgress={comicProgress}
                  comicLoading={comicEnabled && comicQuery.loading}
                  comicError={comicEnabled ? comicQuery.error : null}
                  onRetryComic={comicQuery.reload}
                  onOpenReader={openReader}
                  onSelectTab={selectTab}
                  onSortChange={(value) => setParams({ sort: value, page: 1 })}
                  onPageChange={changePage}
                  onOpenImage={openImage}
                  video={video}
                  onOpenVideo={(item) => openPlayer({ itemId: item.itemId, originId: `media-play-${item.itemId}` })}
                />
              )}
            </div>
          </section>

          <WorkExplore detail={detail} />
          {!playRequested && <RelatedMedia key={id} workId={id} />}
          <WorkOnlineOrigins detail={detail} />
          <WorkRelations detail={detail} />
          {!playRequested && videoEnabled && <VideoRecommendationsRail workId={id} />}
        </div>
      )}

      {detail && (
        <ImageViewer
          open={Boolean(viewerState)}
          workId={detail.workId}
          workTitle={detail.title}
          initialItem={viewerState?.item ?? null}
          sort={sort}
          favorites={imageFavorites.favorites}
          favoritesStatus={imageFavorites.status}
          favoritePending={imageFavorites.pending}
          favoriteError={imageFavorites.error}
          onToggleFavorite={(item) => { void imageFavorites.toggle(detail.workId, item.itemId); }}
          onRetryFavorites={imageFavorites.reload}
          onViewImage={(item) => { void recordHistory({ workId: detail.workId, kind: "image", itemId: item.itemId }); }}
          onClose={closeViewer}
        />
      )}

      {readerOpen && readerSession && (
        <ComicReader
          open={readerOpen}
          workId={id}
          workTitle={detail?.title ?? "漫画阅读"}
          initialFromStart={readerSession.fromStart}
          initialChapterId={readerSession.chapterId}
          workFavorited={workFavorited}
          favoritePending={favoriteBusy}
          onToggleWorkFavorite={() => { void toggleWorkFavorite(); }}
          onClose={closeReader}
        />
      )}

      {playerOpen && playerSession && (
        <VideoPlayer
          open={playerOpen}
          workId={id}
          workTitle={detail?.title ?? "视频播放"}
          initialItemId={playerInitialItemId}
          workFavorited={workFavorited}
          favoritePending={favoriteBusy}
          onToggleWorkFavorite={() => { void toggleWorkFavorite(); }}
          onEpisodeChange={updatePlayerItem}
          onOpenQueuedEntry={openQueuedEntry}
          returnLabel={canReturn ? playerOrigin.label : "作品详情"}
          onViewWork={returnsToWork() ? undefined : () => {
            navigate(workLink(id), { replace: true, state: canReturn ? { v2Return: true } : null });
          }}
          onClose={closePlayer}
        />
      )}
    </div>
  );
}

function WorkOverview({
  detail,
  comic,
  comicProgress,
  comicLoading,
  comicError,
  onRetryComic,
  onOpenReader,
  video,
  videoLoading,
  videoError,
  onRetryVideo,
  onPlayVideo,
  onSelectTab,
}: {
  detail: V2WorkDetail;
  comic: V2Comic | null;
  comicProgress: V2ComicProgress | null;
  comicLoading: boolean;
  comicError: unknown;
  onRetryComic: () => void;
  onOpenReader: (options?: { fromStart?: boolean; chapterId?: string; originId?: string }) => void;
  video: V2VideoWork | null;
  videoLoading: boolean;
  videoError: unknown;
  onRetryVideo: () => void;
  onPlayVideo: (itemId: string | undefined, trigger: HTMLButtonElement) => void;
  onSelectTab: (tab: DetailTab) => void;
}) {
  const isComic = isComicWork(detail);
  const hasVideo = detail.mediaTypes.some((entry) => entry.mediaType === "video" && entry.itemCount > 0);
  const hasLinks = Boolean(detail.subject || detail.series || detail.collections.length);
  return (
    <div className="v2-overview" id="work-overview-panel">
      <div className="v2-overview-grid">
        {isComic && (
          <ComicOverviewCard
            comic={comic}
            progress={comicProgress}
            loading={comicLoading}
            error={comicError}
            onRetry={onRetryComic}
            onOpenReader={onOpenReader}
            onSelectTab={onSelectTab}
          />
        )}
        {hasVideo && (
          <VideoOverviewCard
            video={video}
            loading={videoLoading}
            error={videoError}
            onRetry={onRetryVideo}
            onPlay={onPlayVideo}
          />
        )}
        <section className="v2-overview-card" aria-labelledby="work-composition-title">
          <div className="v2-overview-card__head">
            <div>
              <div className="v2-eyebrow">COMPOSITION · 内容构成</div>
              <h3 id="work-composition-title">内容构成</h3>
            </div>
            <span className="v2-overview-card__total">{detail.itemCount} 个文件 · {formatBytes(detail.itemBytes)}</span>
          </div>
          {detail.mediaTypes.length > 0 ? (
            <div className="v2-composition-list">
              {detail.mediaTypes.map((entry) => {
                const canOpen = detailTabsContains(detail, entry.mediaType);
                const content = (
                  <>
                    <span className={`v2-composition-row__icon v2-composition-row__icon--${entry.mediaType}`} aria-hidden="true">
                      <MediaIcon mediaType={entry.mediaType} size={18} />
                    </span>
                    <span className="v2-composition-row__copy">
                      <b>{mediaTypeLabel(entry.mediaType)}</b>
                      <em>{entry.itemCount} 个文件 · {formatBytes(entry.itemBytes)}</em>
                    </span>
                    {canOpen && <ArrowRight size={15} aria-hidden="true" />}
                  </>
                );
                return canOpen ? (
                  <button
                    key={entry.mediaType}
                    type="button"
                    className="v2-composition-row"
                    id={`work-composition-${entry.mediaType}`}
                    onClick={() => onSelectTab(entry.mediaType)}
                  >
                    {content}
                  </button>
                ) : (
                  <div key={entry.mediaType} className="v2-composition-row v2-composition-row--static">
                    {content}
                  </div>
                );
              })}
            </div>
          ) : (
            <div className="v2-overview-empty" id="work-overview-empty">
              <Info size={16} aria-hidden="true" />
              <div>
                <b>该作品暂无媒体条目</b>
                <p>这部作品暂无媒体文件，可继续查看元数据与关联信息。</p>
              </div>
            </div>
          )}
          <div className="v2-overview-actions">
            {detail.itemCount > 0 && (
              <button
                type="button"
                id="work-browse-all-btn"
                className="v2-button v2-button--primary v2-button--sm"
                onClick={() => onSelectTab("all")}
              >
                <List size={14} aria-hidden="true" /> 浏览全部内容
              </button>
            )}
            <button
              type="button"
              id="work-open-metadata-btn"
              className="v2-button v2-button--outline v2-button--sm"
              onClick={() => onSelectTab("metadata")}
            >
              查看元数据
            </button>
          </div>
        </section>

        <section className="v2-overview-card" aria-labelledby="work-associations-title">
          <div className="v2-overview-card__head">
            <div>
              <div className="v2-eyebrow">LINKS · 关联与来源</div>
              <h3 id="work-associations-title">从作品继续探索</h3>
            </div>
          </div>
          {hasLinks ? (
            <div className="v2-overview-links" id="work-overview-links">
              {detail.subject && (
                <Link to={subjectLink(detail.subject.subjectId)} id="work-overview-subject-link" className="v2-overview-link">
                  <User size={16} aria-hidden="true" />
                  <span>
                    <b>{detail.subject.displayName}</b>
                    <em>{subjectRoleLabel(detail.subject.subjectType)} · 查看全部作品</em>
                  </span>
                  <ArrowRight size={15} aria-hidden="true" />
                </Link>
              )}
              {detail.series && (
                <Link to={seriesLink(detail.series.seriesId)} id="work-overview-series-link" className="v2-overview-link">
                  <Layers size={16} aria-hidden="true" />
                  <span>
                    <b>{detail.series.title}</b>
                    <em>系列 · 查看系列作品</em>
                  </span>
                  <ArrowRight size={15} aria-hidden="true" />
                </Link>
              )}
              {detail.collections.map((collection) => (
                <Link
                  key={collection.collectionId}
                  to={collectionLink(collection.collectionId)}
                  id={`work-overview-collection-${collection.collectionId}`}
                  className="v2-overview-link"
                >
                  <FolderOpen size={16} aria-hidden="true" />
                  <span>
                    <b>{collection.title}</b>
                    <em>合集 · 查看合集成员</em>
                  </span>
                  <ArrowRight size={15} aria-hidden="true" />
                </Link>
              ))}
            </div>
          ) : (
            <p className="v2-meta-muted">未关联作者、来源、系列或合集。</p>
          )}
        </section>

      </div>
    </div>
  );
}

function detailTabsContains(detail: V2WorkDetail, tab: DetailTab): boolean {
  return workDetailTabs(detail).some((entry) => entry.key === tab);
}

function WorkMediaPanel({
  detail,
  tab,
  items,
  itemsData,
  itemsQuery,
  sort,
  favorites,
  comic,
  comicProgress,
  comicLoading,
  comicError,
  onRetryComic,
  onOpenReader,
  onSelectTab,
  onSortChange,
  onPageChange,
  onOpenImage,
  video,
  onOpenVideo,
}: {
  detail: V2WorkDetail;
  tab: DetailTab;
  items: V2WorkItem[];
  itemsData: V2WorkItemsResult | null;
  itemsQuery: { error: unknown; reload: () => void };
  sort: V2ItemSort;
  favorites: Set<string>;
  comic: V2Comic | null;
  comicProgress: V2ComicProgress | null;
  comicLoading: boolean;
  comicError: unknown;
  onRetryComic: () => void;
  onOpenReader: (options?: { fromStart?: boolean; chapterId?: string; originId?: string }) => void;
  onSelectTab: (tab: DetailTab) => void;
  onSortChange: (sort: V2ItemSort) => void;
  onPageChange: (page: number) => void;
  onOpenImage: (item: V2WorkItem) => void;
  video: V2VideoWork | null;
  onOpenVideo: (item: V2WorkItem) => void;
}) {
  const isComic = tab === "comic";
  const mixedTypes = detail.mediaTypes.filter((entry) => entry.itemCount > 0);
  const isMixed = mixedTypes.length > 1;
  const title = tab === "all" ? "全部内容" : isComic ? "漫画阅读与条目" : `${mediaTypeLabel(tab)}条目`;
  return (
    <div className="v2-work-media-panel" id="work-media-panel">
      <div className="v2-work-media-head">
        <div>
          <h3>{title}</h3>
          <span id="items-page-summary">
            {itemsData
              ? `共 ${itemsData.total} 个 · 第 ${itemsData.page} / ${Math.max(1, itemsData.totalPages)} 页`
              : "正在读取…"}
          </span>
        </div>
        <label className="v2-sort-select">
          <span>排序</span>
          <select
            id="items-sort"
            value={sort}
            aria-label="文件排序"
            onChange={(event) => onSortChange(event.target.value as V2ItemSort)}
          >
            {ITEM_SORTS.map((option) => (
              <option key={option.value} value={option.value}>{option.label}</option>
            ))}
          </select>
        </label>
      </div>

      {tab === "all" && isMixed && (
        <div className="v2-work-mixed-note" id="work-mixed-note">
          <Layers size={14} aria-hidden="true" />
          <span>
            混合内容：{mixedTypes.map((entry) => `${mediaTypeLabel(entry.mediaType)} ${entry.itemCount}`).join(" · ")}。
            本页按媒体类型混排展示；漫画阅读器仅在作品类别为漫画时提供。
          </span>
        </div>
      )}

      {isComic && (
        <ComicReaderPanel
          comic={comic}
          progress={comicProgress}
          loading={comicLoading}
          error={comicError}
          onRetry={onRetryComic}
          onOpenReader={onOpenReader}
        />
      )}

      {itemsQuery.error ? (
        <div id="work-items-error">
          <PageError message={errorMessage(itemsQuery.error)} onRetry={itemsQuery.reload} />
        </div>
      ) : !itemsData ? (
        <PageLoading label="正在读取媒体条目…" />
      ) : items.length === 0 ? (
        <div id="work-items-empty">
          <EmptyState
            title={detail.itemCount === 0 ? "该作品暂无媒体条目" : "当前条件下没有可展示的条目"}
            description={
              detail.itemCount === 0
                ? "该作品暂无媒体文件；仍可查看元数据与关联信息。"
                : "接口没有返回该页可展示的文件条目。可以重试、切换类型或返回全部内容。"
            }
            action={
              detail.itemCount > 0 ? (
                <button
                  type="button"
                  className="v2-button v2-button--primary"
                  onClick={() => {
                    if (tab !== "all") onSelectTab("all");
                    else itemsQuery.reload();
                  }}
                >
                  {tab !== "all" ? "查看全部内容" : "重试读取"}
                </button>
              ) : undefined
            }
          />
        </div>
      ) : (
        <>
          <div className="v2-media-grid" id="work-media-grid" data-tab={tab}>
            {items.map((item) => (
              <MediaItemTile
                key={item.itemId}
                workId={detail.workId}
                item={item}
                favorited={favorites.has(item.itemId)}
                onOpenImage={onOpenImage}
                videoProgress={video?.episodes.find((episode) => episode.itemId === item.itemId)?.progress ?? null}
                onOpenVideo={onOpenVideo}
              />
            ))}
          </div>
          <p className="v2-section-note">
            <Info size={13} aria-hidden="true" />
            图片可查看大图并翻页，漫画可使用上方连续阅读器，视频可播放并续播。
          </p>
          <Pagination
            page={itemsData.page}
            totalPages={itemsData.totalPages}
            total={itemsData.total}
            onChange={onPageChange}
            idPrefix="items-page"
          />
        </>
      )}
    </div>
  );
}

function MediaItemTile({
  workId,
  item,
  favorited,
  onOpenImage,
  videoProgress,
  onOpenVideo,
}: {
  workId: string;
  item: V2WorkItem;
  favorited: boolean;
  onOpenImage: (item: V2WorkItem) => void;
  videoProgress: V2VideoWork["episodes"][number]["progress"] | null;
  onOpenVideo: (item: V2WorkItem) => void;
}) {
  const [thumbFailed, setThumbFailed] = useState(false);
  const isImage = item.mediaType === "image";
  const isVideo = item.mediaType === "video";
  const note = isImage
    ? thumbFailed
      ? "缩略图暂不可用 · 点击查看大图"
      : "点击查看大图 · 支持键盘翻页"
    : isVideo
      ? videoProgress?.saved
        ? videoProgress.finished
          ? "已看完 · 点击重新播放"
          : `看到 ${formatPlaybackTime(videoProgress.positionMs / 1000)} · ${videoProgress.percent}%`
        : "点击播放 · 支持拖动、倍速与续播"
      : item.mediaType === "audio"
        ? "音频条目 · 暂无播放地址"
        : `${mediaTypeLabel(item.mediaType)}条目 · 暂无预览`;
  return (
    <article
      className={`v2-media-tile v2-media-tile--${item.mediaType}${isImage || isVideo ? " v2-media-tile--interactive" : ""}`}
      id={`media-item-${item.itemId}`}
      data-media-type={item.mediaType}
      data-item-order={item.order}
      tabIndex={isImage || isVideo ? -1 : undefined}
      aria-label={isImage ? `${item.fileName}，打开图片查看器` : isVideo ? `${item.fileName}，播放视频` : undefined}
    >
      <div className="v2-media-tile__head">
        <span className={`v2-media-tile__icon v2-media-tile__icon--${item.mediaType}`} aria-hidden="true">
          <MediaIcon mediaType={item.mediaType} size={18} />
        </span>
        <span className="v2-media-tile__type">{mediaTypeLabel(item.mediaType)}</span>
        <span className="v2-media-tile__order">#{item.order}</span>
      </div>
      {isImage && (
        <button
          type="button"
          id={`media-open-${item.itemId}`}
          className="v2-media-tile__thumb-btn"
          onClick={() => onOpenImage(item)}
          aria-label={`查看大图：${item.fileName}`}
        >
          {thumbFailed ? (
            <span className="v2-media-tile__thumb-fallback">
              <ImageOff size={22} aria-hidden="true" />
              <span>缩略图暂不可用</span>
            </span>
          ) : (
            <ViewportImage
              thumbnail
              className="v2-media-tile__thumb"
              src={client.v2.imageThumbnailUrl(workId, item.itemId)}
              alt=""
              decoding="async"
              draggable={false}
              onError={() => setThumbFailed(true)}
            />
          )}
          {favorited && (
            <span className="v2-media-tile__fav" title="已收藏">
              <Heart size={12} fill="currentColor" aria-hidden="true" /> 已收藏
            </span>
          )}
          <span className="v2-media-tile__open">
            查看大图 <Maximize2 size={12} aria-hidden="true" />
          </span>
        </button>
      )}
      {isVideo && (
        <button
          type="button"
          id={`media-play-${item.itemId}`}
          className="v2-media-tile__video-btn"
          onClick={() => onOpenVideo(item)}
          aria-label={`播放视频：${item.fileName}`}
        >
          <Play size={16} aria-hidden="true" />
          {videoProgress?.saved
            ? videoProgress.finished
              ? "重新播放"
              : `继续播放 ${formatPlaybackTime(videoProgress.positionMs / 1000)}`
            : "播放视频"}
        </button>
      )}
      <div className="v2-media-tile__body">
        <b className="v2-media-tile__name">{item.fileName}</b>
        <span className="v2-media-tile__meta">{formatBytes(item.sizeBytes)}</span>
      </div>
      <div className="v2-media-tile__foot">{note}</div>
    </article>
  );
}

function WorkMetadata({
  detail,
  comic,
  comicLoading,
  video,
  videoLoading,
}: {
  detail: V2WorkDetail;
  comic: V2Comic | null;
  comicLoading: boolean;
  video: V2VideoWork | null;
  videoLoading: boolean;
}) {
  const isComic = isComicWork(detail);
  const hasVideo = detail.mediaTypes.some((entry) => entry.mediaType === "video" && entry.itemCount > 0);
  return (
    <div className="v2-metadata-panel" id="work-metadata-panel">
      <div className="v2-metadata-grid">
        <section className="v2-metadata-card" aria-labelledby="work-metadata-basic-title">
          <div className="v2-eyebrow">METADATA · 基础元数据</div>
          <h3 id="work-metadata-basic-title">作品信息</h3>
          <dl className="v2-metadata-list">
            <div><dt>作品编号</dt><dd id="work-meta-id">{detail.workId}</dd></div>
            <div><dt>标题</dt><dd>{detail.title}</dd></div>
            <div><dt>类别</dt><dd>{categoryLabel(detail.category)}</dd></div>
            <div><dt>分类</dt><dd>{detail.treeCategory || "未分类"}</dd></div>
            <div><dt>作品类型</dt><dd>{detail.kind}</dd></div>
            <div><dt>文件数</dt><dd>{detail.itemCount}</dd></div>
            <div><dt>总体积</dt><dd>{formatBytes(detail.itemBytes)}</dd></div>
            <div><dt>媒体构成</dt><dd>{workMediaSummary(detail)}</dd></div>
            {isComic && (
              <div>
                <dt>章节结构</dt>
                <dd id="work-meta-chapters">
                  {comic
                    ? `${comic.chapters.length > 1 ? `${comic.chapters.length} 章` : "全一卷"} · ${comic.totalPages} 页 · ${comic.evidence === "chapter_directories" ? "按章节目录标记" : "自然排序"}`
                    : comicLoading ? "正在读取…" : "暂不可用"}
                </dd>
              </div>
            )}
            {hasVideo && (
              <div>
                <dt>视频选集</dt>
                <dd id="work-meta-video">
                  {video
                    ? `${video.total} 集 · ${video.episodes.filter((episode) => episode.progress.saved).length} 集有播放记录`
                    : videoLoading ? "正在读取…" : "暂不可用"}
                </dd>
              </div>
            )}
          </dl>
        </section>

        <section className="v2-metadata-card" aria-labelledby="work-metadata-links-title">
          <div className="v2-eyebrow">RELATIONS · 关联元数据</div>
          <h3 id="work-metadata-links-title">来源、作者、系列与合集</h3>
          <dl className="v2-metadata-list">
            <div>
              <dt>{detail.subject ? subjectRoleLabel(detail.subject.subjectType) : "作者 / 来源"}</dt>
              <dd>
                {detail.subject ? (
                  <Link
                    to={subjectLink(detail.subject.subjectId)}
                    id="work-meta-subject-link"
                    className="v2-meta-link"
                  >
                    {detail.subject.displayName}
                    <ExternalLink size={12} aria-hidden="true" />
                  </Link>
                ) : (
                  <span className="v2-meta-muted">未关联</span>
                )}
              </dd>
            </div>
            <div>
              <dt>系列</dt>
              <dd>
                {detail.series ? (
                  <Link
                    to={seriesLink(detail.series.seriesId)}
                    id="work-meta-series-link"
                    className="v2-meta-link"
                  >
                    {detail.series.title}
                    <ExternalLink size={12} aria-hidden="true" />
                  </Link>
                ) : (
                  <span className="v2-meta-muted">未关联</span>
                )}
              </dd>
            </div>
            <div>
              <dt>所属合集</dt>
              <dd>
                {detail.collections.length > 0 ? (
                  <span className="v2-metadata-link-list">
                    {detail.collections.map((collection) => (
                      <Link
                        key={collection.collectionId}
                        to={collectionLink(collection.collectionId)}
                        id={`work-meta-collection-${collection.collectionId}`}
                        className="v2-meta-link"
                      >
                        {collection.title}
                        <ExternalLink size={12} aria-hidden="true" />
                      </Link>
                    ))}
                  </span>
                ) : (
                  <span className="v2-meta-muted">未关联</span>
                )}
              </dd>
            </div>
            <div>
              <dt>父作品</dt>
              <dd>
                {detail.parent ? (
                  <Link to={workLink(detail.parent.workId)} className="v2-meta-link" id="work-meta-parent-link">
                    {detail.parent.title}
                    <ExternalLink size={12} aria-hidden="true" />
                  </Link>
                ) : (
                  <span className="v2-meta-muted">无</span>
                )}
              </dd>
            </div>
            <div>
              <dt>子作品</dt>
              <dd>
                {detail.children.length > 0 ? (
                  <span className="v2-metadata-link-list">
                    {detail.children.map((child) => (
                      <Link
                        key={child.workId}
                        to={workLink(child.workId)}
                        className="v2-meta-link"
                        id={`work-meta-child-${child.workId}`}
                      >
                        {child.title}
                        <ExternalLink size={12} aria-hidden="true" />
                      </Link>
                    ))}
                  </span>
                ) : (
                  <span className="v2-meta-muted">无</span>
                )}
              </dd>
            </div>
            <div>
              <dt>关系组</dt>
              <dd>
                {detail.relationGroups.length > 0
                  ? detail.relationGroups.map((group) => `${relationTypeLabel(group.type)} · ${group.title || group.groupId}`).join("；")
                  : <span className="v2-meta-muted">无</span>}
              </dd>
            </div>
          </dl>
        </section>
      </div>

    </div>
  );
}

function safeOriginUrl(value?: string): string | null {
  if (!value) return null;
  try {
    const url = new URL(value);
    if (url.protocol !== "http:" && url.protocol !== "https:") return null;
    if (url.username || url.password) return null;
    return url.href;
  } catch {
    return null;
  }
}

function WorkOnlineOrigins({ detail }: { detail: V2WorkDetail }) {
  const isolatedState = useIsolatedPreview();
  const origins = detail.onlineOrigins ?? [];
  if (isolatedState.isolated || origins.length === 0) return null;
  return (
    <section className="v2-detail-section v2-work-online-origins" id="work-online-origins" aria-labelledby="work-online-origins-title">
      <div className="v2-section-head">
        <h2 id="work-online-origins-title">
          <Globe2 size={18} aria-hidden="true" /> 在线来源
        </h2>
        <span>仅已启用来源</span>
      </div>
      <p className="v2-section-note">
        来自已启用在线源的记录，不包含存储位置或凭据。
      </p>
      <div className="v2-online-origin-list">
        {origins.map((origin, index) => {
          const params = new URLSearchParams({ source: origin.sourceId, item: origin.itemId });
          const originUrl = safeOriginUrl(origin.originUrl);
          return (
            <div
              className="v2-online-origin-item"
              key={`${origin.sourceId}:${origin.itemId}:${origin.episodeId}:${index}`}
              data-source-id={origin.sourceId}
            >
              <div className="v2-online-origin-item__copy">
                <b>在线源 {origin.sourceId}</b>
                <span>
                  条目 {origin.itemId}
                  {origin.episodeId ? ` · 分集 ${origin.episodeId}` : ""}
                  {origin.author?.name ? ` · ${origin.author.name}` : ""}
                </span>
              </div>
              <div className="v2-online-origin-item__actions">
                <Link
                  to={`/library/online?${params.toString()}`}
                  id={`work-online-origin-${index}`}
                  className="v2-link-chip"
                >
                  <ArrowUpRight size={14} aria-hidden="true" /> 查看在线条目
                </Link>
                {originUrl && (
                  <a
                    href={originUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="v2-text-btn"
                  >
                    <ExternalLink size={13} aria-hidden="true" /> 原始网页
                  </a>
                )}
              </div>
            </div>
          );
        })}
      </div>
    </section>
  );
}

function WorkExplore({ detail }: { detail: V2WorkDetail }) {
  const hasAny = Boolean(detail.subject || detail.series || detail.collections.length);
  if (!hasAny) return null;
  return (
    <section className="v2-detail-section" aria-labelledby="work-explore-title">
      <div className="v2-section-head">
        <h2 id="work-explore-title">继续探索</h2>
        <span>从当前作品继续探索</span>
      </div>
      <div className="v2-explore-grid">
        {detail.subject && (
          <Link to={subjectLink(detail.subject.subjectId)} id="work-explore-subject" className="v2-explore-card">
            <span className="v2-explore-card__icon" aria-hidden="true"><User size={18} /></span>
            <span>
              <em>{subjectRoleLabel(detail.subject.subjectType)}</em>
              <b>{detail.subject.displayName}</b>
            </span>
            <ArrowRight size={15} aria-hidden="true" />
          </Link>
        )}
        {detail.series && (
          <Link to={seriesLink(detail.series.seriesId)} id="work-explore-series" className="v2-explore-card">
            <span className="v2-explore-card__icon" aria-hidden="true"><Layers size={18} /></span>
            <span>
              <em>系列</em>
              <b>{detail.series.title}</b>
            </span>
            <ArrowRight size={15} aria-hidden="true" />
          </Link>
        )}
        {detail.collections.map((collection) => (
          <Link
            key={collection.collectionId}
            to={collectionLink(collection.collectionId)}
            id={`work-explore-collection-${collection.collectionId}`}
            className="v2-explore-card"
          >
            <span className="v2-explore-card__icon" aria-hidden="true"><FolderOpen size={18} /></span>
            <span>
              <em>合集</em>
              <b>{collection.title}</b>
            </span>
            <ArrowRight size={15} aria-hidden="true" />
          </Link>
        ))}
      </div>
    </section>
  );
}

function WorkRelations({ detail }: { detail: V2WorkDetail }) {
  const hasRelations = Boolean(detail.parent || detail.children.length || detail.relationGroups.length);
  if (!hasRelations) return null;
  return (
    <section className="v2-detail-section" aria-labelledby="work-relations-title">
      <div className="v2-section-head">
        <h2 id="work-relations-title">关联作品与分组</h2>
        <span>关联</span>
      </div>

      {detail.parent && (
        <div className="v2-relation-block">
          <h3>父作品</h3>
          <ul className="v2-ref-list">
            <WorkRefRow work={detail.parent} />
          </ul>
        </div>
      )}

      {detail.children.length > 0 && (
        <div className="v2-relation-block">
          <h3>子作品（{detail.children.length}）</h3>
          <ul className="v2-ref-list">
            {detail.children.map((child) => <WorkRefRow key={child.workId} work={child} />)}
          </ul>
        </div>
      )}

      {detail.relationGroups.map((group) => (
        <div className="v2-relation-block" key={`${group.type}-${group.groupId}`}>
          <h3>
            {relationTypeLabel(group.type)} · {group.title || group.groupId}
            {group.role ? <span className="v2-pill v2-pill--muted">{group.role}</span> : null}
          </h3>
          <ul className="v2-relation-members">
            {group.members.map((member) => (
              <li key={member.workId}>
                {member.workId === detail.workId ? (
                  <span className="v2-relation-current">
                    {member.title} <em>当前作品</em>
                  </span>
                ) : (
                  <Link to={workLink(member.workId)} id={`relation-${member.workId}`} className="v2-meta-link" state={{ v2Return: true }}>
                    {member.title}
                    {member.role ? <em> · {member.role}</em> : null}
                    <ExternalLink size={12} aria-hidden="true" />
                  </Link>
                )}
              </li>
            ))}
          </ul>
        </div>
      ))}
    </section>
  );
}
