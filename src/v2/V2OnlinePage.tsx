import { usePublicAdmin } from "@/admin/usePublicAdmin";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type MouseEvent,
} from "react";
import { Link, useSearchParams } from "react-router";
import {
  AlertCircle,
  ArrowUpRight,
  Check,
  ChevronLeft,
  ChevronRight,
  Cloud,
  Download,
  ExternalLink,
  Eye,
  FolderOpen,
  Globe2,
  Info,
  LoaderCircle,
  Play,
  RefreshCw,
  RotateCcw,
  Search,
  SlidersHorizontal,
  UserRound,
  X,
  ZoomIn,
} from "lucide-react";
import { APIResponseError, type V2LocalLibrary } from "@91/client";
import { client } from "@/client";
import { useIsolatedPreview } from "@/lib/isolatedPreview";
import { VideoPlayer } from "@/components/VideoPlayer";
import {
  ONLINE_SOURCES_CHANGED_EVENT,
  activeMultiFilterValues,
  boardScopeForSearch,
  cancelOnlineDetailJob,
  clearOnlineSearchFilters,
  fetchOnlineCategory,
  fetchOnlineDetail,
  fetchOnlineHome,
  fetchOnlinePlay,
  fetchOnlineSearch,
  fetchOnlineSources,
  invalidateOnlineDetail,
  onlineAuthorHref,
  readOnlineSearchFilterValues,
  toggleMultiFilterValue,
  withOnlineSearchFilter,
  type OnlineContentBlock,
  type OnlineDetail,
  type OnlineDetailJob,
  type OnlineEpisode,
  type OnlineHome,
  type OnlineItem,
  type OnlineList,
  type OnlineSearchCatalog,
  type OnlineSearchFilter,
  type OnlineSourceInfo,
} from "@/data/onlineSources";
import { usePageTitle } from "./hooks";
import { scheduleScrollRestore } from "./navigationMemory";
import {
  OnlineDownloadPanel,
  type OnlineDownloadPhase,
  type OnlineDownloadTarget,
} from "./OnlineDownloadPanel";
import { EmptyState, PageLoading, V2Dialog } from "./shared";

const ALL_SOURCES = "";

type SourceScopedItem = {
  sourceId: string;
  sourceName: string;
  item: OnlineItem;
};

type SourceLoadError = {
  sourceId: string;
  sourceName: string;
  message: string;
};

type AllSourcesResult = {
  items: SourceScopedItem[];
  errors: SourceLoadError[];
  skippedSearch: string[];
  truncatedSources: string[];
};

type DownloadTarget = OnlineDownloadTarget;
type DownloadPhase = OnlineDownloadPhase;

type PreviewTarget = {
  sourceId: string;
  sourceName: string;
  item: OnlineItem;
};

const BADGE_LABELS: Record<string, string> = {
  "chinese-subtitle": "中文字幕",
  "english-subtitle": "英文字幕",
  "uncensored-leak": "无码流出",
};

