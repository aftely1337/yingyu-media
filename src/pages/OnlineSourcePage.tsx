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
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import {
  ArrowLeft,
  ArrowUpRight,
  Check,
  ChevronLeft,
  ChevronRight,
  Download,
  ExternalLink,
  Globe2,
  LoaderCircle,
  Play,
  RefreshCw,
  Search,
  UserRound,
  X,
  ZoomIn,
} from "lucide-react";
import { AdminEmptyVisual } from "@/admin/AdminEmptyVisual";
import { AppShell } from "@/components/AppShell";
import { VideoPlayer } from "@/components/VideoPlayer";
import { OnlineSourceLink } from "@/components/OnlineSourceLink";
import { PreviewVideo } from "@/components/PreviewVideo";
import { PreviewLoader } from "@/components/PreviewLoader";
import {
  fetchOnlineCategory,
  fetchOnlineDetail,
  cancelOnlineDetailJob,
  fetchOnlineHome,
  fetchOnlineAuthor,
  fetchOnlineEpisodePlay,
  fetchOnlineSearch,
  fetchOnlineSources,
  ONLINE_SOURCES_CHANGED_EVENT,
  downloadOnlineVideo,
  markOnlineItemDownloading,
  clearOnlineSearchFilters,
  normalizeOnlineAuthorLookup,
  onlineAuthorHref,
  onlineSourceItemHref,
  activeMultiFilterValues,
  boardScopeForSearch,
  readOnlineSearchFilterValues,
  toggleMultiFilterValue,
  withOnlineSearchFilter,
  type OnlineCategory,
  type OnlineDetail,
  type OnlineDetailJob,
  type OnlineContentBlock,
  type OnlineEpisode,
  type OnlineItem,
  type OnlineList,
  type OnlinePlay,
  type OnlineSearchFilter,
  type OnlineSourceInfo,
} from "@/data/onlineSources";
import { useDocumentScrollLock } from "@/lib/useDocumentScrollLock";
import { navigationHistory } from "@/lib/navigationHistory";
import { readOnlineSourceReturn, type OnlineSourceReturn } from "@/lib/onlineSourceNavigation";
import { useListingRestoreTarget, useListingScrollRestore } from "@/lib/useListingScrollRestore";
import { useCardPreview } from "@/lib/useCardPreview";
import { useInViewport } from "@/lib/useInViewport";
import { useOnlineCover } from "@/lib/useOnlineCover";

const POST_SOURCE_ID = "51cg1";
const CARD_BADGE_LABELS = {
  "chinese-subtitle": "中文字幕",
  "english-subtitle": "英文字幕",
  "uncensored-leak": "无码影片",
};