function safeExternalUrl(value?: string): string | null {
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

function safePreviewUrl(value?: string): string | null {
  if (!value) return null;
  if (value.startsWith("/") && !value.startsWith("//")) return value;
  return safeExternalUrl(value);
}

function safeLocalHref(value?: string): string | null {
  if (!value?.startsWith("/") || value.startsWith("//")) return null;
  try {
    const url = new URL(value, "http://localhost");
    if (url.origin !== "http://localhost") return null;
    if (url.pathname.startsWith("/library/") || url.pathname.startsWith("/video/")) {
      return `${url.pathname}${url.search}${url.hash}`;
    }
    return null;
  } catch {
    return null;
  }
}

function onlineErrorText(error: unknown, fallback = "加载失败，请稍后重试"): string {
  if (error instanceof APIResponseError) {
    return error.message?.trim() || `请求失败（HTTP ${error.status}）`;
  }
  if (error instanceof Error && error.message.trim()) return error.message.trim();
  return fallback;
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

function parsePage(value: string | null): number {
  const parsed = Number.parseInt(value ?? "", 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

function formatDuration(seconds?: number): string {
  if (seconds === undefined || !Number.isSafeInteger(seconds) || seconds <= 0) return "";
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  const rest = seconds % 60;
  return hours > 0
    ? `${hours}:${String(minutes).padStart(2, "0")}:${String(rest).padStart(2, "0")}`
    : `${minutes}:${String(rest).padStart(2, "0")}`;
}

function detailEpisodes(detail: OnlineDetail | null): OnlineEpisode[] {
  if (!detail) return [];
  const seen = new Set<string>();
  const episodes: OnlineEpisode[] = [];
  for (const group of detail.groups ?? []) {
    for (const episode of group.episodes ?? []) {
      if (!episode?.id || seen.has(episode.id)) continue;
      seen.add(episode.id);
      episodes.push(episode);
    }
  }
  return episodes;
}

function firstEpisodeId(detail: OnlineDetail | null): string {
  return detailEpisodes(detail)[0]?.id ?? "";
}

function episodeTitle(itemTitle: string, episode: OnlineEpisode, episodeCount: number): string {
  return episodeCount > 1 && episode.name ? `${itemTitle} · ${episode.name}` : itemTitle;
}

function sourceQueryString(params: URLSearchParams): string {
  const next = new URLSearchParams(params);
  next.delete("item");
  const text = next.toString();
  return text ? `?${text}` : "";
}

function catalogTime(value: number): string {
  return value > 0
    ? new Date(value * 1000).toLocaleString("zh-CN", { hour12: false })
    : "尚未完成";
}

function normalizeOnlineList(payload: OnlineList, fallbackPage: number): OnlineList {
  return {
    ...payload,
    items: Array.isArray(payload.items) ? payload.items : [],
    page: payload.page > 0 ? payload.page : fallbackPage,
    pageCount: payload.pageCount > 0 ? payload.pageCount : 1,
  };
}

function OnlinePostContent({
  blocks,
  episodes,
  activeEpisodeId,
  play,
  playLoading,
  poster,
  title,
  itemHref,
  onPlay,
  onSelectEpisode,
  onZoomImage,
}: {
  blocks: OnlineContentBlock[];
  episodes: OnlineEpisode[];
  activeEpisodeId: string;
  play: { sessionId: string; url: string; title: string } | null;
  playLoading: boolean;
  poster: string;
  title: string;
  itemHref: (itemId: string) => string;
  onPlay: (episodeId: string) => void;
  onSelectEpisode: (episodeId: string) => void;
  onZoomImage: (url: string, alt: string, trigger: HTMLElement) => void;
}) {
  return (
    <div className="v2-online-post-content" id="online-post-content">
      {blocks.map((block, blockIndex) => {
        if (block.type === "paragraph" || block.type === "quote") {
          const runs = block.runs.map((run, runIndex) => {
            const key = `${blockIndex}-${runIndex}`;
            const postId = run.postId;
            if (postId) {
              return (
                <Link key={key} className="v2-online-post-link" to={itemHref(postId)}>
                  {run.text}
                </Link>
              );
            }
            const externalUrl = safeExternalUrl(run.url);
            if (externalUrl) {
              return (
                <a key={key} href={externalUrl} target="_blank" rel="noopener noreferrer">
                  {run.text}
                </a>
              );
            }
            return <span key={key}>{run.text}</span>;
          });
          return block.type === "quote" ? (
            <blockquote key={blockIndex} className="v2-online-post-quote">{runs}</blockquote>
          ) : (
            <p key={blockIndex} className="v2-online-post-paragraph">{runs}</p>
          );
        }
        if (block.type === "image") {
          const alt = block.alt ?? "";
          const openImage = (event: MouseEvent<HTMLButtonElement>) =>
            onZoomImage(block.url, alt, event.currentTarget);
          return (
            <figure key={blockIndex} className="v2-online-post-image">
              {block.postId ? (
                <Link
                  className="v2-online-post-image__action"
                  aria-label={`打开帖子：${alt || block.postId}`}
                  to={itemHref(block.postId)}
                >
                  <img src={block.url} alt={alt} loading="lazy" decoding="async" />
                </Link>
              ) : (
                <button
                  type="button"
                  className="v2-online-post-image__action"
                  aria-label={`放大图片：${alt || "图片"}`}
                  onClick={openImage}
                >
                  <img src={block.url} alt={alt} loading="lazy" decoding="async" />
                </button>
              )}
              <button
                type="button"
                className="v2-online-post-image__zoom"
                aria-label={`放大图片：${alt || "图片"}`}
                title="放大图片"
                id={`online-post-image-zoom-${blockIndex}`}
                onClick={openImage}
              >
                <ZoomIn size={16} aria-hidden="true" />
              </button>
            </figure>
          );
        }
        if (block.type === "divider") {
          return <hr key={blockIndex} className="v2-online-post-divider" />;
        }
        if (block.type !== "video") return null;
        const episode = episodes.find((entry) => entry.id === block.episodeId);
        if (!episode) {
          return (
            <p key={blockIndex} className="v2-online-note" role="status">
              视频暂无可播放集数
            </p>
          );
        }
        const firstBlockIndex = blocks.findIndex(
          (candidate) => candidate.type === "video" && candidate.episodeId === episode.id,
        );
        if (episode.id === activeEpisodeId && firstBlockIndex !== blockIndex) {
          return (
            <p key={blockIndex} className="v2-online-note" role="status">
              该视频集已在正文其他位置显示
            </p>
          );
        }
        const active = episode.id === activeEpisodeId;
        if (active && play) {
          return (
            <div key={blockIndex} className="v2-online-player" id={`online-post-video-${episode.id}`}>
              <VideoPlayer
                key={play.sessionId}
                src={play.url}
                poster={poster}
                title={play.title || `${title} · ${episode.name}`}
              />
            </div>
          );
        }
        return (
          <button
            key={blockIndex}
            type="button"
            className="v2-online-post-video-launch"
            id={`online-post-video-launch-${blockIndex}`}
            onClick={() => {
              if (!active) onSelectEpisode(episode.id);
              onPlay(episode.id);
            }}
            disabled={playLoading}
            aria-label={`播放：${episode.name}`}
          >
            {poster && <img src={poster} alt="" loading="lazy" decoding="async" />}
            <span className="v2-online-player__placeholder-overlay" />
            <span className="v2-online-post-video-action">
              {playLoading ? (
                <LoaderCircle size={26} className="v2-spin" aria-hidden="true" />
              ) : (
                <Play size={26} fill="currentColor" aria-hidden="true" />
              )}
              <b>{episode.name}</b>
            </span>
          </button>
        );
      })}
    </div>
  );
}

function V2OnlinePageContent() {
  usePageTitle("在线源");
  const scope = usePublicAdmin();
  const isAdmin = Boolean(scope);
  const [searchParams, setSearchParams] = useSearchParams();
  const sourceParam = searchParams.get("source") ?? "";
  const itemParam = searchParams.get("item") ?? "";
  const queryParam = (searchParams.get("q") ?? "").trim();
  const categoryParam = searchParams.get("category") ?? "";
  const pageParam = parsePage(searchParams.get("page"));
  const filterQuery = useMemo(() => {
    const next = new URLSearchParams();
    for (const [key, value] of searchParams) {
      if (key.startsWith("f.")) next.set(key, value);
    }
    return next.toString();
  }, [searchParams]);

  const [sources, setSources] = useState<OnlineSourceInfo[]>([]);
  const [sourcesLoading, setSourcesLoading] = useState(true);
  const [sourcesError, setSourcesError] = useState<string | null>(null);
  const [sourcesReload, setSourcesReload] = useState(0);
  const [refreshNonce, setRefreshNonce] = useState(0);

  const [keywordDraft, setKeywordDraft] = useState(queryParam);
  const [home, setHome] = useState<OnlineHome | null>(null);
  const [homeLoading, setHomeLoading] = useState(false);
  const [homeError, setHomeError] = useState<string | null>(null);
  const [homeReload, setHomeReload] = useState(0);

  const [list, setList] = useState<OnlineList | null>(null);
  const [allResult, setAllResult] = useState<AllSourcesResult | null>(null);
  const [listLoading, setListLoading] = useState(false);
  const [listError, setListError] = useState<string | null>(null);
  const [listNotice, setListNotice] = useState("");
  const [searchAuto, setSearchAuto] = useState(false);
  const [searchRound, setSearchRound] = useState(0);
  const [searchNotice, setSearchNotice] = useState("");
  const searchAutoRef = useRef(false);
  const [expandedImage, setExpandedImage] = useState<{ url: string; alt: string } | null>(null);
  const imageTriggerRef = useRef<HTMLElement | null>(null);

  const [detail, setDetail] = useState<OnlineDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [detailJob, setDetailJob] = useState<OnlineDetailJob | null>(null);
  const [detailCancelLoading, setDetailCancelLoading] = useState(false);
  const [detailHint, setDetailHint] = useState("");
  const [detailNonce, setDetailNonce] = useState(0);
  const detailAbortRef = useRef<AbortController | null>(null);
  const detailHintRef = useRef("");

  const [episodeId, setEpisodeId] = useState("");
  const [play, setPlay] = useState<{ sessionId: string; url: string; title: string } | null>(null);
  const [playLoading, setPlayLoading] = useState(false);
  const [playError, setPlayError] = useState("");
  const playVersionRef = useRef(0);

  const [preview, setPreview] = useState<PreviewTarget | null>(null);
  const [previewError, setPreviewError] = useState("");
  const previewReturnFocusRef = useRef("");
  const previewScrollRef = useRef<number | null>(null);
  const standaloneReturnRef = useRef<{ scrollY: number; focusId: string } | null>(null);

  const [downloadTarget, setDownloadTarget] = useState<DownloadTarget | null>(null);
  const [downloadPhase, setDownloadPhase] = useState<DownloadPhase>("confirm");
  const [standaloneDownload, setStandaloneDownload] = useState<DownloadTarget | null>(null);
  const [standalonePhase, setStandalonePhase] = useState<DownloadPhase>("confirm");
  const [cardDownloading, setCardDownloading] = useState("");
  const [actionMessage, setActionMessage] = useState<{ kind: "error" | "info"; text: string } | null>(null);
  const [localLibrary, setLocalLibrary] = useState<V2LocalLibrary | null>(null);
  const cardDownloadVersionRef = useRef(0);

  useEffect(() => {
    let cancelled = false;
    client.v2.localLibrary().then(
      (payload) => { if (!cancelled) setLocalLibrary(payload); },
      () => { if (!cancelled) setLocalLibrary(null); },
    );
    return () => { cancelled = true; };
  }, [refreshNonce]);

  useEffect(() => {
    setKeywordDraft(queryParam);
  }, [queryParam]);

  // Source list refresh: admin changes and tab focus/visibility re-read the
  // mounted sources so disabled/removed sources disappear without reload.
  useEffect(() => {
    const controller = new AbortController();
    setSourcesLoading(true);
    setSourcesError(null);
    fetchOnlineSources(controller.signal)
      .then((payload) => {
        if (controller.signal.aborted) return;
        setSources(payload);
        setSourcesLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted || isAbortError(error)) return;
        setSourcesError(onlineErrorText(error, "在线源列表加载失败"));
        setSourcesLoading(false);
      });
    return () => controller.abort();
  }, [sourcesReload]);

  useEffect(() => {
    const refresh = () => setSourcesReload((value) => value + 1);
    const onVisibility = () => {
      if (document.visibilityState === "visible") refresh();
    };
    window.addEventListener(ONLINE_SOURCES_CHANGED_EVENT, refresh);
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.removeEventListener(ONLINE_SOURCES_CHANGED_EVENT, refresh);
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, []);

  const selectedSource = useMemo(
    () => (sourceParam ? sources.find((entry) => entry.id === sourceParam) ?? null : null),
    [sourceParam, sources],
  );
  const isAllSources = !sourceParam;

  // Drop a stale selection after a source was disabled or deleted.
  useEffect(() => {
    if (sourcesLoading || sourcesError || !sourceParam) return;
    if (sources.some((entry) => entry.id === sourceParam)) return;
    const next = new URLSearchParams(searchParams);
    next.delete("source");
    next.delete("item");
    next.delete("category");
    next.delete("page");
    setSearchParams(next, { replace: true });
  }, [searchParams, setSearchParams, sourceParam, sources, sourcesError, sourcesLoading]);

  // Home metadata for the selected source (categories and search capability).
  useEffect(() => {
    if (!selectedSource) {
      setHome(null);
      setHomeLoading(false);
      setHomeError(null);
      return;
    }
    const controller = new AbortController();
    setHomeLoading(true);
    setHomeError(null);
    fetchOnlineHome(selectedSource.id, controller.signal)
      .then((payload) => {
        if (controller.signal.aborted) return;
        setHome(payload);
        setHomeLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted || isAbortError(error)) return;
        setHome(null);
        setHomeError(onlineErrorText(error, "来源首页加载失败"));
        setHomeLoading(false);
      });
    return () => controller.abort();
  }, [selectedSource, homeReload]);

  const activeCategoryId = useMemo(() => {
    if (!home) return "";
    const categories = home.categories ?? [];
    if (categoryParam && categories.some((entry) => entry.id === categoryParam)) {
      return categoryParam;
    }
    return categories[0]?.id ?? "";
  }, [categoryParam, home]);

  const searchFilters = useMemo<OnlineSearchFilter[]>(
    () => home?.searchFilters ?? [],
    [home],
  );
  const activeSearchFilters = useMemo(
    () => readOnlineSearchFilterValues(new URLSearchParams(filterQuery), searchFilters),
    [filterQuery, searchFilters],
  );

  const updateParams = useCallback(
    (patch: Record<string, string | null>, replace = false, clearSearchFilters = false) => {
      setSearchParams((current) => {
        const next = clearSearchFilters ? clearOnlineSearchFilters(current) : new URLSearchParams(current);
        for (const [key, value] of Object.entries(patch)) {
          if (value === null || value === "") next.delete(key);
          else next.set(key, value);
        }
        return next;
      }, { replace });
    },
    [setSearchParams],
  );

  // Single-source list: category browse, keyword search with source filters, or
  // bounded automatic continuation (5 requests per round, 1.5s apart).
  useEffect(() => {
    if (!selectedSource || !home) {
      if (!selectedSource) {
        setList(null);
        setListError(null);
        setListLoading(false);
        setListNotice("");
        setSearchAuto(false);
        setSearchNotice("");
      }
      return;
    }
    const controller = new AbortController();
    const autoSearch = Boolean(queryParam) && home.searchEnabled !== false;
    searchAutoRef.current = autoSearch;
    setSearchAuto(autoSearch);
    setSearchRound(0);
    setSearchNotice("");
    setListError(null);
    setListNotice("");
    setListLoading(true);
    const run = async (): Promise<void> => {
      if (queryParam) {
        if (home.searchEnabled === false) {
          setList({ page: 1, pageCount: 1, items: [] });
          setListNotice("该来源未启用搜索，请清除关键词后按分类浏览。");
          return;
        }
        if (!autoSearch) return;
        let scanned = -1;
        let refresh = false;
        for (let round = 0; round < 5; round += 1) {
          setSearchRound(round + 1);
          setListLoading(true);
          const payload = await fetchOnlineSearch(
            selectedSource.id,
            queryParam,
            pageParam,
            activeSearchFilters,
            controller.signal,
            refresh,
          );
          if (controller.signal.aborted) return;
          setList(normalizeOnlineList(payload, pageParam));
          setListLoading(false);
          const served = payload.page;
          if (served > 0 && served !== pageParam) {
            updateParams({ page: served === 1 ? null : String(served) }, true);
            return;
          }
          if (!searchAutoRef.current) {
            setSearchNotice("已手动暂停自动续查；进行中的请求会保存进度后停止。");
            return;
          }
          if (payload.searchCatalog) {
            if (!payload.searchCatalog.maintenanceNeeded) return;
            if (refresh && payload.searchCatalog.boards.some((board) => board.error)) {
              setSearchNotice("部分板块维护已暂停；本地结果仍可读取，可稍后手动继续。");
              return;
            }
            refresh = true;
          } else {
            if (!payload.searchProgress) return;
            if (payload.searchProgress.scannedPages <= scanned) {
              setSearchNotice("扫描未推进，已暂停；可稍后继续，不会跳过未读取的列表页。");
              return;
            }
            scanned = payload.searchProgress.scannedPages;
          }
          if (round === 4) {
            setSearchNotice(payload.searchCatalog
              ? "本轮已达 5 次请求，本地目录已保留，可继续维护。"
              : "本轮已达 5 次请求，进度已保留，可继续搜索。");
            return;
          }
          await new Promise<void>((resolve) => {
            const timer = window.setTimeout(done, 1500);
            function done() {
              window.clearTimeout(timer);
              controller.signal.removeEventListener("abort", done);
              resolve();
            }
            controller.signal.addEventListener("abort", done, { once: true });
          });
          if (controller.signal.aborted || !searchAutoRef.current) return;
          if (document.visibilityState === "hidden") {
            setSearchNotice("页面已转入后台，自动续查已暂停，进度已保留。");
            return;
          }
        }
        return;
      }
      if (!activeCategoryId) {
        setList({ page: 1, pageCount: 1, items: [] });
        setListNotice("该来源未提供可浏览的分类。");
        return;
      }
      const payload = await fetchOnlineCategory(selectedSource.id, activeCategoryId, pageParam, controller.signal);
      if (controller.signal.aborted) return;
      setList(normalizeOnlineList(payload, pageParam));
    };
    void run()
      .catch((error: unknown) => {
        if (controller.signal.aborted || isAbortError(error)) return;
        setList(null);
        setListError(onlineErrorText(error, "在线列表加载失败"));
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setListLoading(false);
          setSearchAuto(false);
        }
      });
    return () => controller.abort();
  }, [activeCategoryId, activeSearchFilters, home, pageParam, queryParam, refreshNonce, selectedSource, updateParams]);

  // All-source view: each source contributes its first category page, or its
  // search result page for the current keyword. Partial failures stay visible
  // per source instead of hiding the sources that succeeded.
  useEffect(() => {
    if (!isAllSources) {
      setAllResult(null);
      return;
    }
    if ((sourcesLoading && sources.length === 0) || sourcesError || sources.length === 0) {
      setAllResult(null);
      setListLoading(false);
      setListError(null);
      setListNotice("");
      return;
    }
    const controller = new AbortController();
    setListLoading(true);
    setListError(null);
    setListNotice("");
    const run = async (): Promise<AllSourcesResult> => {
      const homeResults = await Promise.allSettled(
        sources.map((source) => fetchOnlineHome(source.id, controller.signal)),
      );
      if (controller.signal.aborted) throw new DOMException("The operation was aborted", "AbortError");
      const errors: SourceLoadError[] = [];
      const skippedSearch: string[] = [];
      const truncatedSources: string[] = [];
      const jobs: Promise<{ source: OnlineSourceInfo; items: OnlineItem[]; truncated: boolean } | null>[] = [];
      sources.forEach((source, index) => {
        const homeResult = homeResults[index];
        if (homeResult.status === "rejected") {
          if (!isAbortError(homeResult.reason)) {
            errors.push({
              sourceId: source.id,
              sourceName: source.name,
              message: onlineErrorText(homeResult.reason, "来源首页加载失败"),
            });
          }
          jobs.push(Promise.resolve(null));
          return;
        }
        const sourceHome = homeResult.value;
        if (queryParam) {
          if (sourceHome.searchEnabled === false) {
            skippedSearch.push(source.name);
            jobs.push(Promise.resolve(null));
            return;
          }
          jobs.push(
            fetchOnlineSearch(source.id, queryParam, 1, {}, controller.signal).then((payload) => ({
              source,
              items: Array.isArray(payload.items) ? payload.items : [],
              truncated: payload.hasMore === true || (payload.pageCount ?? 1) > 1,
            })),
          );
          return;
        }
        const category = sourceHome.categories?.[0];
        if (!category) {
          errors.push({
            sourceId: source.id,
            sourceName: source.name,
            message: "该来源未提供可浏览的分类",
          });
          jobs.push(Promise.resolve(null));
          return;
        }
        jobs.push(
          fetchOnlineCategory(source.id, category.id, 1, controller.signal).then((payload) => ({
            source,
            items: Array.isArray(payload.items) ? payload.items : [],
            truncated: payload.hasMore === true || (payload.pageCount ?? 1) > 1,
          })),
        );
      });
      const settled = await Promise.allSettled(jobs);
      if (controller.signal.aborted) throw new DOMException("The operation was aborted", "AbortError");
      const items: SourceScopedItem[] = [];
      settled.forEach((result, index) => {
        const source = sources[index];
        if (result.status === "rejected") {
          if (!isAbortError(result.reason)) {
            errors.push({
              sourceId: source.id,
              sourceName: source.name,
              message: onlineErrorText(result.reason, "列表加载失败"),
            });
          }
          return;
        }
        const value = result.value;
        if (!value) return;
        if (value.truncated) truncatedSources.push(source.name);
        for (const item of value.items) {
          items.push({ sourceId: value.source.id, sourceName: value.source.name, item });
        }
      });
      return { items, errors, skippedSearch, truncatedSources };
    };
    run()
      .then((result) => {
        if (controller.signal.aborted) return;
        setAllResult(result);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted || isAbortError(error)) return;
        setAllResult(null);
        setListError(onlineErrorText(error, "在线列表加载失败"));
      })
      .finally(() => {
        if (!controller.signal.aborted) setListLoading(false);
      });
    return () => controller.abort();
  }, [isAllSources, queryParam, refreshNonce, sources, sourcesError, sourcesLoading]);

  const detailSourceId = selectedSource?.id ?? "";
  const detailOpen = Boolean(detailSourceId && itemParam && selectedSource);
  const detailKey = `${detailSourceId}:${itemParam}`;

  // Reset per-item detail and download state when the selected item changes or
  // the detail dialog closes.
  useEffect(() => {
    playVersionRef.current += 1;
    setDetail(null);
    setDetailError(null);
    setDetailJob(null);
    setDetailCancelLoading(false);
    setEpisodeId("");
    setPlay(null);
    setPlayError("");
    setPlayLoading(false);
    setDetailHint(detailHintRef.current);
    detailHintRef.current = "";
    setDownloadTarget(null);
    setDownloadPhase("confirm");
    setExpandedImage(null);
  }, [detailKey]);

  useEffect(() => {
    if (detailOpen) return;
    detailAbortRef.current?.abort();
    detailAbortRef.current = null;
    setDetail(null);
    setDetailLoading(false);
    setDetailError(null);
    setDetailJob(null);
    setDetailCancelLoading(false);
    setEpisodeId("");
    setPlay(null);
    setPlayError("");
    setPlayLoading(false);
    setDownloadTarget(null);
    setDownloadPhase("confirm");
    setExpandedImage(null);
  }, [detailOpen]);

  useEffect(() => {
    if (!expandedImage) return;
    const handleKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") setExpandedImage(null);
    };
    window.addEventListener("keydown", handleKey);
    return () => window.removeEventListener("keydown", handleKey);
  }, [expandedImage]);

  // Detail fetch always bypasses the legacy detail cache so download markers
  // are re-admitted by the server after hidden/deleted/account changes.
  useEffect(() => {
    if (!detailOpen || !detailSourceId || !itemParam) return;
    const controller = new AbortController();
    detailAbortRef.current = controller;
    invalidateOnlineDetail(detailSourceId, itemParam);
    setDetailLoading(true);
    setDetailError(null);
    setDetailJob(null);
    setDetailCancelLoading(false);
    setDetail(null);
    setPlay(null);
    setPlayError("");
    setPlayLoading(false);
    setEpisodeId("");
    fetchOnlineDetail(detailSourceId, itemParam, controller.signal, (job) => {
      if (!controller.signal.aborted) setDetailJob(job);
    })
      .then((payload) => {
        if (controller.signal.aborted) return;
        setDetail(payload);
        setEpisodeId((current) => {
          const episodes = detailEpisodes(payload);
          return current && episodes.some((episode) => episode.id === current)
            ? current
            : firstEpisodeId(payload);
        });
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted || isAbortError(error)) return;
        setDetailError(onlineErrorText(error, "详情加载失败"));
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setDetailLoading(false);
          if (detailAbortRef.current === controller) detailAbortRef.current = null;
        }
      });
    return () => {
      controller.abort();
      if (detailAbortRef.current === controller) detailAbortRef.current = null;
    };
  }, [detailNonce, detailOpen, detailSourceId, itemParam]);

  const episodes = useMemo(() => detailEpisodes(detail), [detail]);
  const activeEpisode = episodes.find((episode) => episode.id === episodeId) ?? episodes[0] ?? null;

  const refreshOnlineData = useCallback(() => {
    if (detailSourceId && itemParam) invalidateOnlineDetail(detailSourceId, itemParam);
    setRefreshNonce((value) => value + 1);
    setDetailNonce((value) => value + 1);
  }, [detailSourceId, itemParam]);

  const openDetail = useCallback(
    (sourceId: string, itemId: string, hint = "") => {
      setPreview(null);
      setPreviewError("");
      setActionMessage(null);
      detailHintRef.current = hint;
      setDetailHint(hint);
      updateParams({ source: sourceId, item: itemId });
    },
    [updateParams],
  );

  const closeDetail = useCallback(() => {
    if (downloadTarget && downloadPhase === "progress") return;
    if (downloadTarget) {
      setDownloadTarget(null);
      setDownloadPhase("confirm");
      return;
    }
    detailAbortRef.current?.abort();
    setExpandedImage(null);
    updateParams({ item: null }, true);
  }, [downloadPhase, downloadTarget, updateParams]);

  const selectSource = useCallback(
    (sourceId: string) => {
      setActionMessage(null);
      setPreview(null);
      setDownloadTarget(null);
      setExpandedImage(null);
      updateParams({
        source: sourceId || null,
        item: null,
        category: null,
        q: null,
        page: null,
      }, false, true);
    },
    [updateParams],
  );

  const selectCategory = useCallback(
    (categoryId: string) => {
      updateParams({
        category: categoryId || null,
        page: null,
        item: null,
      });
    },
    [updateParams],
  );

  const setSearchFilter = (key: string, value: string | null) => {
    setSearchParams((current) => withOnlineSearchFilter(current, key, value));
  };

  const submitSearch = (event: FormEvent) => {
    event.preventDefault();
    const keyword = keywordDraft.trim();
    if (selectedSource && home?.searchEnabled === false) return;
    setActionMessage(null);
    const scope = boardScopeForSearch(searchFilters, activeSearchFilters, categoryParam);
    updateParams({
      q: keyword || null,
      page: null,
      category: null,
      item: null,
      ...(scope ? { [`f.${scope.key}`]: scope.value } : {}),
    });
  };

  const clearSearch = () => {
    setKeywordDraft("");
    updateParams({ q: null, page: null, item: null }, false, true);
  };

  const toggleContinueSearch = () => {
    if (searchAuto) {
      searchAutoRef.current = false;
      setSearchAuto(false);
      setSearchNotice(list?.searchCatalog
        ? "已手动暂停目录维护；进行中的请求会保存进度后停止，本地结果仍可读取。"
        : "已手动暂停自动续查；进行中的请求会保存进度后停止。");
    } else {
      setSearchNotice("");
      setRefreshNonce((value) => value + 1);
    }
  };

  const onlineItemHref = useCallback(
    (sourceId: string, itemId: string) => {
      const next = new URLSearchParams(searchParams);
      next.set("source", sourceId);
      next.set("item", itemId);
      return `/library/online?${next.toString()}`;
    },
    [searchParams],
  );

  const changePage = (nextPage: number) => {
    const maximum = Math.max(1, list?.pageCount ?? 1);
    const bounded = Math.min(Math.max(1, nextPage), maximum);
    if (bounded === pageParam) return;
    updateParams({ page: bounded === 1 ? null : String(bounded) });
    window.requestAnimationFrame(() => {
      document.getElementById("online-results")?.scrollIntoView({ block: "start" });
    });
  };

  const cancelDetailJob = async () => {
    if (!detailJob || detailCancelLoading) return;
    const job = detailJob;
    setDetailCancelLoading(true);
    try {
      const next = await cancelOnlineDetailJob(job.id);
      setDetailJob(next);
      if (next.state === "canceled" || next.state === "failed") {
        detailAbortRef.current?.abort();
        setDetailError(next.error || (next.state === "canceled" ? "详情任务已取消" : "详情加载失败"));
        setDetailLoading(false);
      }
    } catch (error) {
      setDetailError(onlineErrorText(error, "取消详情任务失败"));
    } finally {
      setDetailCancelLoading(false);
    }
  };

  const startPlay = async (requestedId: string) => {
    if (!detail || !detailSourceId || !requestedId || playLoading) return;
    const version = ++playVersionRef.current;
    setEpisodeId(requestedId);
    setPlayLoading(true);
    setPlayError("");
    try {
      const payload = await fetchOnlinePlay(detailSourceId, requestedId);
      if (version !== playVersionRef.current) return;
      if (!payload?.url || !payload.sessionId) throw new Error("播放地址无效");
      setPlay({
        sessionId: payload.sessionId,
        url: payload.url,
        title: payload.title || detail.title,
      });
    } catch (error) {
      if (version !== playVersionRef.current) return;
      setPlay(null);
      setPlayError(onlineErrorText(error, "播放地址加载失败"));
    } finally {
      if (version === playVersionRef.current) setPlayLoading(false);
    }
  };

  const openDownloadPanel = (target: DownloadTarget) => {
    if (!isAdmin) return;
    setActionMessage(null);
    setDownloadPhase("confirm");
    setDownloadTarget(target);
  };

  const openStandaloneDownload = (target: DownloadTarget) => {
    if (!isAdmin) return;
    setStandalonePhase("confirm");
    setStandaloneDownload(target);
  };

  const startCardDownload = async (source: OnlineSourceInfo, item: OnlineItem) => {
    if (!isAdmin || cardDownloading) return;
    const key = `${source.id}:${item.id}`;
    const version = ++cardDownloadVersionRef.current;
    setCardDownloading(key);
    setActionMessage(null);
    invalidateOnlineDetail(source.id, item.id);
    try {
      const payload = await fetchOnlineDetail(source.id, item.id);
      if (version !== cardDownloadVersionRef.current) return;
      const found = detailEpisodes(payload);
      if (found.length === 0) {
        setActionMessage({ kind: "error", text: "该条目暂无可下载的分集。" });
        return;
      }
      if (found.length > 1) {
        openDetail(source.id, item.id, "该条目有多个分集，请在下方选择要下载的分集。");
        return;
      }
      const episode = found[0];
      openStandaloneDownload({
        sourceId: source.id,
        sourceName: source.name,
        itemId: payload.id || item.id,
        itemTitle: payload.title || item.title,
        episodeId: episode.id,
        episodeName: episode.name,
        title: episodeTitle(payload.title || item.title, episode, found.length),
        cover: payload.cover || item.cover,
        originUrl: payload.originUrl,
        author: payload.author,
      });
    } catch (error) {
      if (version !== cardDownloadVersionRef.current) return;
      setActionMessage({ kind: "error", text: onlineErrorText(error, "读取条目分集失败") });
    } finally {
      if (version === cardDownloadVersionRef.current) setCardDownloading("");
    }
  };

  useLayoutEffect(() => {
    setDownloadTarget(null);
    setStandaloneDownload(null);
    setCardDownloading("");
    return () => { cardDownloadVersionRef.current += 1; };
  }, [scope]);

  const handleDetailDialogClose = () => {
    if (expandedImage) {
      setExpandedImage(null);
      return;
    }
    if (downloadTarget && downloadPhase === "progress") return;
    if (downloadTarget) {
      setDownloadTarget(null);
      setDownloadPhase("confirm");
      return;
    }
    closeDetail();
  };

  const handleStandaloneClose = () => {
    if (standalonePhase === "progress") return;
    setStandaloneDownload(null);
    setStandalonePhase("confirm");
    const returnTarget = standaloneReturnRef.current;
    standaloneReturnRef.current = null;
    if (returnTarget) {
      scheduleScrollRestore(returnTarget.scrollY, returnTarget.focusId, "online-results");
    }
  };

  const openPreview = (sourceId: string, sourceName: string, item: OnlineItem) => {
    previewReturnFocusRef.current = `online-preview-btn-${sourceId}-${item.id}`;
    previewScrollRef.current = window.scrollY;
    setPreviewError("");
    setPreview({ sourceId, sourceName, item });
  };

  const startPreviewDownload = () => {
    if (!preview || !isAdmin || cardDownloading) return;
    const { sourceId, sourceName, item } = preview;
    const key = `${sourceId}:${item.id}`;
    if (cardDownloading === key) return;
    const returnFocusId = previewReturnFocusRef.current || `online-preview-btn-${sourceId}-${item.id}`;
    const scrollY = previewScrollRef.current ?? window.scrollY;
    setPreview(null);
    setPreviewError("");
    standaloneReturnRef.current = { scrollY, focusId: returnFocusId };
    void startCardDownload({ id: sourceId, name: sourceName }, item);
  };

  const previewUrl = safePreviewUrl(preview?.item.previewSrc);
  const legacyLink = `/sources${sourceQueryString(searchParams)}`;
  const searchCatalog: OnlineSearchCatalog | undefined =
    !isAllSources && queryParam && selectedSource ? list?.searchCatalog : undefined;
  const catalogBoards = searchCatalog?.boards.filter((board) =>
    !activeSearchFilters.boards || activeSearchFilters.boards.split(",").includes(board.id),
  ) ?? [];
  const scopeComplete = searchCatalog?.coverageComplete === true;
  const postBlocks = detail?.contentBlocks ?? [];
  const hasPostContent = postBlocks.length > 0;

  return (
    <div className="v2-container v2-online-page" id="v2-online-page">
      <header className="v2-online-head">
        <div className="v2-online-head__top">
          <div>
            <p className="v2-eyebrow">ONLINE SOURCES · 在线资源</p>
            <h1 id="online-heading" tabIndex={-1}>从在线源发现，存入本地库</h1>
            <p className="v2-online-lede">
              按已启用的在线源筛选、搜索与预览；下载由后台队列处理，完成后可在本地库查看。
            </p>
          </div>
          <div className="v2-online-head__actions">
            <Link to={legacyLink} className="v2-button v2-button--outline" id="online-legacy-link">
              <Globe2 size={15} aria-hidden="true" /> 旧版完整在线源
            </Link>
            {isAdmin && (
              <>
                <Link to="/admin/online-sources" className="v2-text-btn" id="online-admin-link">
                  在线源管理
                </Link>
                <Link to="/admin/tasks" className="v2-text-btn" id="online-task-center-link">
                  下载任务中心
                </Link>
              </>
            )}
          </div>
        </div>

        <form className="v2-online-search" id="online-search-form" role="search" onSubmit={submitSearch}>
          <Search size={17} aria-hidden="true" className="v2-online-search__icon" />
          <input
            id="online-search-input"
            type="search"
            inputMode="search"
            autoComplete="off"
            spellCheck={false}
            value={keywordDraft}
            onChange={(event) => setKeywordDraft(event.target.value)}
            placeholder={
              selectedSource && home?.searchEnabled === false
                ? "该来源未启用搜索，请按分类浏览"
                : "搜索在线源作品、作者或关键词"
            }
            aria-label="搜索在线源"
            disabled={selectedSource !== null && home?.searchEnabled === false}
          />
          {keywordDraft && (
            <button
              type="button"
              className="v2-online-search__clear"
              id="online-search-clear"
              onClick={clearSearch}
              aria-label="清除搜索"
            >
              <X size={15} aria-hidden="true" />
            </button>
          )}
          <button
            type="submit"
            className="v2-button v2-button--primary"
            id="online-search-submit"
            disabled={listLoading || (selectedSource !== null && home?.searchEnabled === false)}
          >
            <Search size={14} aria-hidden="true" /> 搜索
          </button>
        </form>

        {selectedSource && home && queryParam && searchFilters.length > 0 && (
          <div className="v2-online-search-filters" id="online-search-filters" aria-label="搜索筛选">
            <span className="v2-online-search-filters__label">
              <SlidersHorizontal size={14} aria-hidden="true" /> 搜索筛选
            </span>
            {searchFilters.map((filter) =>
              filter.type === "select" ? (
                <label key={filter.key} className="v2-online-search-filter">
                  <span>{filter.label}</span>
                  <select
                    id={`online-filter-${filter.key}`}
                    value={activeSearchFilters[filter.key] ?? ""}
                    onChange={(event) => setSearchFilter(filter.key, event.target.value || null)}
                    aria-label={filter.label}
                  >
                    {(filter.options ?? []).map((option) => (
                      <option key={option.value} value={option.value}>{option.label}</option>
                    ))}
                  </select>
                </label>
              ) : filter.type === "multi" ? (
                <fieldset key={filter.key} className="v2-online-search-filter is-multi">
                  <legend>{filter.label}</legend>
                  <div className="v2-online-search-filter-options">
                    {(filter.options ?? []).map((option) => (
                      <label key={option.value} className="v2-online-search-filter-option">
                        <input
                          type="checkbox"
                          id={`online-filter-${filter.key}-${option.value}`}
                          checked={activeMultiFilterValues(activeSearchFilters[filter.key]).includes(option.value)}
                          onChange={() => setSearchFilter(
                            filter.key,
                            toggleMultiFilterValue(activeSearchFilters[filter.key], option.value, filter.options),
                          )}
                        />
                        <span>{option.label}</span>
                      </label>
                    ))}
                  </div>
                </fieldset>
              ) : (
                <label key={filter.key} className="v2-online-search-filter is-toggle">
                  <input
                    type="checkbox"
                    id={`online-filter-${filter.key}`}
                    checked={activeSearchFilters[filter.key] === filter.value}
                    onChange={(event) => setSearchFilter(filter.key, event.target.checked ? filter.value : null)}
                  />
                  <span>{filter.label}</span>
                </label>
              ),
            )}
          </div>
        )}

        <div className="v2-online-source-row">
          <span className="v2-online-source-row__label">
            <Cloud size={14} aria-hidden="true" /> 在线源
          </span>
          <div className="v2-online-source-chips" id="online-source-chips" role="group" aria-label="按在线源筛选">
            <button
              type="button"
              id="online-source-all"
              className={`v2-online-chip${isAllSources ? " is-active" : ""}`}
              aria-pressed={isAllSources}
              onClick={() => selectSource(ALL_SOURCES)}
            >
              全部来源
            </button>
            {sources.map((source) => (
              <button
                key={source.id}
                type="button"
                id={`online-source-${source.id}`}
                className={`v2-online-chip${sourceParam === source.id ? " is-active" : ""}`}
                aria-pressed={sourceParam === source.id}
                onClick={() => selectSource(source.id)}
              >
                {source.name}
              </button>
            ))}
          </div>
        </div>
      </header>

      {actionMessage && (
        <div
          className={`v2-online-message${actionMessage.kind === "error" ? " is-error" : ""}`}
          id="online-action-message"
          role={actionMessage.kind === "error" ? "alert" : "status"}
        >
          <Info size={15} aria-hidden="true" />
          <span>{actionMessage.text}</span>
          <button type="button" onClick={() => setActionMessage(null)} aria-label="关闭提示">
            <X size={14} aria-hidden="true" />
          </button>
        </div>
      )}

      {sourcesError && (
        <div className="v2-state v2-state--error" role="alert" id="online-sources-error">
          <AlertCircle size={22} aria-hidden="true" />
          <div>
            <b>无法读取在线源</b>
            <p>{sourcesError}</p>
          </div>
          <button
            type="button"
            className="v2-button v2-button--outline"
            onClick={() => setSourcesReload((value) => value + 1)}
          >
            <RotateCcw size={14} aria-hidden="true" /> 重试
          </button>
        </div>
      )}

      {sourcesLoading && sources.length === 0 && (
        <PageLoading label="正在读取已启用的在线源…" />
      )}

      {!sourcesLoading && !sourcesError && sources.length === 0 && (
        <EmptyState
          title="暂无已启用的在线源"
          description="在线源启停由管理后台控制；已停用的源不会出现在列表中，也不能继续播放。"
          action={isAdmin ? (
            <Link to="/admin/online-sources" className="v2-button v2-button--primary">
              前往在线源管理
            </Link>
          ) : undefined}
        />
      )}

      {!sourcesError && sources.length > 0 && (
        <>
          <div className="v2-online-toolbar" id="online-toolbar">
            <div className="v2-online-toolbar__summary" id="online-results-summary">
              {isAllSources ? (
                <>
                  <b>{allResult?.items.length ?? 0}</b> 条结果
                  <span>
                    {queryParam
                      ? ` · 搜索「${queryParam}」`
                      : " · 全部来源（各源默认分类第 1 页）"}
                  </span>
                </>
              ) : (
                <>
                  <b>{list?.items.length ?? 0}</b> 条本页结果
                  <span>
                    {queryParam
                      ? ` · 搜索「${queryParam}」`
                      : ` · 第 ${list?.page ?? pageParam} / ${Math.max(1, list?.pageCount ?? 1)} 页`}
                  </span>
                </>
              )}
              {listLoading && (
                <span className="v2-online-toolbar__loading" role="status">
                  <LoaderCircle size={13} className="v2-spin" aria-hidden="true" /> 正在读取…
                </span>
              )}
            </div>
            <div className="v2-online-toolbar__side">
              <Link to="/library?scope=local" id="online-local-library-link" className="v2-online-toolbar__local">
                <FolderOpen size={13} aria-hidden="true" /> 下载前本地库
                <b id="online-local-works">{localLibrary ? localLibrary.works : "…"}</b> 部
                <span>· 在线副本 <b id="online-local-downloaded">{localLibrary ? localLibrary.downloadedCount : "…"}</b> 部</span>
              </Link>
              {selectedSource && home && !queryParam && (
                <span className="v2-online-toolbar__source">
                  当前来源：{selectedSource.name}
                  {home.searchEnabled === false ? " · 未启用搜索" : ""}
                </span>
              )}
              {isAllSources && allResult && allResult.errors.length > 0 && (
                <span className="v2-online-toolbar__warn">
                  {allResult.errors.length} 个来源读取失败
                </span>
              )}
            </div>
          </div>

          {selectedSource && home && !queryParam && (
            <div className="v2-online-categories" id="online-categories" role="group" aria-label="来源分类">
              {(home.categories ?? []).map((category) => (
                <button
                  key={category.id}
                  type="button"
                  id={`online-category-${category.id}`}
                  className={`v2-online-category${activeCategoryId === category.id ? " is-active" : ""}`}
                  aria-pressed={activeCategoryId === category.id}
                  onClick={() => selectCategory(category.id)}
                >
                  {category.name}
                </button>
              ))}
            </div>
          )}

          {selectedSource && homeLoading && (
            <p className="v2-online-note" role="status">
              <LoaderCircle size={14} className="v2-spin" aria-hidden="true" /> 正在读取来源首页…
            </p>
          )}

          {selectedSource && homeError && (
            <div className="v2-state v2-state--error" role="alert" id="online-home-error">
              <AlertCircle size={20} aria-hidden="true" />
              <div>
                <b>来源首页读取失败</b>
                <p>{homeError}</p>
              </div>
              <button
                type="button"
                className="v2-button v2-button--outline"
                onClick={() => setHomeReload((value) => value + 1)}
              >
                <RotateCcw size={14} aria-hidden="true" /> 重试
              </button>
            </div>
          )}

          {listNotice && (
            <p className="v2-online-note" id="online-list-notice" role="status">
              <Info size={14} aria-hidden="true" /> {listNotice}
            </p>
          )}

          {!isAllSources && selectedSource && queryParam && list && (list.searchProgress || searchCatalog) && (
            <div className="v2-online-search-progress" id="online-search-progress" role="status">
              {searchCatalog ? (
                <div className="v2-online-search-catalog">
                  <strong>
                    本地长期目录 · {scopeComplete ? "当前范围历史遍历完成" : "当前范围覆盖不完整"}
                  </strong>
                  <small>
                    搜索范围：{catalogBoards.map((board) => board.name).join("、") || "未选择板块"}
                    {" · "}全目录已收录 {searchCatalog.indexedItems} 条
                  </small>
                  <small>
                    普通搜索只读本地；维护失败不影响已收录内容。历史覆盖完成不代表源站内容始终最新。
                  </small>
                  <ul className="v2-online-catalog-boards">
                    {catalogBoards.map((board) => (
                      <li key={board.id}>
                        <strong>
                          {board.name} · {board.indexedPages} / {board.totalPages || "待确认"} 页 · {board.complete ? "首次历史遍历完成" : "历史覆盖不完整"}
                        </strong>
                        <small>
                          {({ build: "历史建库", refresh: "最新前缀更新", review: "历史复查", idle: "空闲" } as Record<string, string>)[board.phase] ?? board.phase} · 下次第 {board.nextPage} 页
                        </small>
                        <small>
                          最新前缀检查：{catalogTime(board.checkedAt)} · 历史复查：{catalogTime(board.reviewedAt)}
                        </small>
                        {board.error && (
                          <small className="v2-online-catalog-error">维护暂停：{board.error}（本地结果仍可读取）</small>
                        )}
                      </li>
                    ))}
                  </ul>
                  <small>
                    {searchCatalog.maintenanceNeeded
                      ? `全目录维护${searchAuto ? (listLoading ? "正在请求" : "等待下轮请求") : "已暂停"} · 本轮第 ${searchRound} / 5 次请求`
                      : "全目录本轮无需维护"}
                  </small>
                  <small>
                    {searchNotice || "先展示本地结果，仅在需要维护时自动续查；每轮最多 5 次请求，可暂停后继续。"}
                  </small>
                </div>
              ) : list.searchProgress ? (
                <>
                  <strong>
                    {`尚未搜完 · ${listError ? "请求失败" : searchAuto
                      ? (listLoading ? "正在请求" : "等待下轮请求")
                      : (listLoading ? "已暂停 · 正在保存进度" : "已暂停")} · 目标结果第 ${pageParam} 页`}
                  </strong>
                  <small>
                    本轮第 {searchRound} / 5 次请求 · 已检查源站 {list.searchProgress.scannedPages}
                    {list.searchProgress.totalPages ? ` / ${list.searchProgress.totalPages}` : ""} 个列表页（不是结果页码）
                  </small>
                  <small>
                    {searchNotice || "自动续查最多 5 次，间隔 1.5 秒；可暂停后继续。"}
                  </small>
                </>
              ) : null}
              {(!searchCatalog || searchCatalog.maintenanceNeeded) && (
                <button
                  type="button"
                  className="v2-button v2-button--outline v2-button--sm"
                  id="online-search-continue-btn"
                  aria-label={searchCatalog
                    ? searchAuto ? "暂停维护" : "继续维护"
                    : searchAuto ? "暂停搜索" : "继续搜索"}
                  disabled={listLoading && !searchAuto}
                  onClick={toggleContinueSearch}
                >
                  <RefreshCw size={14} className={listLoading ? "v2-spin" : ""} aria-hidden="true" />
                  {searchAuto
                    ? searchCatalog ? "暂停维护" : "暂停搜索"
                    : listLoading ? "正在保存进度" : searchCatalog ? "继续维护" : "继续搜索"}
                </button>
              )}
            </div>
          )}

          {isAllSources && allResult && allResult.skippedSearch.length > 0 && (
            <p className="v2-online-note" id="online-skipped-search" role="status">
              <Info size={14} aria-hidden="true" />
              以下来源未启用搜索，已跳过：{allResult.skippedSearch.join("、")}。
            </p>
          )}

          {isAllSources && allResult && allResult.truncatedSources.length > 0 && (
            <p className="v2-online-note" id="online-truncated-note" role="status">
              <Info size={14} aria-hidden="true" />
              {allResult.truncatedSources.join("、")} 还有更多结果；选择具体来源可继续翻页。
            </p>
          )}

          {isAllSources && allResult && allResult.errors.length > 0 && (
            <ul className="v2-online-source-errors" id="online-source-errors">
              {allResult.errors.map((entry) => (
                <li key={entry.sourceId}>
                  <AlertCircle size={14} aria-hidden="true" />
                  <b>{entry.sourceName}</b>
                  <span>{entry.message}</span>
                </li>
              ))}
            </ul>
          )}

          {listError && (
            <div className="v2-state v2-state--error" role="alert" id="online-list-error">
              <AlertCircle size={22} aria-hidden="true" />
              <div>
                <b>在线列表读取失败</b>
                <p>{listError}</p>
              </div>
              <button
                type="button"
                className="v2-button v2-button--outline"
                onClick={() => setRefreshNonce((value) => value + 1)}
              >
                <RotateCcw size={14} aria-hidden="true" /> 重试
              </button>
            </div>
          )}

          {!listError && (() => {
            const cards: SourceScopedItem[] = isAllSources
              ? (allResult?.items ?? [])
              : (list?.items ?? []).map((item) => ({
                  sourceId: selectedSource?.id ?? sourceParam,
                  sourceName: selectedSource?.name ?? sourceParam,
                  item,
                }));
            const loading = listLoading && cards.length === 0;
            if (loading) {
              return (
                <div className="v2-online-grid" id="online-results" aria-busy="true">
                  {Array.from({ length: 8 }, (_, index) => (
                    <div key={index} className="v2-online-skeleton" aria-hidden="true">
                      <span />
                      <span />
                      <span />
                    </div>
                  ))}
                </div>
              );
            }
            if (cards.length === 0) {
              return (
                <div id="online-results">
                  <EmptyState
                    title={queryParam ? "没有找到匹配的在线条目" : "该来源暂无可展示条目"}
                    description={
                      queryParam
                        ? "可以换一个关键词、切换到其他来源，或清除搜索后按分类浏览。"
                        : "请切换其他来源或分类；未启用搜索的来源只能按分类浏览。"
                    }
                    action={queryParam ? (
                      <button type="button" className="v2-button v2-button--primary" onClick={clearSearch}>
                        清除搜索
                      </button>
                    ) : undefined}
                  />
                </div>
              );
            }
            return (
              <div className="v2-online-grid" id="online-results">
                {cards.map(({ sourceId, sourceName, item }, index) => (
                  <OnlineCard
                    key={`${sourceId}:${item.id}`}
                    sourceId={sourceId}
                    sourceName={sourceName}
                    item={item}
                    eager={index < 4}
                    isAdmin={isAdmin}
                    cardDownloading={cardDownloading === `${sourceId}:${item.id}`}
                    onOpenDetail={() => openDetail(sourceId, item.id)}
                    onPreview={() => openPreview(sourceId, sourceName, item)}
                    onDownload={() => {
                      standaloneReturnRef.current = {
                        scrollY: window.scrollY,
                        focusId: `online-card-download-${sourceId}-${item.id}`,
                      };
                      void startCardDownload({ id: sourceId, name: sourceName }, item);
                    }}
                  />
                ))}
              </div>
            );
          })()}

          {!isAllSources && selectedSource && list && !listError
            && (pageParam > 1 || list.pageCount > 1 || list.hasMore === true || list.pageCountExact === false || Boolean(list.searchProgress)) && (
            <div className="v2-online-pager" id="online-pager" aria-label="分页">
              <button
                type="button"
                id="online-pager-prev"
                className="v2-page-btn"
                disabled={listLoading || pageParam <= 1}
                onClick={() => changePage(pageParam - 1)}
                aria-label="上一页"
              >
                <ChevronLeft size={16} aria-hidden="true" />
              </button>
              <span>
                第 {Math.min(pageParam, Math.max(1, list.pageCount))} / {Math.max(1, list.pageCount)} 页
                {list.pageCountExact === false || list.searchProgress ? "（总数待定）" : ""}
              </span>
              <button
                type="button"
                id="online-pager-next"
                className="v2-page-btn"
                disabled={
                  listLoading ||
                  list.hasMore === false ||
                  (list.hasMore !== true && pageParam >= Math.max(1, list.pageCount))
                }
                onClick={() => changePage(pageParam + 1)}
                aria-label="下一页"
              >
                <ChevronRight size={16} aria-hidden="true" />
              </button>
              {listLoading && <LoaderCircle size={14} className="v2-spin" aria-hidden="true" />}
            </div>
          )}

          <p className="v2-online-footnote" id="online-footnote">
            <Info size={13} aria-hidden="true" />
            在线源启停与后台配置保持一致：停用或删除后列表、详情与播放会话立即失效。下载仅管理员可用，请勿重复下载同一内容。
          </p>
        </>
      )}

      <V2Dialog
        open={Boolean(preview)}
        onClose={() => {
          setPreview(null);
          setPreviewError("");
        }}
        className="v2-drawer v2-online-dialog v2-online-preview-dialog"
        labelledBy="online-preview-title"
      >
        {preview && (
          <>
            <div className="v2-online-panel__head">
              <div>
                <div className="v2-eyebrow">PREVIEW · 快速预览</div>
                <h2 id="online-preview-title">{preview.item.title}</h2>
                <p className="v2-online-panel__sub">
                  <Cloud size={13} aria-hidden="true" /> {preview.sourceName}
                  {preview.item.remark ? ` · ${preview.item.remark}` : ""}
                </p>
              </div>
              <button
                type="button"
                className="v2-online-icon-btn"
                onClick={() => { setPreview(null); setPreviewError(""); }}
                aria-label="关闭预览"
              >
                <X size={18} aria-hidden="true" />
              </button>
            </div>
            <div className="v2-online-panel__body">
              <div className="v2-online-preview-box">
                {previewUrl && !previewError ? (
                  <video
                    key={`${preview.sourceId}:${preview.item.id}`}
                    id="online-preview-video"
                    src={previewUrl}
                    poster={preview.item.cover}
                    controls
                    autoPlay
                    muted
                    loop
                    playsInline
                    preload="metadata"
                    onError={() => setPreviewError("预览加载失败；仍可打开详情查看分集。")}
                  />
                ) : (
                  <div className="v2-online-preview-fallback" role="status">
                    <Eye size={26} aria-hidden="true" />
                    <span>{previewError || "该条目未提供预览视频"}</span>
                  </div>
                )}
              </div>
              <p className="v2-online-note">
                <Info size={14} aria-hidden="true" />
                {isAdmin
                  ? "预览由在线源提供；单分集条目可直接下载并确认，多分集条目会进入详情选择分集。"
                  : "预览由在线源提供，仅用于快速查看；下载任务仅管理员可用。"}
              </p>
              <div className="v2-online-panel__actions">
                <button
                  type="button"
                  className="v2-button v2-button--outline"
                  onClick={() => { setPreview(null); setPreviewError(""); }}
                >
                  关闭
                </button>
                {isAdmin && (
                  <button
                    type="button"
                    className="v2-button v2-button--primary"
                    id="online-preview-download-btn"
                    onClick={startPreviewDownload}
                    disabled={cardDownloading === `${preview.sourceId}:${preview.item.id}`}
                  >
                    {cardDownloading === `${preview.sourceId}:${preview.item.id}` ? (
                      <LoaderCircle size={15} className="v2-spin" aria-hidden="true" />
                    ) : (
                      <Download size={15} aria-hidden="true" />
                    )}
                    {cardDownloading === `${preview.sourceId}:${preview.item.id}` ? "读取分集" : "下载到本地"}
                  </button>
                )}
                <button
                  type="button"
                  className="v2-button v2-button--outline"
                  id="online-preview-detail-btn"
                  onClick={() => openDetail(preview.sourceId, preview.item.id)}
                >
                  查看详情
                </button>
              </div>
            </div>
          </>
        )}
      </V2Dialog>

      <V2Dialog
        open={detailOpen}
        onClose={handleDetailDialogClose}
        className="v2-drawer v2-online-dialog v2-online-detail-dialog"
        labelledBy={downloadTarget ? "online-download-title" : "online-detail-title"}
      >
        {scope && downloadTarget ? (
          <OnlineDownloadPanel
            api={scope.admin}
            target={downloadTarget}
            localLibrary={localLibrary}
            onClose={() => {
              setDownloadTarget(null);
              setDownloadPhase("confirm");
            }}
            onRefresh={refreshOnlineData}
            onPhaseChange={setDownloadPhase}
          />
        ) : (
          <>
            <div className="v2-online-panel__head">
              <div>
                <div className="v2-eyebrow">ONLINE DETAIL · 在线详情</div>
                <h2 id="online-detail-title">{detail?.title || itemParam || "在线条目"}</h2>
                <p className="v2-online-panel__sub">
                  <Cloud size={13} aria-hidden="true" /> {selectedSource?.name ?? "在线源"}
                </p>
              </div>
              <button
                type="button"
                className="v2-online-icon-btn"
                id="online-detail-close"
                onClick={handleDetailDialogClose}
                aria-label="关闭详情"
              >
                <X size={18} aria-hidden="true" />
              </button>
            </div>
            <div className="v2-online-panel__body">
              {detailHint && (
                <p className="v2-online-note" id="online-detail-hint" role="status">
                  <Info size={14} aria-hidden="true" /> {detailHint}
                </p>
              )}
              {detailLoading && (
                <div className="v2-online-detail-loading" role="status">
                  <LoaderCircle size={20} className="v2-spin" aria-hidden="true" />
                  <span>
                    {detailJob?.state === "queued"
                      ? `详情排队中，位置 ${detailJob.position}`
                      : detailJob?.state === "running" ? "详情处理中" : "正在加载详情…"}
                  </span>
                  {(detailJob?.state === "queued" || detailJob?.state === "running") && (
                    <button
                      type="button"
                      className="v2-button v2-button--outline v2-button--sm"
                      id="online-detail-cancel-job"
                      onClick={() => { void cancelDetailJob(); }}
                      disabled={detailCancelLoading}
                    >
                      {detailCancelLoading ? "正在取消…" : "取消此详情任务"}
                    </button>
                  )}
                </div>
              )}
              {detailError && (
                <div className="v2-online-inline-error" role="alert" id="online-detail-error">
                  <AlertCircle size={16} aria-hidden="true" />
                  <span>{detailError}</span>
                  <button
                    type="button"
                    className="v2-button v2-button--outline v2-button--sm"
                    onClick={() => setDetailNonce((value) => value + 1)}
                  >
                    重试
                  </button>
                </div>
              )}
              {!detailLoading && !detailError && detail && (
                <>
                  <div className="v2-online-detail-summary">
                    {detail.cover && (
                      <img
                        className="v2-online-detail-cover"
                        src={detail.cover}
                        alt=""
                        loading="lazy"
                        decoding="async"
                      />
                    )}
                    <div className="v2-online-detail-copy">
                      {detail.author && (
                        <div className="v2-online-detail-author">
                          {detail.author.id ? (
                            <Link
                              to={onlineAuthorHref(detailSourceId, detail.author)}
                              className="v2-link-chip"
                            >
                              <UserRound size={13} aria-hidden="true" /> {detail.author.name}
                            </Link>
                          ) : (
                            <span className="v2-online-detail-author__name">
                              <UserRound size={13} aria-hidden="true" /> {detail.author.name}
                            </span>
                          )}
                        </div>
                      )}
                      {detail.description && (
                        <p className="v2-online-detail-desc">{detail.description}</p>
                      )}
                      <div className="v2-online-detail-links">
                        {safeExternalUrl(detail.originUrl) && (
                          <a
                            href={safeExternalUrl(detail.originUrl) ?? undefined}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="v2-text-btn"
                          >
                            <ExternalLink size={13} aria-hidden="true" /> 原始网页
                          </a>
                        )}
                        <Link to={legacyLink} className="v2-text-btn">
                          旧版完整详情（筛选 / 作者）
                        </Link>
                      </div>
                    </div>
                  </div>

                  {hasPostContent ? (
                    <OnlinePostContent
                      blocks={postBlocks}
                      episodes={episodes}
                      activeEpisodeId={activeEpisode?.id ?? episodeId}
                      play={play}
                      playLoading={playLoading}
                      poster={detail.cover || ""}
                      title={detail.title || itemParam}
                      itemHref={(nextItemId) => onlineItemHref(detailSourceId, nextItemId)}
                      onPlay={(nextEpisodeId) => { void startPlay(nextEpisodeId); }}
                      onSelectEpisode={setEpisodeId}
                      onZoomImage={(url, alt, trigger) => {
                        imageTriggerRef.current = trigger;
                        setExpandedImage({ url, alt });
                      }}
                    />
                  ) : (
                    <div className="v2-online-player" id="online-detail-player">
                      {play ? (
                        <VideoPlayer
                          key={play.sessionId}
                          src={play.url}
                          poster={detail.cover || ""}
                          title={play.title}
                        />
                      ) : (
                        <div className="v2-online-player__placeholder">
                          {detail.cover ? (
                            <img src={detail.cover} alt="" loading="lazy" decoding="async" />
                          ) : (
                            <Globe2 size={28} aria-hidden="true" />
                          )}
                          <button
                            type="button"
                            className="v2-online-player__launch"
                            id="online-detail-play-btn"
                            onClick={() => { if (activeEpisode) void startPlay(activeEpisode.id); }}
                            disabled={playLoading || !activeEpisode}
                            aria-label={activeEpisode ? `播放：${activeEpisode.name}` : "暂无可播放分集"}
                          >
                            {playLoading ? (
                              <LoaderCircle size={28} className="v2-spin" aria-hidden="true" />
                            ) : (
                              <Play size={28} fill="currentColor" aria-hidden="true" />
                            )}
                            <span>{playLoading ? "正在加载播放地址" : activeEpisode ? `播放 · ${activeEpisode.name}` : "暂无可播放分集"}</span>
                          </button>
                        </div>
                      )}
                    </div>
                  )}
                  {playError && (
                    <p className="v2-online-inline-error" role="alert" id="online-play-error">
                      <AlertCircle size={15} aria-hidden="true" /> {playError}
                    </p>
                  )}

                  <div className="v2-online-detail-download-note">
                    <Info size={14} aria-hidden="true" />
                    {isAdmin
                      ? "下载由后台队列串行处理；完成、重复、取消与失败重试都会显示在下方面板中。"
                      : "下载任务仅管理员可用；当前账号可以浏览、预览与播放。"}
                  </div>

                  {episodes.length === 0 ? (
                    <p className="v2-online-note" role="status">暂无可播放或可下载的分集。</p>
                  ) : (
                    <div className="v2-online-episode-groups" id="online-episode-groups">
                      {(detail.groups ?? []).map((group, groupIndex) => (
                        <section
                          className="v2-online-episode-group"
                          key={`${group.name}:${groupIndex}`}
                          aria-label={group.name || `分组 ${groupIndex + 1}`}
                        >
                          <h3>{group.name || `分组 ${groupIndex + 1}`}</h3>
                          <ul className="v2-online-episode-list">
                            {group.episodes.map((episode) => {
                              const state = episode.download?.state;
                              const localHref = safeLocalHref(episode.download?.videoHref);
                              const active = activeEpisode?.id === episode.id;
                              return (
                                <li
                                  key={episode.id}
                                  id={`online-episode-${episode.id}`}
                                  className={`v2-online-episode${active ? " is-active" : ""}`}
                                  data-episode-id={episode.id}
                                >
                                  <button
                                    type="button"
                                    className="v2-online-episode__select"
                                    onClick={() => setEpisodeId(episode.id)}
                                    aria-pressed={active}
                                  >
                                    <span className="v2-online-episode__name">{episode.name}</span>
                                    {state === "downloaded" && (
                                      <span className="v2-online-badge v2-online-badge--done">
                                        <Check size={12} aria-hidden="true" /> 已存本地
                                      </span>
                                    )}
                                    {state === "downloading" && (
                                      <span className="v2-online-badge v2-online-badge--busy">
                                        <LoaderCircle size={12} className="v2-spin" aria-hidden="true" /> 下载中
                                      </span>
                                    )}
                                  </button>
                                  <div className="v2-online-episode__actions">
                                    <button
                                      type="button"
                                      className="v2-button v2-button--outline v2-button--sm"
                                      onClick={() => { void startPlay(episode.id); }}
                                      disabled={playLoading}
                                    >
                                      <Play size={13} aria-hidden="true" /> 播放
                                    </button>
                                    {localHref && (
                                      <Link
                                        to={localHref}
                                        className="v2-button v2-button--outline v2-button--sm v2-online-local-link"
                                        aria-label={`打开本地文件：${episode.name}`}
                                      >
                                        <FolderOpen size={13} aria-hidden="true" /> 已存本地
                                      </Link>
                                    )}
                                    {isAdmin && !state && (
                                      <button
                                        type="button"
                                        className="v2-button v2-button--primary v2-button--sm v2-online-episode__download"
                                        onClick={() => openDownloadPanel({
                                          sourceId: detailSourceId,
                                          sourceName: selectedSource?.name ?? detailSourceId,
                                          itemId: detail.id || itemParam,
                                          itemTitle: detail.title || itemParam,
                                          episodeId: episode.id,
                                          episodeName: episode.name,
                                          title: episodeTitle(
                                            detail.title || itemParam,
                                            episode,
                                            episodes.length,
                                          ),
                                          cover: detail.cover,
                                          originUrl: detail.originUrl,
                                          author: detail.author,
                                        })}
                                      >
                                        <Download size={13} aria-hidden="true" /> 下载
                                      </button>
                                    )}
                                  </div>
                                </li>
                              );
                            })}
                          </ul>
                        </section>
                      ))}
                    </div>
                  )}

                  {detail.recommendations && detail.recommendations.length > 0 && (
                    <OnlineRelated
                      title="推荐"
                      items={detail.recommendations}
                      sourceId={detailSourceId}
                      sourceName={selectedSource?.name ?? detailSourceId}
                      onOpen={(itemId) => openDetail(detailSourceId, itemId)}
                    />
                  )}
                  {detail.similar && detail.similar.length > 0 && (
                    <OnlineRelated
                      title="相似内容"
                      items={detail.similar}
                      sourceId={detailSourceId}
                      sourceName={selectedSource?.name ?? detailSourceId}
                      onOpen={(itemId) => openDetail(detailSourceId, itemId)}
                    />
                  )}
                  {expandedImage && (
                    <div
                      className="v2-online-image-lightbox"
                      id="online-image-preview"
                      role="dialog"
                      aria-modal="true"
                      aria-label={`图片预览：${expandedImage.alt || "帖子图片"}`}
                      onClick={(event) => {
                        if (event.target === event.currentTarget) setExpandedImage(null);
                      }}
                    >
                      <div className="v2-online-image-lightbox__bar">
                        <span>{expandedImage.alt || "图片预览"}</span>
                        <button
                          type="button"
                          id="online-image-preview-close"
                          className="v2-online-icon-btn"
                          onClick={() => setExpandedImage(null)}
                          aria-label="关闭图片预览"
                          autoFocus
                        >
                          <X size={18} aria-hidden="true" />
                        </button>
                      </div>
                      <img src={expandedImage.url} alt={expandedImage.alt} />
                    </div>
                  )}
                </>
              )}
            </div>
          </>
        )}
      </V2Dialog>

      <V2Dialog
        open={Boolean(standaloneDownload)}
        onClose={handleStandaloneClose}
        className="v2-drawer v2-online-dialog v2-online-download-dialog"
        labelledBy="online-download-title"
      >
        {scope && standaloneDownload && (
          <OnlineDownloadPanel
            api={scope.admin}
            target={standaloneDownload}
            localLibrary={localLibrary}
            onClose={handleStandaloneClose}
            onRefresh={refreshOnlineData}
            onPhaseChange={setStandalonePhase}
          />
        )}
      </V2Dialog>
    </div>
  );
}

function OnlineCard({
  sourceId,
  sourceName,
  item,
  eager,
  isAdmin,
  cardDownloading,
  onOpenDetail,
  onPreview,
  onDownload,
}: {
  sourceId: string;
  sourceName: string;
  item: OnlineItem;
  eager: boolean;
  isAdmin: boolean;
  cardDownloading: boolean;
  onOpenDetail: () => void;
  onPreview: () => void;
  onDownload: () => void;
}) {
  const [coverFailed, setCoverFailed] = useState(false);
  const downloadedCount = Math.max(0, item.downloadedCount ?? 0);
  const downloadingCount = Math.max(0, item.downloadingCount ?? 0);
  const localHref = safeLocalHref(item.downloadedHref);
  const duration = formatDuration(item.durationSeconds);
  const previewAvailable = Boolean(safePreviewUrl(item.previewSrc));
  return (
    <article
      className="v2-online-card"
      id={`online-card-${sourceId}-${item.id}`}
      data-source-id={sourceId}
      data-item-id={item.id}
    >
      <div className="v2-online-card__cover">
        <button
          type="button"
          className="v2-online-card__open"
          onClick={onOpenDetail}
          aria-label={`查看详情：${item.title}`}
        >
          {item.cover && !coverFailed ? (
            <img
              src={item.cover}
              alt=""
              loading={eager ? "eager" : "lazy"}
              decoding="async"
              onError={() => setCoverFailed(true)}
            />
          ) : (
            <span className="v2-online-card__placeholder" aria-hidden="true">
              <Globe2 size={24} />
            </span>
          )}
          <span className="v2-online-card__provider">
            <Cloud size={12} aria-hidden="true" /> {sourceName}
          </span>
          {downloadedCount > 0 && (
            localHref ? (
              <Link
                to={localHref}
                className="v2-online-card__done"
                onClick={(event) => event.stopPropagation()}
                aria-label={`打开已存本地：${item.title}`}
              >
                <Check size={12} aria-hidden="true" /> 已存本地
              </Link>
            ) : (
              <span className="v2-online-card__done">
                <Check size={12} aria-hidden="true" /> 已存本地
              </span>
            )
          )}
          {downloadingCount > 0 && (
            <span className="v2-online-card__busy">
              <LoaderCircle size={12} className="v2-spin" aria-hidden="true" /> 下载中
            </span>
          )}
          {item.remark && <span className="v2-online-card__remark">{item.remark}</span>}
          {duration && <span className="v2-online-card__duration">{duration}</span>}
        </button>
      </div>
      <div className="v2-online-card__body">
        <button type="button" className="v2-online-card__title" onClick={onOpenDetail}>
          {item.title}
        </button>
        <div className="v2-online-card__meta">
          {item.badges?.map((badge) => (
            <span key={badge} className="v2-online-badge">{BADGE_LABELS[badge] ?? badge}</span>
          ))}
          {item.author?.name && (
            <span className="v2-online-card__author">
              <UserRound size={12} aria-hidden="true" /> {item.author.name}
            </span>
          )}
        </div>
        <div className="v2-online-card__actions">
          {previewAvailable && (
            <button
              type="button"
              id={`online-preview-btn-${sourceId}-${item.id}`}
              className="v2-button v2-button--outline v2-button--sm"
              onClick={onPreview}
            >
              <Eye size={13} aria-hidden="true" /> 预览
            </button>
          )}
          <button
            type="button"
            className="v2-button v2-button--outline v2-button--sm"
            onClick={onOpenDetail}
          >
            <ArrowUpRight size={13} aria-hidden="true" /> 详情
          </button>
          {localHref && (
            <Link
              to={localHref}
              className="v2-button v2-button--outline v2-button--sm"
            >
              <FolderOpen size={13} aria-hidden="true" /> 本地
            </Link>
          )}
          {isAdmin && downloadedCount === 0 && (
            <button
              type="button"
              id={`online-card-download-${sourceId}-${item.id}`}
              className="v2-button v2-button--primary v2-button--sm"
              onClick={onDownload}
              disabled={cardDownloading}
            >
              {cardDownloading ? (
                <LoaderCircle size={13} className="v2-spin" aria-hidden="true" />
              ) : (
                <Download size={13} aria-hidden="true" />
              )}
              {cardDownloading ? "读取中" : "下载"}
            </button>
          )}
        </div>
      </div>
    </article>
  );
}