function readPage(value: string | null): number {
  const parsed = Number.parseInt(value ?? "", 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

function catalogTime(value: number): string {
  return value > 0 ? new Date(value * 1000).toLocaleString("zh-CN", { hour12: false }) : "尚未完成";
}

function displayTitle(item: OnlineItem, detail: OnlineDetail | null): string {
  const title = detail?.title?.trim() ?? "";
  return title && title !== detail?.id ? title : item.title;
}

function detailEpisodes(detail: OnlineDetail | null): OnlineEpisode[] {
  if (!detail) return [];
  return detail.groups.flatMap((group) => group.episodes);
}

function preferredEpisode(detail: OnlineDetail): string {
  const episodes = detailEpisodes(detail);
  for (const block of detail.contentBlocks ?? []) {
    if (block.type === "video" && episodes.some((episode) => episode.id === block.episodeId)) {
      return block.episodeId;
    }
  }
  return episodes[0]?.id ?? "";
}

function safeExternalUrl(value?: string): string | null {
  if (!value) return null;
  try {
    const url = new URL(value);
    return url.protocol === "http:" || url.protocol === "https:"
      ? url.href
      : null;
  } catch {
    return null;
  }
}

function safeLocalVideoHref(value?: string): string | null {
  if (!value?.startsWith("/") || value.startsWith("//")) return null;
  try {
    const url = new URL(value, "http://localhost");
    if (url.origin !== "http://localhost") return null;
    return `${url.pathname}${url.search}${url.hash}`;
  } catch {
    return null;
  }
}

function onlineItemDownloadStatuses(
  item: OnlineItem,
  sourceId: string,
): string[] {
  const downloadedCount = Math.max(0, item.downloadedCount ?? 0);
  const downloadingCount = Math.max(0, item.downloadingCount ?? 0);
  if (sourceId === POST_SOURCE_ID) {
    return [
      ...(downloadedCount > 0 ? [`已下载 ${downloadedCount} 集`] : []),
      ...(downloadingCount > 0 ? [`下载中 ${downloadingCount} 集`] : []),
    ];
  }
  if (downloadedCount > 0) return ["已下载"];
  if (downloadingCount > 0) return ["下载中"];
  return [];
}

export default function OnlineSourcePage() {
  const [params, setParams] = useSearchParams();
  const location = useLocation();
  const navigate = useNavigate();
  const sourceId = params.get("source")?.trim() ?? "";
  const categoryId = params.get("category")?.trim() ?? "";
  const itemId = params.get("item")?.trim() ?? "";
  const keyword = params.get("q")?.trim() ?? "";
  const authorId = params.get("author")?.trim() ?? "";
  const authorName = params.get("authorName")?.trim() ?? "";
  const page = readPage(params.get("page"));

  const [sources, setSources] = useState<OnlineSourceInfo[]>([]);
  const [sourcesLoading, setSourcesLoading] = useState(true);
  const [sourcesLoaded, setSourcesLoaded] = useState(false);
  const [sourcesError, setSourcesError] = useState("");
  const [categories, setCategories] = useState<OnlineCategory[]>([]);
  const [searchFilters, setSearchFilters] = useState<OnlineSearchFilter[]>([]);
  const [searchEnabled, setSearchEnabled] = useState(true);
  const [authorLookupEnabled, setAuthorLookupEnabled] = useState(false);
  const [homeSourceId, setHomeSourceId] = useState("");
  const [homeLoading, setHomeLoading] = useState(false);
  const [homeError, setHomeError] = useState("");
  // NJAV has one browser: a detail route must not compete with its hidden list.
  const njavDetailOnly = sourceId === "njavtv" && itemId !== "";
  const needsHome = Boolean(sourceId) && !njavDetailOnly && homeSourceId !== sourceId;
  const [list, setList] = useState<OnlineList>({
    page: 1,
    pageCount: 1,
    items: [],
  });
  const [listLoading, setListLoading] = useState(false);
  const [listError, setListError] = useState("");
  const [listRequestVersion, setListRequestVersion] = useState(0);
  const [searchAuto, setSearchAuto] = useState(false);
  const [searchRound, setSearchRound] = useState(0);
  const [searchNotice, setSearchNotice] = useState("");
  const searchAutoRef = useRef(false);
  const [keywordDraft, setKeywordDraft] = useState(keyword);
  const [authorLookupDraft, setAuthorLookupDraft] = useState(authorId);
  const [authorLookupError, setAuthorLookupError] = useState("");
  const [lookupMode, setLookupMode] = useState<"search" | "author">(
    authorId ? "author" : "search",
  );
  const [pageDraft, setPageDraft] = useState(String(page));
  const [selected, setSelected] = useState<OnlineItem | null>(() =>
    itemId ? { id: itemId, title: itemId } : null,
  );
  const [detail, setDetail] = useState<OnlineDetail | null>(null);
  const [episodeId, setEpisodeId] = useState("");
  const [playingEpisodeId, setPlayingEpisodeId] = useState("");
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState("");
  const [detailJob, setDetailJob] = useState<OnlineDetailJob | null>(null);
  const [detailCancelLoading, setDetailCancelLoading] = useState(false);
  const detailControllerRef = useRef<AbortController | null>(null);
  const [play, setPlay] = useState<OnlinePlay | null>(null);
  const [playLoading, setPlayLoading] = useState(false);
  const [playError, setPlayError] = useState("");
  const [downloadLoading, setDownloadLoading] = useState(false);
  const [downloadError, setDownloadError] = useState("");
  const [downloadJobID, setDownloadJobID] = useState("");
  const [expandedImage, setExpandedImage] = useState<{
    url: string;
    alt: string;
  } | null>(null);
  const listTopRef = useRef<HTMLDivElement | null>(null);
  const watchPanelRef = useRef<HTMLDivElement | null>(null);
  const imageCloseRef = useRef<HTMLButtonElement | null>(null);
  const imageTriggerRef = useRef<HTMLElement | null>(null);
  const sourceIdRef = useRef(sourceId);
  const currentSourceIdRef = useRef(sourceId);
  const routeItemRef = useRef({ sourceId, itemId });
  const detailActionVersionRef = useRef(0);
  const filterQuery = new URLSearchParams(
    Array.from(params).filter(([key]) => key.startsWith("f.")),
  ).toString();
  const activeSearchFilters = useMemo(
    () => readOnlineSearchFilterValues(new URLSearchParams(filterQuery), searchFilters),
    [filterQuery, searchFilters],
  );
  const selectedItemId = selected?.id ?? "";
  const listPage = list.page || page;
  const listPageCount = list.searchProgress ? listPage : list.pageCount;
  // An unfinished search may report 1 as a placeholder, not a ready page.
  const readyResultPages = page === 1 ? 0
    : list.pageCount > 1 && list.pageCount < page ? list.pageCount : null;
  // A source that does not say whether another page follows is read by its
  // page count. An unfinished search continues on its current page.
  const listHasMore = !list.searchProgress &&
    (list.hasMore ?? listPage < Math.max(1, listPageCount));
  const listParams = new URLSearchParams(params);
  listParams.delete("item");
  const listHref = `/sources?${listParams}`;
  const listReturn = readOnlineSourceReturn(location.state, "list");
  const [loadedListHref, setLoadedListHref] = useState("");
  const catalog = keyword && loadedListHref === listHref ? list.searchCatalog : undefined;
  const catalogBoards = catalog?.boards.filter((board) =>
    !activeSearchFilters.boards || activeSearchFilters.boards.split(",").includes(board.id),
  ) ?? [];
  const scopeComplete = catalog?.coverageComplete === true;
  const restoreTarget = useListingRestoreTarget({
    historyKey: itemId && listReturn ? listReturn.key : location.key,
    queryKey: listHref,
    pageSize: 1,
  });
  useListingScrollRestore({
    target: restoreTarget,
    queryKey: listHref,
    requestedCount: Math.max(1, list.items.length),
    feedToken: "",
    itemCount: loadedListHref === listHref && !listLoading ? list.items.length : 0,
    active: !itemId,
  });

  useLayoutEffect(() => {
    currentSourceIdRef.current = sourceId;
  }, [sourceId]);

  const updateParams = useCallback(
    (
      changes: Record<string, string | null>,
      options: { replace?: boolean; clearSearchFilters?: boolean } = {},
    ) => {
      setParams(
        (current) => {
          const next = options.clearSearchFilters
            ? clearOnlineSearchFilters(current)
            : new URLSearchParams(current);
          for (const [key, value] of Object.entries(changes)) {
            if (value === null || value === "") next.delete(key);
            else next.set(key, value);
          }
          return next;
        },
        {
          replace: options.replace,
          state: options.replace || (authorId && changes.author === undefined)
            ? location.state
            : undefined,
        },
      );
    },
    [authorId, location.state, setParams],
  );

  useEffect(() => {
    if (sourceIdRef.current === sourceId) return;
    sourceIdRef.current = sourceId;
    setList({ page: 1, pageCount: 1, items: [] });
    setLoadedListHref("");
    setListError("");
    setListLoading(false);
    setSelected(null);
    setExpandedImage(null);
    resetDetailActions();
    setLookupMode("search");
    setAuthorLookupDraft("");
    setAuthorLookupError("");
  }, [sourceId]);

  useEffect(() => {
    let controller: AbortController | undefined;
    setSourcesLoading(true);
    const refresh = () => {
      controller?.abort();
      const current = new AbortController();
      controller = current;
      setSourcesError("");
      fetchOnlineSources(current.signal)
        .then((items) => {
          if (current.signal.aborted) return;
          setSources(items);
          setSourcesLoaded(true);
          setSourcesError("");
        })
        .catch((error: unknown) => {
          if (current.signal.aborted) return;
          setSourcesError(
            error instanceof Error ? error.message : "在线源加载失败",
          );
        })
        .finally(() => {
          if (!current.signal.aborted) setSourcesLoading(false);
        });
    };
    const refreshWhenVisible = () => {
      if (document.visibilityState === "visible") refresh();
    };
    refresh();
    window.addEventListener(ONLINE_SOURCES_CHANGED_EVENT, refresh);
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", refreshWhenVisible);
    return () => {
      controller?.abort();
      window.removeEventListener(ONLINE_SOURCES_CHANGED_EVENT, refresh);
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", refreshWhenVisible);
    };
  }, []);

  useEffect(() => {
    if (!sourcesLoaded) return;
    if (sources.length === 0 && !sourceId) return;
    if (sources.some((source) => source.id === sourceId)) return;
    updateParams(
      {
        source: sources[0]?.id ?? null,
        category: null,
        item: null,
        author: null,
        authorName: null,
        q: null,
        page: null,
      },
      {
        replace: true,
        clearSearchFilters: true,
      },
    );
  }, [sourceId, sources, sourcesLoaded, updateParams]);

  useEffect(() => {
    if (!sourceId) {
      setCategories([]);
      setSearchFilters([]);
      setSearchEnabled(true);
      setAuthorLookupEnabled(false);
      setHomeSourceId("");
      setHomeLoading(false);
      setHomeError("");
      return;
    }
    if (!needsHome) return;
    const controller = new AbortController();
    setCategories([]);
    setSearchFilters([]);
    setSearchEnabled(true);
    setAuthorLookupEnabled(false);
    setHomeSourceId("");
    setHomeLoading(true);
    setHomeError("");
    fetchOnlineHome(sourceId, controller.signal)
      .then((home) => {
        if (controller.signal.aborted) return;
        setCategories(home.categories);
        setSearchFilters(home.searchFilters ?? []);
        setSearchEnabled(home.searchEnabled !== false);
        setAuthorLookupEnabled(home.authorLookup === true);
        setHomeLoading(false);
        setHomeSourceId(sourceId);
        setHomeError("");
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setCategories([]);
        setSearchFilters([]);
        setSearchEnabled(true);
        setAuthorLookupEnabled(false);
        setHomeLoading(false);
        setHomeSourceId(sourceId);
        setHomeError(error instanceof Error ? error.message : "分类加载失败");
      });
    return () => controller.abort();
  }, [sourceId, needsHome]);

  useEffect(() => {
    if (
      !sourceId ||
      njavDetailOnly ||
      homeLoading ||
      homeSourceId !== sourceId ||
      homeError ||
      categories.length === 0 ||
      keyword ||
      authorId ||
      lookupMode === "author"
    ) {
      return;
    }
    if (categories.some((category) => category.id === categoryId)) return;
    updateParams({ category: categories[0].id, page: null }, { replace: true });
  }, [
    authorId,
    categories,
    categoryId,
    homeError,
    homeLoading,
    homeSourceId,
    keyword,
    lookupMode,
    njavDetailOnly,
    sourceId,
    updateParams,
  ]);

  useEffect(() => {
    if (
      !sourceId ||
      njavDetailOnly ||
      homeLoading ||
      homeSourceId !== sourceId ||
      homeError ||
      (!searchEnabled && keyword && !authorId) ||
      (lookupMode === "author" && !authorId) ||
      (!keyword && !authorId && !categories.some((category) => category.id === categoryId))
    ) {
      return;
    }
    const controller = new AbortController();
    searchAutoRef.current = Boolean(keyword && !authorId);
    setSearchAuto(searchAutoRef.current);
    setSearchNotice("");
    setListError("");
    async function load() {
      let scanned = -1;
      let refresh = false;
      // Bound automatic work; never scan indefinitely for a sparse keyword.
      for (let round = 0; round < 5; round++) {
        setSearchRound(round + 1);
        setListLoading(true);
        const payload = await (authorId
          ? fetchOnlineAuthor(sourceId, authorId, page, controller.signal)
          : keyword
            ? fetchOnlineSearch(sourceId, keyword, page, activeSearchFilters, controller.signal, refresh)
            : fetchOnlineCategory(sourceId, categoryId, page, controller.signal));
        if (controller.signal.aborted) return;
        setList(payload);
        setLoadedListHref(listHref);
        setListLoading(false);
        const served = payload.page;
        if (served > 0 && served !== page) {
          updateParams({ page: served === 1 ? null : String(served) }, { replace: true });
          return;
        }
        if (!searchAutoRef.current) return;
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
          const timer = setTimeout(done, 1500);
          function done() {
            clearTimeout(timer);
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
    }
    void load()
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setListError(error instanceof Error ? error.message : "列表加载失败");
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setListLoading(false);
          setSearchAuto(false);
        }
      });
    return () => controller.abort();
  }, [
    activeSearchFilters,
    authorId,
    categories,
    categoryId,
    homeError,
    homeLoading,
    homeSourceId,
    keyword,
    listHref,
    listRequestVersion,
    lookupMode,
    njavDetailOnly,
    page,
    searchEnabled,
    sourceId,
  ]);

  useEffect(() => {
    if (
      !sourceId ||
      homeLoading ||
      homeSourceId !== sourceId ||
      searchEnabled
    ) {
      return;
    }
    const hasSearchFilters = Array.from(params.keys()).some((key) =>
      key.startsWith("f."),
    );
    if (!keyword && !hasSearchFilters) return;
    setKeywordDraft("");
    updateParams(
      { q: null, ...(keyword ? { page: null } : {}) },
      { clearSearchFilters: true },
    );
  }, [
    homeLoading,
    homeSourceId,
    keyword,
    params,
    searchEnabled,
    sourceId,
    updateParams,
  ]);

  useEffect(() => {
    setKeywordDraft(keyword);
  }, [keyword]);

  useEffect(() => {
    setAuthorLookupDraft(authorId);
    setLookupMode(authorId ? "author" : "search");
  }, [authorId]);

  useEffect(() => {
    setPageDraft(String(page));
  }, [page]);

  useEffect(() => {
    const previous = routeItemRef.current;
    if (previous.sourceId === sourceId && previous.itemId === itemId) return;
    routeItemRef.current = { sourceId, itemId };
    if (!sourceId || !itemId) {
      if (previous.itemId || previous.sourceId !== sourceId) {
        clearDetailState();
      }
      return;
    }
    if (previous.sourceId === sourceId && selected?.id === itemId) return;
    setExpandedImage(null);
    resetDetailActions();
    setDetail(null);
    setSelected(
      [...list.items, ...(detail?.recommendations ?? []), ...(detail?.similar ?? [])]
        .find((item) => item.id === itemId) ?? { id: itemId, title: itemId },
    );
  }, [detail, itemId, list.items, selected, sourceId]);

  useEffect(() => {
    setDetailJob(null);
    setDetailCancelLoading(false);
    if (!selectedItemId || !sourceId) {
      setDetail(null);
      setEpisodeId("");
      setPlayingEpisodeId("");
      setDetailLoading(false);
      setDetailError("");
      return;
    }
    const controller = new AbortController();
    detailControllerRef.current = controller;
    setDetail(null);
    setEpisodeId("");
    setDetailLoading(true);
    setDetailError("");
    setPlay(null);
    setPlayingEpisodeId("");
    setPlayLoading(false);
    setPlayError("");
    setDownloadLoading(false);
    setDownloadError("");
    setDownloadJobID("");
    fetchOnlineDetail(sourceId, selectedItemId, controller.signal, (job) => {
      if (!controller.signal.aborted) setDetailJob(job);
    })
      .then((payload) => {
        if (controller.signal.aborted) return;
        setDetail(payload);
        setEpisodeId(preferredEpisode(payload));
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setDetailError(error instanceof Error ? error.message : "详情加载失败");
      })
      .finally(() => {
        if (!controller.signal.aborted) setDetailLoading(false);
      });
    return () => {
      controller.abort();
      detailControllerRef.current = null;
    };
  }, [selectedItemId, sourceId]);

  useLayoutEffect(() => {
    if (!selectedItemId) return;
    watchPanelRef.current?.scrollTo({ top: 0, behavior: "instant" });
    watchPanelRef.current?.focus({ preventScroll: true });
  }, [sourceId, selectedItemId]);

  useLayoutEffect(() => {
    if (expandedImage) {
      imageCloseRef.current?.focus({ preventScroll: true });
    } else {
      if (imageTriggerRef.current?.isConnected) {
        imageTriggerRef.current.focus({ preventScroll: true });
      }
      imageTriggerRef.current = null;
    }
  }, [expandedImage]);

  useEffect(() => {
    if (!selected) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        if (expandedImage) setExpandedImage(null);
        else closeDetail();
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [expandedImage, selected]);

  useDocumentScrollLock(Boolean(selected));

  useEffect(() => {
    document.title = selected ? displayTitle(selected, detail) : "在线源";
  }, [selected, detail]);

  function selectSource(nextSourceId: string) {
    if (nextSourceId === sourceId) return;
    currentSourceIdRef.current = nextSourceId;
    setLookupMode("search");
    closeDetail(false);
    updateParams({
      source: nextSourceId,
      category: null,
      item: null,
      author: null,
      authorName: null,
      q: null,
      page: null,
    }, { clearSearchFilters: true });
  }

  function selectCategory(nextCategoryId: string) {
    if (nextCategoryId === categoryId && !keyword) return;
    setLookupMode("search");
    updateParams({
      category: nextCategoryId,
      author: null,
      authorName: null,
      q: null,
      page: null,
    }, { clearSearchFilters: true });
  }

  function changeLookupMode(nextMode: "search" | "author") {
    if (nextMode === "search" && !searchEnabled) return;
    if (nextMode === "author" && !authorLookupEnabled) return;
    if (nextMode === lookupMode) return;
    setLookupMode(nextMode);
    setList({ page: 1, pageCount: 1, items: [] });
    setListError("");
    setAuthorLookupError("");
    if (nextMode === "author") {
      setAuthorLookupDraft("");
      updateParams({
        q: null,
        category: null,
        author: null,
        authorName: null,
        page: null,
      }, { clearSearchFilters: true });
    } else {
      updateParams({
        author: null,
        authorName: null,
        category: null,
        page: null,
      }, { clearSearchFilters: true });
    }
  }

  function submitAuthorLookup(event: FormEvent) {
    event.preventDefault();
    const authorRoute = normalizeOnlineAuthorLookup(authorLookupDraft);
    if (!authorRoute) {
      setAuthorLookupError(
        authorLookupDraft.trim()
          ? "作者链接格式无效，请输入作者名称、路径、同站 URL 或路由 ID"
          : "请输入作者名称、路径、同站 URL 或路由 ID",
      );
      return;
    }
    setAuthorLookupError("");
    setLookupMode("author");
    updateParams({
      author: authorRoute,
      authorName: null,
      category: null,
      q: null,
      page: null,
    }, { clearSearchFilters: true });
  }

  function setSearchFilter(key: string, value: string | null) {
    setParams((current) => withOnlineSearchFilter(current, key, value));
  }

  function submitSearch(event: FormEvent) {
    event.preventDefault();
    if (!searchEnabled) return;
    setLookupMode("search");
    const nextKeyword = keywordDraft.trim();
    // A search that starts on a board reads that board, unless the reader
    // already chose the boards the search covers.
    const scope = boardScopeForSearch(
      searchFilters,
      activeSearchFilters,
      categoryId,
    );
    updateParams({
      q: nextKeyword || null,
      item: null,
      category: null,
      author: null,
      authorName: null,
      page: null,
      ...(scope ? { [`f.${scope.key}`]: scope.value } : {}),
    }, { clearSearchFilters: Boolean(authorId) });
  }

  function clearSearch() {
    setKeywordDraft("");
    setLookupMode("search");
    updateParams(
      { q: null, page: null, author: null, authorName: null },
      { clearSearchFilters: true },
    );
  }

  function submitPage(event: FormEvent) {
    event.preventDefault();
    goToPage(Number.parseInt(pageDraft, 10));
  }

  function goToPage(nextPage: number) {
    const maximum = Math.max(1, listPageCount);
    // A source that says that another page follows is asked for the page
    // that was wanted, including when its current search page is unfinished.
    const upper = listHasMore || list.searchProgress
      ? Math.max(maximum, nextPage || 1) : maximum;
    const normalized = Math.min(Math.max(1, nextPage || 1), upper);
    if (normalized === page) return;
    updateParams({ page: normalized === 1 ? null : String(normalized) });
    window.requestAnimationFrame(() => {
      listTopRef.current?.scrollIntoView({ block: "start" });
    });
  }

  function itemHref(id: string) {
    return onlineSourceItemHref(sourceId, id, params);
  }

  function returnTo(target: OnlineSourceReturn | null, fallback: string) {
    const delta = target ? navigationHistory.backDelta(location.key, target.key) : null;
    if (delta !== null) navigate(delta);
    else navigate(target?.href ?? fallback, { replace: true });
  }

  function backToPreviousPage() {
    returnTo(readOnlineSourceReturn(location.state, "from"), listHref);
  }

  function clearAuthor() {
    returnTo(readOnlineSourceReturn(location.state, "from"), `/sources?${new URLSearchParams({ source: sourceId })}`);
  }

  function clearDetailState() {
    setSelected(null);
    setDetail(null);
    setExpandedImage(null);
    resetDetailActions();
  }

  function closeDetail(clearItem = true) {
    clearDetailState();
    if (clearItem) returnTo(listReturn, listHref);
  }

  function resetDetailActions() {
    detailActionVersionRef.current += 1;
    setPlay(null);
    setPlayingEpisodeId("");
    setPlayLoading(false);
    setPlayError("");
    setDownloadLoading(false);
    setDownloadError("");
    setDownloadJobID("");
  }

  async function cancelDetailJob() {
    const controller = detailControllerRef.current;
    if (!detailJob || !controller || controller.signal.aborted || detailCancelLoading) return;
    setDetailCancelLoading(true);
    try {
      const job = await cancelOnlineDetailJob(detailJob.id, controller.signal);
      if (controller.signal.aborted) return;
      setDetailJob(job);
      if (job.state === "canceled" || job.state === "failed") {
        setDetailError(job.error || (job.state === "canceled" ? "详情任务已取消" : "详情加载失败"));
        setDetailLoading(false);
        setDetailCancelLoading(false);
        controller.abort();
      }
    } catch (error) {
      if (!controller.signal.aborted) {
        setDetailError(error instanceof Error ? error.message : "取消详情任务失败");
      }
    } finally {
      if (!controller.signal.aborted) setDetailCancelLoading(false);
    }
  }

  async function startPlay(playbackId?: string) {
    const requestedId = playbackId ?? episodeId;
    if (
      !selected ||
      !sourceId ||
      !detail ||
      !requestedId ||
      playLoading
    ) {
      return;
    }
    const requestVersion = detailActionVersionRef.current;
    setPlayLoading(true);
    setPlayError("");
    try {
      const payload = await fetchOnlineEpisodePlay(
        sourceId,
        detail,
        requestedId,
      );
      if (requestVersion !== detailActionVersionRef.current) return;
      if (!payload) return;
      setPlay(payload);
      setPlayingEpisodeId(requestedId);
    } catch (error) {
      if (requestVersion !== detailActionVersionRef.current) return;
      setPlayError(error instanceof Error ? error.message : "播放地址加载失败");
    } finally {
      if (requestVersion === detailActionVersionRef.current) {
        setPlayLoading(false);
      }
    }
  }

  const scope = usePublicAdmin();
  useLayoutEffect(() => {
    setDownloadLoading(false);
    setDownloadError("");
    setDownloadJobID("");
  }, [scope]);

  async function startDownload() {
    if (!scope) return;
    const requestedEpisode = detailEpisodes(detail).find(
      (episode) => episode.id === episodeId,
    );
    const isSingleVideoAlreadyTracked =
      sourceId === "91pinse" &&
      ((selected?.downloadedCount ?? 0) > 0 ||
        (selected?.downloadingCount ?? 0) > 0);
    if (
      !selected ||
      !sourceId ||
      !detail ||
      !episodeId ||
      !requestedEpisode ||
      detailLoading ||
      downloadLoading ||
      Boolean(downloadJobID) ||
      requestedEpisode.download ||
      isSingleVideoAlreadyTracked
    ) {
      return;
    }
    const requestVersion = detailActionVersionRef.current;
    const requestedEpisodeID = episodeId;
    const requestedItemID = selected.id;
    setDownloadLoading(true);
    setDownloadError("");
    setDownloadJobID("");
    try {
      const title =
        episodes.length > 1 && activeEpisode
          ? `${modalTitle} · ${activeEpisode.name}`
          : modalTitle;
      const job = await downloadOnlineVideo(sourceId, {
        id: requestedEpisodeID,
        itemId: detail.id,
        title,
        tags: [],
        originUrl: detail.originUrl,
        ...(detail.author ? { author: detail.author } : {}),
      }, scope.http.fetch);
      if (scope.signal.aborted) return;
      setList((current) => ({
        ...current,
        items: markOnlineItemDownloading(
          current.items,
          sourceId,
          currentSourceIdRef.current,
          requestedItemID,
        ),
      }));
      setSelected((current) =>
        currentSourceIdRef.current === sourceId &&
        current?.id === requestedItemID
          ? {
              ...current,
              downloadingCount: (current.downloadingCount ?? 0) + 1,
            }
          : current,
      );
      setDetail((current) => {
        if (
          currentSourceIdRef.current !== sourceId ||
          !current ||
          current.id !== detail.id
        ) {
          return current;
        }
        const markItemsDownloading = (items?: OnlineItem[]) =>
          items?.map((item) =>
            item.id === requestedItemID
              ? {
                  ...item,
                  downloadingCount: (item.downloadingCount ?? 0) + 1,
                }
              : item,
          );
        return {
          ...current,
          groups: current.groups.map((group) => ({
            ...group,
            episodes: group.episodes.map((episode) =>
              episode.id === requestedEpisodeID
                ? { ...episode, download: { state: "downloading" } }
                : episode,
            ),
          })),
          recommendations: markItemsDownloading(current.recommendations),
          similar: markItemsDownloading(current.similar),
        };
      });
      if (requestVersion !== detailActionVersionRef.current) return;
      setDownloadJobID(job.id);
    } catch (error) {
      if (scope.signal.aborted || requestVersion !== detailActionVersionRef.current) return;
      setDownloadError(
        error instanceof Error ? error.message : "创建下载任务失败",
      );
    } finally {
      if (!scope.signal.aborted && requestVersion === detailActionVersionRef.current) {
        setDownloadLoading(false);
      }
    }
  }

  function selectEpisode(nextEpisodeId: string) {
    if (
      !nextEpisodeId ||
      nextEpisodeId === episodeId ||
      playLoading ||
      !detailEpisodes(detail).some((episode) => episode.id === nextEpisodeId)
    ) {
      return;
    }
    const shouldResume = play !== null;
    setEpisodeId(nextEpisodeId);
    setPlay(null);
    setPlayingEpisodeId("");
    setPlayError("");
    setDownloadError("");
    setDownloadJobID("");
    if (shouldResume) void startPlay(nextEpisodeId);
  }

  const modalTitle = selected ? displayTitle(selected, detail) : "";
  const modalPoster = detail?.cover || selected?.cover || "";
  const modalAuthor = detail?.author;
  const episodes = detailEpisodes(detail);
  const activeEpisode = episodes.find((episode) => episode.id === episodeId);
  const isPostSource = sourceId === POST_SOURCE_ID;
  const isNjavSource = sourceId === "njavtv";
  const activeEpisodeDownloaded =
    activeEpisode?.download?.state === "downloaded" ||
    (sourceId === "91pinse" && (selected?.downloadedCount ?? 0) > 0);
  const activeEpisodeDownloading =
    activeEpisode?.download?.state === "downloading" ||
    (sourceId === "91pinse" && (selected?.downloadingCount ?? 0) > 0);
  const contentBlocks = detail?.contentBlocks ?? [];
  const usePostContentLayout = contentBlocks.length > 0;
  const hasSelectedEpisode = episodes.some((episode) => episode.id === episodeId);
  const originLink = safeExternalUrl(detail?.originUrl);
  const showDownloadAction = Boolean(scope) && episodes.length > 0;
  const noEpisodeStatus =
    detail && !detailLoading && episodes.length === 0 ? (
      <p className="online-source-content__unavailable" role="status">
        暂无可播放剧集
      </p>
    ) : null;
  const detailSummary = (
    <div className="online-source-modal__summary">
      <div className="online-source-modal__identity">
        <h2>{modalTitle}</h2>
        {(modalAuthor || detailLoading) && (
          <div className="online-source-modal__byline">
            {modalAuthor?.id && (
              <OnlineSourceLink
                className="online-source-author-link"
                to={onlineAuthorHref(sourceId, modalAuthor)}
              >
                <UserRound size={20} aria-hidden="true" />
                <span>{modalAuthor.name || "查看作者"}</span>
                <span className="online-source-author-link__hint">查看全部作品</span>
                <ChevronRight size={16} aria-hidden="true" />
              </OnlineSourceLink>
            )}
            {detailLoading && (
              <span className="online-source-status" role="status">
                <LoaderCircle size={14} className="is-spinning" aria-hidden="true" />
                {detailJob?.state === "queued"
                  ? `详情排队中，位置 ${detailJob.position}`
                  : detailJob?.state === "running" ? "详情处理中" : "详情加载中"}
              </span>
            )}
          </div>
        )}
        {!detailLoading && !modalAuthor?.id && (
          <span className="online-source-status">
            {modalAuthor?.name ? `${modalAuthor.name} · 暂无作者页` : "该源未提供作者信息"}
          </span>
        )}
      </div>
      <div className="online-source-modal__actions">
        {detailLoading && (detailJob?.state === "queued" || detailJob?.state === "running") && (
          <button type="button" onClick={() => void cancelDetailJob()} disabled={detailCancelLoading}>
            取消此详情（所有页面）
          </button>
        )}
        {showDownloadAction && (
          <button
            type="button"
            className="online-source-download"
            onClick={() => void startDownload()}
            disabled={
              detailLoading ||
              !detail ||
              downloadLoading ||
              Boolean(downloadJobID) ||
              activeEpisodeDownloaded ||
              activeEpisodeDownloading ||
              !episodeId ||
              !hasSelectedEpisode
            }
          >
            {downloadLoading ? (
              <LoaderCircle size={15} className="is-spinning" />
            ) : activeEpisodeDownloading ? (
              <LoaderCircle size={15} className="is-spinning" />
            ) : activeEpisodeDownloaded ? (
              <Check size={15} />
            ) : (
              <Download size={15} />
            )}
            {downloadLoading
              ? "正在加入"
              : activeEpisodeDownloading
                ? "下载中"
                : activeEpisodeDownloaded
                  ? "已下载"
                  : downloadJobID
                ? "已加入后台下载"
                : "下载当前视频"}
          </button>
        )}
        {downloadJobID && showDownloadAction && (
          <a href="/upload?mode=remote">查看下载进度</a>
        )}
        {originLink && (
          <a href={originLink} target="_blank" rel="noopener noreferrer">
            <ExternalLink size={14} />
            打开原始网页
          </a>
        )}
      </div>
    </div>
  );
  const detailFeedback = (
    <>
      {detailError && (
        <p className="online-source-error-text" role="alert">{detailError}</p>
      )}
      {playError && (
        <p className="online-source-error-text" role="alert">{playError}</p>
      )}
      {downloadError && (
        <p className="online-source-error-text" role="alert">{downloadError}</p>
      )}
    </>
  );
  const similarContent = detail?.similar && detail.similar.length > 0 && (
    <OnlineRelatedItems
      title={
        isNjavSource
          ? "更多推荐"
          : detail.author?.id &&
            detail.similar.every((item) => item.author?.id === detail.author?.id)
            ? "作者的其他视频"
            : "相似内容"
      }
      items={detail.similar}
      placement="similar"
      sourceId={sourceId}
      isPostSource={isPostSource}
      itemHref={itemHref}
    />
  );
  const showListEmpty =
    (catalog || (!listLoading && !listError)) && list.items.length === 0 && !homeLoading;
  const showAuthorLookupForm = authorLookupEnabled && lookupMode === "author";
  const listContextLabel = authorId
    ? `作者：${authorName || list.items.find((item) => item.author)?.author?.name || "未知"}`
    : keyword
      ? `搜索：${keyword}`
      : "";
  const listPager = (
    <OnlinePager
      page={listPage}
      pageCount={listPageCount}
      pageCountExact={list.pageCountExact !== false && !list.searchProgress}
      hasMore={listHasMore}
      pageDraft={pageDraft}
      loading={listLoading}
      onPageDraft={setPageDraft}
      onSubmit={submitPage}
      onPrevious={() => goToPage(page - 1)}
      onNext={() => goToPage(page + 1)}
    />
  );

  return (
    <>
    <div inert={Boolean(selected)} aria-hidden={selected ? true : undefined}>
    <AppShell mobileAutoHideNav>
      <div className="container page-section online-source-page">
        <header className="online-source-head">
          <div className="online-source-head__title">
            <Globe2 size={20} aria-hidden="true" />
            <h1>在线源</h1>
          </div>
          {sources.length > 0 && (
            <div
              className="online-source-switch"
              role="tablist"
              aria-label="在线源"
            >
              {sources.map((source) => (
                <button
                  key={source.id}
                  type="button"
                  role="tab"
                  aria-selected={source.id === sourceId}
                  className={source.id === sourceId ? "is-active" : ""}
                  onClick={() => selectSource(source.id)}
                >
                  {source.name}
                </button>
              ))}
            </div>
          )}
        </header>

        <div className="online-source-controls" ref={listTopRef}>
          {authorLookupEnabled && (
            <div className="online-source-mode-switch" role="group" aria-label="在线源查询方式">
              {searchEnabled && (
                <button
                  type="button"
                  aria-pressed={lookupMode === "search"}
                  className={lookupMode === "search" ? "is-active" : ""}
                  onClick={() => changeLookupMode("search")}
                >
                  <Search size={14} aria-hidden="true" />
                  视频搜索
                </button>
              )}
              <button
                type="button"
                aria-pressed={lookupMode === "author"}
                className={lookupMode === "author" ? "is-active" : ""}
                onClick={() => changeLookupMode("author")}
              >
                <UserRound size={14} aria-hidden="true" />
                作者查找
              </button>
            </div>
          )}

          {showAuthorLookupForm ? (
            <form className="online-source-author-search" onSubmit={submitAuthorLookup}>
              <UserRound size={16} aria-hidden="true" />
              <input
                value={authorLookupDraft}
                onChange={(event) => {
                  setAuthorLookupDraft(event.target.value);
                  setAuthorLookupError("");
                }}
                placeholder="作者名称、路径、同站 URL 或路由 ID"
                aria-label="作者名称、路径、同站 URL 或路由 ID"
              />
              <button type="submit">查作者</button>
            </form>
          ) : (
            searchEnabled && (
              <form className="online-source-search" onSubmit={submitSearch}>
                <Search size={16} aria-hidden="true" />
                <input
                  value={keywordDraft}
                  onChange={(event) => setKeywordDraft(event.target.value)}
                  placeholder="搜索"
                  aria-label="搜索在线源"
                />
                {keyword && (
                  <button type="button" onClick={clearSearch} aria-label="清空搜索">
                    <X size={15} />
                  </button>
                )}
                <button type="submit">搜索</button>
              </form>
            )
          )}

          {showAuthorLookupForm && authorLookupError && (
            <p className="online-source-error-text" role="alert">
              {authorLookupError}
            </p>
          )}

          {searchEnabled &&
            !showAuthorLookupForm &&
            keyword &&
            searchFilters.length > 0 && (
            <div className="online-source-search-filters" aria-label="搜索筛选">
              {searchFilters.map((filter) =>
                filter.type === "select" ? (
                  <label key={filter.key} className="online-source-search-filter">
                    <span>{filter.label}</span>
                    <select
                      value={activeSearchFilters[filter.key] ?? ""}
                      onChange={(event) =>
                        setSearchFilter(filter.key, event.target.value || null)
                      }
                      aria-label={filter.label}
                    >
                      {filter.options.map((option) => (
                        <option key={option.value} value={option.value}>
                          {option.label}
                        </option>
                      ))}
                    </select>
                  </label>
                ) : filter.type === "multi" ? (
                  <fieldset
                    key={filter.key}
                    className="online-source-search-filter is-multi"
                  >
                    <legend>{filter.label}</legend>
                    <div className="online-source-search-filter-options">
                      {filter.options.map((option) => (
                        <label
                          key={option.value}
                          className="online-source-search-filter-option"
                        >
                          <input
                            type="checkbox"
                            checked={activeMultiFilterValues(
                              activeSearchFilters[filter.key],
                            ).includes(option.value)}
                            onChange={() =>
                              setSearchFilter(
                                filter.key,
                                toggleMultiFilterValue(
                                  activeSearchFilters[filter.key],
                                  option.value,
                                  filter.options,
                                ),
                              )
                            }
                          />
                          <span>{option.label}</span>
                        </label>
                      ))}
                    </div>
                  </fieldset>
                ) : (
                  <label key={filter.key} className="online-source-search-filter is-toggle">
                    <input
                      type="checkbox"
                      checked={activeSearchFilters[filter.key] === filter.value}
                      onChange={(event) =>
                        setSearchFilter(
                          filter.key,
                          event.target.checked ? filter.value : null,
                        )
                      }
                    />
                    <span>{filter.label}</span>
                  </label>
                ),
              )}
            </div>
          )}

          <div className="online-source-toolbar">
            {authorId && (
              <div className="online-source-author-context">
                <button
                  type="button"
                  onClick={clearAuthor}
                  aria-label="返回上一页"
                  title="返回上一页"
                >
                  <ChevronLeft size={15} />
                </button>
                <span>{listContextLabel}</span>
              </div>
            )}
            <div className="online-source-categories">
              {homeLoading && categories.length === 0 ? (
                <span className="online-source-status">
                  <LoaderCircle size={14} className="is-spinning" />
                  分类加载中
                </span>
              ) : (
                categories.map((category) => (
                  <button
                    key={category.id}
                    type="button"
                    className={
                      !keyword && category.id === categoryId ? "is-active" : ""
                    }
                    onClick={() => selectCategory(category.id)}
                  >
                    {category.name}
                  </button>
                ))
              )}
            </div>
          </div>
        </div>

        {keyword && loadedListHref === listHref && (list.searchProgress || catalog) && (
          <div className="online-source-search-progress" role="status">
            {catalog ? (
              <div className="online-source-catalog">
                <strong>本地长期目录 · {scopeComplete ? "当前范围历史遍历完成" : "当前范围覆盖不完整"}</strong>
                <small>搜索范围：{catalogBoards.map((board) => board.name).join("、") || "未选择板块"} · 全目录已收录 {catalog.indexedItems} 条</small>
                <small>普通搜索只读本地；七个板块共同维护，筛选仅影响本地结果和下方展示。目录长期保留，维护失败不影响已收录内容。</small>
                <small>历史覆盖完成不代表源站内容始终最新；维护状态针对全部七个板块，范围外的覆盖与错误请切换全部板块查看。</small>
                <ul className="online-source-catalog-boards">
                  {catalogBoards.map((board) => (
                    <li key={board.id}>
                      <strong>{board.name} · {board.indexedPages} / {board.totalPages || "待确认"} 页 · {board.complete ? "首次历史遍历完成" : "历史覆盖不完整"}</strong>
                      <small>{({ build: "历史建库", refresh: "最新前缀更新", review: "历史复查", idle: "空闲" })[board.phase]} · 下次第 {board.nextPage} 页</small>
                      <small>最新前缀检查：{catalogTime(board.checkedAt)} · 历史复查：{catalogTime(board.reviewedAt)}</small>
                      {board.error && <small className="online-source-catalog-error">维护暂停：{board.error}（本地结果仍可读取）</small>}
                    </li>
                  ))}
                </ul>
                <small>{catalog.maintenanceNeeded
                  ? `全目录维护${searchAuto ? listLoading ? "正在请求" : "等待下轮请求" : "已暂停"} · 本轮第 ${searchRound} / 5 次请求`
                  : "全目录本轮无需维护"}</small>
                <small>{searchNotice || "先展示本地结果，仅在需要维护时自动续查；每轮最多 5 次请求，可暂停后继续。"}</small>
              </div>
            ) : list.searchProgress && <span>
              <strong>{`尚未搜完 · ${listError ? "请求失败" : searchAuto
                ? listLoading ? "正在请求" : "等待下轮请求"
                : listLoading ? "已暂停 · 正在保存进度" : "已暂停"} · 目标结果第 ${page} 页`}</strong>
              <small>{`本轮第 ${searchRound} / 5 次请求 · ${readyResultPages === null
                ? "已就绪结果页数待确认" : `已就绪 ${readyResultPages} 个结果页`}`}</small>
              已检查源站 {list.searchProgress.scannedPages}
              {list.searchProgress.totalPages ? ` / ${list.searchProgress.totalPages}` : ""} 个列表页（不是结果页码）
              <small>{searchNotice || "自动续查最多 5 次，间隔 1.5 秒；可暂停后继续。"}</small>
            </span>}
            {(!catalog || catalog.maintenanceNeeded) && <button
              type="button"
              aria-label={catalog ? searchAuto ? "暂停维护" : "继续维护" : searchAuto ? "暂停搜索" : "继续搜索"}
              disabled={listLoading && !searchAuto}
              onClick={() => {
                if (searchAuto) {
                  searchAutoRef.current = false;
                  setSearchAuto(false);
                  setSearchNotice(catalog
                    ? "已手动暂停目录维护；进行中的请求会保存进度后停止，本地结果仍可读取。"
                    : "已手动暂停自动续查；进行中的请求会保存进度后停止。");
                } else {
                  setListRequestVersion((value) => value + 1);
                }
              }}
            >
              <RefreshCw size={15} className={listLoading ? "is-spinning" : ""} aria-hidden="true" />
              {searchAuto ? catalog ? "暂停维护" : "暂停搜索" : listLoading ? "正在保存进度" : catalog ? "继续维护" : "继续搜索"}
            </button>}
          </div>
        )}
        {catalog && listError && <OnlineError message={`${listError}；目录维护未完成，以下本地结果仍可读取。`} />}
        {loadedListHref === listHref && list.searchProgress && (
          <div className="online-source-pending-pager">{listPager}</div>
        )}
        {sourcesLoaded && sourcesError && <OnlineError message={sourcesError} />}
        {sourcesLoading ? (
          <OnlineSkeleton />
        ) : !sourcesLoaded && sourcesError ? (
          <OnlineError message={sourcesError} />
        ) : sources.length === 0 ? (
          <AdminEmptyVisual
            variant="empty"
            text="没有配置在线源"
            className="admin-empty-state admin-empty-state--plain"
          />
        ) : homeError ? (
          <OnlineError message={homeError} />
        ) : (homeLoading || listLoading) && list.items.length === 0 && !catalog ? (
          <OnlineSkeleton />
        ) : listError && !catalog ? (
          <OnlineError message={listError} />
        ) : showListEmpty ? (
          <AdminEmptyVisual
            variant={showAuthorLookupForm && !authorId ? "empty" : "no-results"}
            text={
              showAuthorLookupForm && !authorId
                ? "输入作者名称或路径后查看作品"
                : authorId
                  ? "该作者暂无视频"
                  : keyword
                    ? catalog
                      ? scopeComplete ? "本地目录暂无匹配；不代表源站没有结果" : "本地目录暂无匹配，当前范围覆盖不完整；不代表源站没有结果"
                      : list.searchProgress ? "尚未搜完" : "未查询到"
                    : "当前分类没有内容"
            }
            className="admin-empty-state admin-empty-state--plain"
          />
        ) : (
          <div className="online-source-grid">
            {list.items.map((item, index) => (
              <OnlineCard
                key={item.id}
                item={item}
                eager={index < 4}
                sourceId={sourceId}
                isPostSource={isPostSource}
                itemHref={itemHref}
              />
            ))}
          </div>
        )}

        {list.items.length > 0 && !list.searchProgress && (
          <div className="online-source-bottom-pager">
            {listPager}
          </div>
        )}
      </div>
    </AppShell>
    </div>

      {selected && (
        <div
          className="online-source-modal"
          role="dialog"
          aria-modal="true"
          aria-label={modalTitle}
          inert={Boolean(expandedImage)}
          aria-hidden={expandedImage ? true : undefined}
          onKeyDown={(event) => {
            if (event.key !== "Tab" || expandedImage) return;
            const controls = Array.from(event.currentTarget.querySelectorAll<HTMLElement>(
              'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), summary, [tabindex="0"]',
            )).filter((element) => element.getClientRects().length > 0);
            const first = controls[0];
            const last = controls[controls.length - 1];
            if (event.shiftKey && (document.activeElement === first || document.activeElement === watchPanelRef.current)) {
              event.preventDefault();
              last?.focus();
            } else if (!event.shiftKey && document.activeElement === last) {
              event.preventDefault();
              first?.focus();
            }
          }}
          onMouseDown={(event) => {
            if (event.target === event.currentTarget) closeDetail();
          }}
        >
          <div className="online-source-modal__panel" ref={watchPanelRef} tabIndex={-1}>
            <header className="online-source-watchbar">
              <button
                type="button"
                className="online-source-modal__back"
                onClick={backToPreviousPage}
                aria-label="返回上一页"
                title="返回上一页"
              >
                <ArrowLeft size={18} aria-hidden="true" />
                <span>返回</span>
              </button>
              <span className="online-source-watchbar__source">
                {sources.find((source) => source.id === sourceId)?.name || "在线源"}
              </span>
              {homeSourceId === sourceId && searchEnabled && (
                <form className="online-source-watch-search" role="search" aria-label="在当前源搜索" onSubmit={submitSearch}>
                  <Search size={17} aria-hidden="true" />
                  <input
                    value={keywordDraft}
                    onChange={(event) => setKeywordDraft(event.target.value)}
                    placeholder="在当前源找视频"
                    aria-label="在当前源找视频"
                  />
                  <button type="submit">搜索</button>
                </form>
              )}
              <button
                type="button"
                className="online-source-modal__close"
                onClick={() => closeDetail()}
                aria-label="返回视频列表"
              >
                <span>返回列表</span>
                <X size={18} aria-hidden="true" />
              </button>
            </header>

            <div className={`online-source-modal__layout${isNjavSource ? " online-source-modal__layout--njav" : ""}`}>
              <div className="online-source-modal__primary">
                {usePostContentLayout ? (
                  <article className="online-source-post">
                    <div className="online-source-modal__meta">
                      {detailSummary}
                      <OnlineContentBlocks
                        blocks={contentBlocks}
                        episodes={episodes}
                        episodeId={episodeId}
                        playingEpisodeId={playingEpisodeId}
                        play={play}
                        playLoading={playLoading}
                        poster={modalPoster}
                        title={modalTitle}
                        onPlay={(id) => void startPlay(id)}
                        onSelectEpisode={selectEpisode}
                        itemHref={itemHref}
                        onZoomImage={(url, alt, trigger) => {
                          imageTriggerRef.current = trigger;
                          setExpandedImage({ url, alt });
                        }}
                      />
                      {episodes.some((episode) => episode.download) && (
                        <OnlineEpisodeOptions
                          episodes={episodes}
                          episodeId={episodeId}
                          playLoading={playLoading}
                          onSelectEpisode={selectEpisode}
                        />
                      )}
                      {detailFeedback}
                    </div>
                  </article>
                ) : (
                  <>
                    {hasSelectedEpisode && (
                      <div className="online-source-player">
                        {play && playingEpisodeId === episodeId ? (
                          <VideoPlayer
                            key={play.sessionId}
                            src={play.url}
                            poster={modalPoster}
                            title={
                              play.title ||
                              (activeEpisode
                                ? `${modalTitle} · ${activeEpisode.name}`
                                : modalTitle)
                            }
                          />
                        ) : (
                          <button
                            type="button"
                            className="online-source-player__launch"
                            onClick={() => void startPlay()}
                            disabled={playLoading}
                            aria-label={playLoading ? "正在加载播放地址" : `播放：${modalTitle}`}
                          >
                            {modalPoster && <img src={modalPoster} alt="" />}
                            <span className="online-source-player__shade" />
                            <span className="online-source-player__action">
                              {playLoading ? (
                                <LoaderCircle size={30} className="is-spinning" />
                              ) : (
                                <Play size={30} fill="currentColor" />
                              )}
                            </span>
                          </button>
                        )}
                      </div>
                    )}

                    <div className="online-source-modal__meta">
                      {detailSummary}
                      {(episodes.length > 1 ||
                        episodes.some((episode) => episode.download)) && (
                        <OnlineEpisodeOptions
                          episodes={episodes}
                          episodeId={episodeId}
                          playLoading={playLoading}
                          onSelectEpisode={selectEpisode}
                        />
                      )}
                      {detail?.description && (
                        <details className="online-source-modal__description">
                          <summary>视频简介</summary>
                          <p>{detail.description}</p>
                        </details>
                      )}
                      {detailFeedback}
                    </div>
                  </>
                )}
                {noEpisodeStatus}
              </div>

              {detail?.recommendations && detail.recommendations.length > 0 && (
                <OnlineRelatedItems
                  title="相关推荐"
                  items={detail.recommendations}
                  placement="rail"
                  sourceId={sourceId}
                  isPostSource={isPostSource}
                  itemHref={itemHref}
                />
              )}
              {detail && !detailLoading && !detail.recommendations?.length && !detail.similar?.length && (
                <section className="online-source-related online-source-related--empty" aria-label="相关推荐">
                  <h3>相关推荐</h3>
                  <p>该源暂未提供推荐内容。</p>
                  <button type="button" className="online-source-related__browse" onClick={() => closeDetail()}>
                    返回列表继续浏览 <ChevronRight size={16} aria-hidden="true" />
                  </button>
                </section>
              )}
              {isNjavSource && similarContent}
            </div>

            {!isNjavSource && similarContent}
          </div>
        </div>
      )}
      {expandedImage && selected && (
        <div
          className="online-source-image-viewer"
          role="dialog"
          aria-modal="true"
          aria-label={expandedImage.alt || "图片预览"}
          onKeyDown={(event) => {
            if (event.key !== "Tab") return;
            event.preventDefault();
            imageCloseRef.current?.focus({ preventScroll: true });
          }}
          onMouseDown={(event) => {
            if (event.target !== event.currentTarget) return;
            event.preventDefault();
            setExpandedImage(null);
          }}
        >
          <button
            type="button"
            className="online-source-image-viewer__close"
            ref={imageCloseRef}
            onClick={() => setExpandedImage(null)}
            aria-label="关闭图片预览"
            title="关闭图片预览"
          >
            <X size={20} />
          </button>
          <img
            src={expandedImage.url}
            alt={expandedImage.alt}
            decoding="async"
          />
        </div>
      )}
    </>
  );
}

function OnlineContentBlocks({
  blocks,
  episodes,
  episodeId,
  playingEpisodeId,
  play,
  playLoading,
  poster,
  title,
  onPlay,
  onSelectEpisode,
  itemHref,
  onZoomImage,
}: {
  blocks: OnlineContentBlock[];
  episodes: OnlineEpisode[];
  episodeId: string;
  playingEpisodeId: string;
  play: OnlinePlay | null;
  playLoading: boolean;
  poster: string;
  title: string;
  onPlay: (id: string) => void;
  onSelectEpisode: (id: string) => void;
  itemHref: (id: string) => string;
  onZoomImage: (url: string, alt: string, trigger: HTMLElement) => void;
}) {
  return (
    <div className="online-source-content">
      {blocks.map((block, blockIndex) => {
        if (block.type === "paragraph" || block.type === "quote") {
          const runs = block.runs.map((run, runIndex) => {
            const key = `${blockIndex}-${runIndex}`;
            const postId = run.postId;
            if (postId) {
              return (
                <OnlineSourceLink
                  key={key}
                  className="online-source-content__post-link"
                  to={itemHref(postId)}
                >
                  {run.text}
                </OnlineSourceLink>
              );
            }
            const externalUrl = safeExternalUrl(run.url);
            if (externalUrl) {
              return (
                <a
                  key={key}
                  href={externalUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {run.text}
                </a>
              );
            }
            return <span key={key}>{run.text}</span>;
          });
          return block.type === "quote" ? (
            <blockquote
              key={blockIndex}
              className="online-source-content__quote"
            >
              {runs}
            </blockquote>
          ) : (
            <p key={blockIndex} className="online-source-content__paragraph">
              {runs}
            </p>
          );
        }

        if (block.type === "image") {
          const alt = block.alt ?? "";
          const postId = block.postId;
          const openImage = (event: MouseEvent<HTMLButtonElement>) => onZoomImage(block.url, alt, event.currentTarget);
          return (
            <figure key={blockIndex} className="online-source-content__image">
              {postId ? (
                <OnlineSourceLink
                  className="online-source-content__image-action"
                  aria-label={`打开帖子：${alt || postId}`}
                  to={itemHref(postId)}
                >
                  <img
                    src={block.url}
                    alt={alt}
                    loading="lazy"
                    decoding="async"
                  />
                </OnlineSourceLink>
              ) : (
                <button
                  type="button"
                  className="online-source-content__image-action"
                  aria-label={`放大图片：${alt || "图片"}`}
                  onClick={openImage}
                >
                  <img
                    src={block.url}
                    alt={alt}
                    loading="lazy"
                    decoding="async"
                  />
                </button>
              )}
              {postId && (
                <button
                  type="button"
                  className="online-source-content__zoom"
                  aria-label={`放大图片：${alt || "图片"}`}
                  title="放大图片"
                  onClick={openImage}
                >
                  <ZoomIn size={17} />
                </button>
              )}
            </figure>
          );
        }

        if (block.type === "divider") {
          return <hr key={blockIndex} className="online-source-content__divider" />;
        }
        if (block.type !== "video") return null;

        const episode = episodes.find((item) => item.id === block.episodeId);
        if (!episode) {
          return (
            <p
              key={blockIndex}
              className="online-source-content__unavailable"
              role="status"
            >
              视频暂无可播放集数
            </p>
          );
        }
        const firstBlockIndex = blocks.findIndex(
          (candidate) =>
            candidate.type === "video" &&
            candidate.episodeId === episode.id,
        );
        if (episode.id === episodeId && firstBlockIndex !== blockIndex) {
          return (
            <p
              key={blockIndex}
              className="online-source-content__unavailable"
              role="status"
            >
              该视频集已在正文其他位置显示
            </p>
          );
        }
        if (episode.id !== episodeId) {
          return (
            <button
              key={blockIndex}
              type="button"
              className="online-source-content__episode"
              onClick={() => onSelectEpisode(episode.id)}
              disabled={playLoading}
            >
              <Play size={15} fill="currentColor" aria-hidden="true" />
              {episode.name}
            </button>
          );
        }

        const isPlaying = play !== null && playingEpisodeId === episode.id;
        return (
          <div
            key={blockIndex}
            className="online-source-content__video"
            aria-label={`视频：${episode.name}`}
          >
            {isPlaying ? (
              <VideoPlayer
                key={play.sessionId}
                src={play.url}
                poster={poster}
                title={play.title || `${title} · ${episode.name}`}
              />
            ) : (
              <button
                type="button"
                className="online-source-content__launch"
                onClick={() => onPlay(episode.id)}
                disabled={playLoading}
                aria-label={`播放：${episode.name}`}
              >
                {poster && <img src={poster} alt="" />}
                <span className="online-source-player__shade" />
                <span className="online-source-player__action">
                  {playLoading ? (
                    <LoaderCircle size={30} className="is-spinning" />
                  ) : (
                    <Play size={30} fill="currentColor" />
                  )}
                </span>
              </button>
            )}
          </div>
        );
      })}
    </div>
  );
}

function OnlineEpisodeOptions({
  episodes,
  episodeId,
  playLoading,
  onSelectEpisode,
}: {
  episodes: OnlineEpisode[];
  episodeId: string;
  playLoading: boolean;
  onSelectEpisode: (id: string) => void;
}) {
  return (
    <div className="online-source-episodes" role="group" aria-label="视频列表">
      {episodes.map((episode) => {
        const state = episode.download?.state;
        const videoHref =
          state === "downloaded"
            ? safeLocalVideoHref(episode.download?.videoHref)
            : null;
        return (
          <div className="online-source-episode" key={episode.id}>
            <button
              type="button"
              className={episode.id === episodeId ? "is-active" : ""}
              aria-pressed={episode.id === episodeId}
              onClick={() => onSelectEpisode(episode.id)}
              disabled={playLoading}
            >
              <span>{episode.name}</span>
              {state && (
                <span className={`online-source-episode__status is-${state}`}>
                  {state === "downloaded" ? "已下载" : "下载中"}
                </span>
              )}
            </button>
            {videoHref && (
              <Link
                className="online-source-episode__local"
                to={videoHref}
                aria-label={`打开本地视频：${episode.name}`}
              >
                <ArrowUpRight size={13} aria-hidden="true" />
                本地视频
              </Link>
            )}
          </div>
        );
      })}
    </div>
  );
}

function OnlineCard({
  item,
  eager,
  sourceId,
  isPostSource,
  itemHref,
}: {
  item: OnlineItem;
  eager: boolean;
  sourceId: string;
  isPostSource: boolean;
  itemHref: (id: string) => string;
}) {
  const author = item.author;
  const [failedPreview, setFailedPreview] = useState("");
  const thumbRef = useRef<HTMLSpanElement>(null);
  const inView = useInViewport(thumbRef, Boolean(item.cover || item.previewSrc));
  const { ref: coverRef, failed: coverFailed } = useOnlineCover(item.cover, inView);
  const { search } = useLocation();
  const {
    previewEnabled, previewState, shouldRenderPreview, showPreviewLoader,
    videoRef, startPreview, stopPreview, handlePreviewPlay, finishPreviewLoader,
  } = useCardPreview({
    id: `${sourceId}:${item.id}`, src: item.previewSrc, inView,
    active: !isPostSource && failedPreview !== item.previewSrc,
  });
  useEffect(() => stopPreview(), [search, stopPreview]);
  const downloadStatuses = onlineItemDownloadStatuses(item, sourceId);
  const seconds = item.durationSeconds;
  const duration = seconds !== undefined && Number.isSafeInteger(seconds) && seconds > 0
    ? `${Math.floor(seconds / 3600)}:${String(Math.floor(seconds / 60) % 60).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`
    : "";
  return (
    <article className={`online-source-card${previewState === "playing" ? " is-previewing" : ""}`}>
      <OnlineSourceLink className="online-source-card__main" to={itemHref(item.id)} onClick={stopPreview}>
        <span
          ref={thumbRef}
          className="online-source-card__thumb"
          onPointerEnter={(event) => { if (event.pointerType === "mouse") startPreview(); }}
          onPointerLeave={stopPreview}
          onPointerCancel={stopPreview}
        >
          {item.cover && (
            <img
              ref={coverRef}
              src={item.cover}
              alt=""
              loading={eager ? "eager" : "lazy"}
              decoding="async"
              style={coverFailed ? { opacity: 0 } : undefined}
            />
          )}
          {(!item.cover || coverFailed) && (
            <span className="online-source-card__placeholder">
              <Globe2 size={24} />
            </span>
          )}
          {previewEnabled && shouldRenderPreview && item.previewSrc && (
            <PreviewVideo
              ref={videoRef}
              src={item.previewSrc}
              state={previewState}
              onPlay={handlePreviewPlay}
              onEnded={stopPreview}
              onError={() => { setFailedPreview(item.previewSrc ?? ""); stopPreview(); }}
            />
          )}
          {previewEnabled && shouldRenderPreview && showPreviewLoader && (
            <PreviewLoader onFinish={finishPreviewLoader} />
          )}
          {item.remark && (
            <span className="online-source-card__remark">{item.remark}</span>
          )}
          {(duration || Boolean(item.badges?.length)) && (
            <span className="online-source-card__metadata">
              {Boolean(item.badges?.length) && (
                <span className="online-source-card__badges">
                  {item.badges?.map((badge) => (
                    <span key={badge} className="online-source-card__badge" data-badge={badge}>
                      {CARD_BADGE_LABELS[badge]}
                    </span>
                  ))}
                </span>
              )}
              {duration && <span className="online-source-card__duration" aria-label={`时长 ${duration}`}>{duration}</span>}
            </span>
          )}
          <span className="online-source-card__open">
            {isPostSource ? (
              <ArrowUpRight size={18} aria-hidden="true" />
            ) : (
              <Play size={18} fill="currentColor" aria-hidden="true" />
            )}
          </span>
        </span>
        <span className="online-source-card__title">{item.title}</span>
      </OnlineSourceLink>
      {downloadStatuses.length > 0 && (
        <div className="online-source-card__download-status" aria-label="下载状态">
          {downloadStatuses.map((status) => {
            const downloading = status.startsWith("下载中");
            return (
              <span
                key={status}
                className={downloading ? "is-downloading" : "is-downloaded"}
              >
                {downloading ? (
                  <LoaderCircle size={12} className="is-spinning" />
                ) : (
                  <Check size={12} />
                )}
                {status}
              </span>
            );
          })}
        </div>
      )}
      {author?.id ? (
        <OnlineSourceLink
          className="online-source-card__author"
          to={onlineAuthorHref(sourceId, author)}
        >
          <UserRound size={13} />
          <span>{author.name}</span>
        </OnlineSourceLink>
      ) : author?.name ? (
        <span className="online-source-card__author">{author.name}</span>
      ) : null}
    </article>
  );
}

function OnlineRelatedItems({
  title,
  items,
  placement,
  sourceId,
  isPostSource,
  itemHref,
}: {
  title: string;
  items: OnlineItem[];
  placement: "rail" | "similar";
  sourceId: string;
  isPostSource: boolean;
  itemHref: (id: string) => string;
}) {
  return (
    <section
      className={`online-source-related online-source-related--${placement}`}
      aria-label={title}
    >
      <div className="online-source-related__heading">
        <h3>{title}</h3>
        <span>{items.length}</span>
      </div>
      <div className="online-source-grid">
        {items.map((item) => (
          <OnlineCard
            key={item.id}
            item={item}
            eager={false}
            sourceId={sourceId}
            isPostSource={isPostSource}
            itemHref={itemHref}
          />
        ))}
      </div>
    </section>
  );
}

function OnlinePager({
  page,
  pageCount,
  pageCountExact,
  hasMore,
  pageDraft,
  loading,
  onPageDraft,
  onSubmit,
  onPrevious,
  onNext,
}: {
  page: number;
  pageCount: number;
  pageCountExact: boolean;
  hasMore: boolean;
  pageDraft: string;
  loading: boolean;
  onPageDraft: (value: string) => void;
  onSubmit: (event: FormEvent) => void;
  onPrevious: () => void;
  onNext: () => void;
}) {
  const maximum = Math.max(1, pageCount);
  return (
    <div className="online-source-pager" aria-label="分页">
      <button
        type="button"
        onClick={onPrevious}
        disabled={loading || page <= 1}
        aria-label="上一页"
      >
        <ChevronLeft size={16} />
      </button>
      <form onSubmit={onSubmit}>
        <input
          value={pageDraft}
          onChange={(event) =>
            onPageDraft(event.target.value.replace(/\D/g, ""))
          }
          inputMode="numeric"
          aria-label="页码"
          title={pageCountExact ? "输入页码并按回车" : "输入目标结果页并按回车，系统将自动续查"}
        />
        <span>/ {pageCountExact ? maximum : "总数待定"}</span>
        <button type="submit" aria-label="跳转页码">前往</button>
      </form>
      <button
        type="button"
        onClick={onNext}
        disabled={loading || !hasMore}
        aria-label="下一页"
      >
        <ChevronRight size={16} />
      </button>
      {loading && (
        <RefreshCw size={14} className="is-spinning" aria-hidden="true" />
      )}
    </div>
  );
}

function OnlineSkeleton() {
  return (
    <div className="online-source-grid" aria-busy="true">
      {Array.from({ length: 12 }, (_, index) => (
        <div key={index} className="online-source-skeleton">
          <span />
          <span />
        </div>
      ))}
    </div>
  );
}

function OnlineError({ message }: { message: string }) {
  return (
    <div className="online-source-error" role="alert">
      <strong>加载失败</strong>
      <span>{message}</span>
    </div>
  );
}