function OnlineRelated({
  title,
  items,
  sourceId,
  sourceName,
  onOpen,
}: {
  title: string;
  items: OnlineItem[];
  sourceId: string;
  sourceName: string;
  onOpen: (itemId: string) => void;
}) {
  return (
    <section className="v2-online-related" aria-label={title}>
      <div className="v2-online-related__head">
        <h3>{title}</h3>
        <span>{items.length}</span>
      </div>
      <div className="v2-online-related__list">
        {items.map((item) => (
          <button
            key={item.id}
            type="button"
            className="v2-online-related__item"
            onClick={() => onOpen(item.id)}
          >
            <span className="v2-online-related__thumb">
              {item.cover ? <img src={item.cover} alt="" loading="lazy" decoding="async" /> : <Globe2 size={16} />}
            </span>
            <span className="v2-online-related__copy">
              <b>{item.title}</b>
              <em>{sourceName}{item.remark ? ` · ${item.remark}` : ""}</em>
            </span>
          </button>
        ))}
      </div>
      <span className="v2-online-related__source" data-source-id={sourceId} hidden />
    </section>
  );
}

export default function V2OnlinePage() {
  const isolatedState = useIsolatedPreview();
  if (isolatedState.status === "ready" && isolatedState.isolated) {
    return (
      <section className="v2-empty" aria-labelledby="preview-online-title">
        <h1 id="preview-online-title">在线资源</h1>
        <p>隔离预览仅连接本地媒体库，在线搜索、解析和下载需要访问外部站点，暂未开放。</p>
        <Link className="v2-button v2-button--outline" to="/library">浏览本地作品</Link>
      </section>
    );
  }
  return <V2OnlinePageContent />;
}
