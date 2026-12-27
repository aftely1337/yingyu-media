import { attribution, BrandMark, siteName } from "@/brand";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type FormEvent, type KeyboardEvent as ReactKeyboardEvent, type MouseEvent as ReactMouseEvent } from "react";
import { Link, Outlet, useLocation, useNavigate } from "react-router";
import {
  ArrowRight,
  Bookmark,
  Check,
  FolderOpen,
  Heart,
  History,
  Info,
  Layers,
  LibraryBig,
  ListVideo,
  LogOut,
  Menu,
  Moon,
  Play,
  Search,
  Sun,
  User,
  X,
} from "lucide-react";
import { client } from "@/client";
import { useAuth } from "@/admin/AuthContext";
import { applyThemePreference, type ThemePreference } from "@/lib/theme";
import { useIsolatedPreview } from "@/lib/isolatedPreview";
import { useCurrentTheme } from "@/lib/useCurrentTheme";
import { useThemePreference } from "@/lib/useThemePreference";
import { categoryLabel, collectionLink, formatBytes, seriesLink, subjectLink, workLink } from "./format";
import {
  GLOBAL_SEARCH_VIDEO_LIMIT,
  globalSearchVideoSuggestions,
  stepGlobalSearchIndex,
  type GlobalSearchVideoSuggestion,
} from "./globalSearch";
import { errorMessage, useAsyncData } from "./hooks";
import { scheduleFocusRestore, scheduleScrollRestore } from "./navigationMemory";
import { V2OverlayContext } from "./overlayContext";
import { V2Dialog } from "./shared";
import { useUserData } from "./userData";
import { useWatchAccount } from "./useWatchStore";
import { LIBRARY_PAGE_SIZE } from "./urlState";

type SearchAction = {
  key: string;
  to: string;
  state?: Record<string, unknown>;
  focusResults?: boolean;
};

type Suggestions = {
  query: string;
  loading: boolean;
  videos: GlobalSearchVideoSuggestion[];
  works: { id: string; title: string; meta: string }[];
  collections: { id: string; title: string; meta: string }[];
  subjects: { id: string; title: string; meta: string }[];
  series: { id: string; title: string; meta: string }[];
};

const EMPTY_SUGGESTIONS: Suggestions = {
  query: "",
  loading: false,
  videos: [],
  works: [],
  collections: [],
  subjects: [],
  series: [],
};

const NAV_LINKS = [
  { to: "/", label: "首页", key: "home" },
  { to: "/shorts", label: "短视频", key: "shorts" },
  { to: "/library", label: "作品库", key: "library" },
  { to: "/library/online", label: "在线资源", key: "sources" },
];

const THEME_OPTIONS: { value: ThemePreference; label: string; desc: string }[] = [
  { value: "auto", label: "跟随系统", desc: "系统切换时实时跟随" },
  { value: "light", label: "白色", desc: "中性白底、黑字" },
  { value: "dark", label: "黑色", desc: "中性黑底、白字" },
];

const SECONDARY_LINKS = [
  { to: "/library/collections", label: "合集", key: "collections" },
  { to: "/library/subjects", label: "作者与来源", key: "subjects" },
  { to: "/library/series", label: "系列", key: "series" },
  { to: "/library/watch-later", label: "稍后观看", key: "watch-later" },
  { to: "/library/queue", label: "播放队列", key: "queue" },
  { to: "/library/history", label: "历史记录", key: "history" },
  { to: "/list", label: "旧版视频", key: "legacy" },
];

function activeNavKey(pathname: string): string {
  if (pathname === "/") return "home";
  if (pathname === "/shorts") return "shorts";
  if (pathname.startsWith("/library/collections")) return "library";
  if (pathname.startsWith("/library/subjects")) return "library";
  if (pathname.startsWith("/library/series")) return "library";
  if (pathname.startsWith("/library/favorites")) return "library";
  if (pathname.startsWith("/library/watch-later")) return "library";
  if (pathname.startsWith("/library/queue")) return "library";
  if (pathname.startsWith("/library/history")) return "library";
  if (pathname.startsWith("/library/online")) return "sources";
  if (pathname.startsWith("/library")) return "library";
  if (pathname.startsWith("/sources")) return "sources";
  if (pathname === "/list" || pathname.startsWith("/video/")) return "legacy";
  return "";
}

function playerOriginLabel(path: string, search: string) {
  if (path.startsWith("/library/works/")) return "作品详情";
  if (path === "/library/favorites") return "收藏";
  if (path === "/library/history") return "历史记录";
  if (path === "/library/watch-later") return "稍后观看";
  if (path === "/library/queue") return "播放队列";
  if (new URLSearchParams(search).get("q")) return "搜索结果";
  return path === "/" ? "首页" : "作品库";
}

export default function V2Layout() {
  const location = useLocation();
  const playing = location.pathname.startsWith("/library/works/") && new URLSearchParams(location.search).get("play") === "1";
  const origin = useRef<{ key: string; label: string; href: string } | undefined>(undefined);
  useLayoutEffect(() => {
    if (!playing) {
      origin.current = {
        key: location.key,
        href: location.pathname + location.search + location.hash,
        label: playerOriginLabel(location.pathname, location.search),
      };
    }
  }, [location, playing]);
  const playerOrigin = playing ? origin.current : undefined;
  const navigate = useNavigate();
  const { status, userId, username, isAdmin, logout } = useAuth();
  const { summary } = useUserData();
  const watch = useWatchAccount();
  const theme = useCurrentTheme();
  const { pref: themePref, setPref: setThemePref } = useThemePreference();
  const isolatedState = useIsolatedPreview();
  // Hidden while the public policy is loading so an isolated preview never
  // exposes legacy links; the normal site shows them once the probe resolves.
  const showLegacy = isolatedState.status === "ready" && !isolatedState.isolated;
  const [pageInert, setPageInert] = useState(false);
  const [navOpen, setNavOpen] = useState(false);
  const [themeMenuOpen, setThemeMenuOpen] = useState(false);
  const themeWrapRef = useRef<HTMLDivElement>(null);
  const [accountMenuOpen, setAccountMenuOpen] = useState(false);
  const [loggingOut, setLoggingOut] = useState(false);
  const accountWrapRef = useRef<HTMLDivElement>(null);
  const accountTriggerRef = useRef<HTMLButtonElement>(null);
  const pendingAccountFocusRef = useRef<"first" | "last" | null>(null);
  const [manageOpen, setManageOpen] = useState(false);
  const [manageNonce, setManageNonce] = useState(0);
  const manageReturnFocusRef = useRef("header-manage-btn");
  const [searchValue, setSearchValue] = useState("");
  const [searchOpen, setSearchOpen] = useState(false);
  const [compactSearchOpen, setCompactSearchOpen] = useState(false);
  const [suggestions, setSuggestions] = useState<Suggestions>(EMPTY_SUGGESTIONS);
  const [searchComposing, setSearchComposing] = useState(false);
  const [activeSearchIndex, setActiveSearchIndex] = useState(-1);
  const searchWrapRef = useRef<HTMLDivElement>(null);
  const searchComposingRef = useRef(false);
  const searchRequestRef = useRef(0);
  const suggestionsPanelRef = useRef<HTMLDivElement>(null);
  const mobileSearchRef = useRef<HTMLInputElement>(null);
  const [mobileSearch, setMobileSearch] = useState("");
  const navKey = activeNavKey(location.pathname);
  const localLibraryQuery = useAsyncData(() => client.v2.localLibrary(), [manageNonce]);
  const localLibrary = localLibraryQuery.data;

  useEffect(() => {
    const params = new URLSearchParams(location.search);
    setSearchValue(location.pathname === "/library" ? (params.get("q") ?? "") : "");
    setSearchOpen(false);
    setCompactSearchOpen(false);
    setAccountMenuOpen(false);
  }, [location.pathname, location.search]);

  useEffect(() => {
    const trimmed = (navOpen ? mobileSearch : searchValue).trim();
    const requestId = ++searchRequestRef.current;
    setActiveSearchIndex(-1);
    if ((!navOpen && !searchOpen) || !trimmed || searchComposing) {
      setSuggestions((previous) => (
        previous.query === "" && !previous.loading && previous.videos.length === 0 &&
        previous.works.length === 0 && previous.collections.length === 0 &&
        previous.subjects.length === 0 && previous.series.length === 0
          ? previous
          : EMPTY_SUGGESTIONS
      ));
      return;
    }
    // A fresh query must never keep showing the previous query's rows while
    // its own request is still in flight or after a late response arrives.
    setSuggestions({ ...EMPTY_SUGGESTIONS, query: trimmed, loading: true });
    const timer = window.setTimeout(() => {
      Promise.all([
        client.v2.videos({ q: trimmed, mediaType: "video", pageSize: GLOBAL_SEARCH_VIDEO_LIMIT, sort: "relevance" }),
        navOpen ? { items: [] } : client.v2.works({ q: trimmed, pageSize: 5, sort: "title" }),
        navOpen ? { items: [] } : client.v2.collections({ q: trimmed, pageSize: 5, sort: "member_count" }),
        navOpen ? { items: [] } : client.v2.subjects({ q: trimmed, pageSize: 5, sort: "work_count" }),
        navOpen ? { items: [] } : client.v2.series({ q: trimmed, pageSize: 5, sort: "work_count" }),
      ]).then(
        ([videos, works, collections, subjects, series]) => {
          if (requestId !== searchRequestRef.current) return;
          setSuggestions({
            query: trimmed,
            loading: false,
            videos: globalSearchVideoSuggestions(videos.items ?? [], trimmed),
            works: works.items.map((item) => ({
              id: item.workId,
              title: item.title,
              meta: `${item.itemCount} 个文件 · ${categoryLabel(item.category)}`,
            })),
            collections: collections.items.map((item) => ({
              id: item.collectionId,
              title: item.title,
              meta: `直属 ${item.directItemCount} · 成员 ${item.memberCount}`,
            })),
            subjects: subjects.items.map((item) => ({
              id: item.subjectId,
              title: item.displayName,
              meta: `${item.workCount} 部作品`,
            })),
            series: series.items.map((item) => ({
              id: item.seriesId,
              title: item.title,
              meta: `${item.workCount} 部作品`,
            })),
          });
          setActiveSearchIndex(-1);
        },
        () => {
          if (requestId !== searchRequestRef.current) return;
          setSuggestions({ ...EMPTY_SUGGESTIONS, query: trimmed, loading: false });
          setActiveSearchIndex(-1);
        },
      );
    }, 180);
    return () => {
      window.clearTimeout(timer);
    };
  }, [navOpen, mobileSearch, searchOpen, searchValue, searchComposing, userId]);

  useEffect(() => {
    if (activeSearchIndex < 0) return;
    const active = suggestionsPanelRef.current?.querySelector<HTMLElement>('[data-search-active="true"]');
    if (active && typeof active.scrollIntoView === "function") {
      active.scrollIntoView({ block: "nearest" });
    }
  }, [activeSearchIndex]);

  useEffect(() => {
    if (!searchOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!(event.target instanceof Node)) return;
      if (searchWrapRef.current?.contains(event.target)) return;
      setSearchOpen(false);
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => document.removeEventListener("pointerdown", onPointerDown);
  }, [searchOpen]);

  useEffect(() => {
    if (!compactSearchOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!(event.target instanceof Node)) return;
      if (searchWrapRef.current?.contains(event.target)) return;
      if (event.target instanceof Element && event.target.closest("#v2-mobile-search-btn")) return;
      setCompactSearchOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setCompactSearchOpen(false);
      setSearchOpen(false);
      document.getElementById("v2-mobile-search-btn")?.focus({ preventScroll: true });
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [compactSearchOpen]);

  useEffect(() => {
    if (!themeMenuOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!(event.target instanceof Node)) return;
      if (themeWrapRef.current?.contains(event.target)) return;
      setThemeMenuOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") setThemeMenuOpen(false);
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [themeMenuOpen]);

  useEffect(() => {
    if (!accountMenuOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!(event.target instanceof Node)) return;
      if (accountWrapRef.current?.contains(event.target)) return;
      setAccountMenuOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      setAccountMenuOpen(false);
      accountTriggerRef.current?.focus({ preventScroll: true });
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [accountMenuOpen]);

  useEffect(() => {
    if (!accountMenuOpen) return;
    const pending = pendingAccountFocusRef.current;
    if (!pending) return;
    pendingAccountFocusRef.current = null;
    const items = Array.from(
      accountWrapRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]:not([disabled])') ?? [],
    );
    const target = pending === "first" ? items[0] : items[items.length - 1];
    target?.focus({ preventScroll: true });
  }, [accountMenuOpen]);

  const closeNav = useCallback((restoreFocus = true) => {
    setNavOpen(false);
    if (restoreFocus) scheduleFocusRestore("v2-menu-toggle");
  }, []);

  // Clicking the brand or 首页 while already on the home feed returns to the
  // top of that same history entry (player return keeps its own scroll snapshot).
  const handleHomeLinkClick = (event: ReactMouseEvent<HTMLAnchorElement>): boolean => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return false;
    if (location.pathname !== "/" || location.search || location.hash) return false;
    event.preventDefault();
    scheduleScrollRestore(0, "videos-heading", "v2-main");
    return true;
  };

  const openNav = () => {
    setMobileSearch(location.pathname === "/library" ? searchValue : "");
    setAccountMenuOpen(false);
    setCompactSearchOpen(false);
    setNavOpen(true);
  };

  const openSearch = () => {
    setAccountMenuOpen(false);
    setThemeMenuOpen(false);
    // From 961px up the existing search button
    // expands the shared search input + suggestion panel in a fixed overlay so
    // the header stays compact and gallery width is untouched.
    if (window.matchMedia("(min-width: 961px)").matches) {
      const next = !compactSearchOpen;
      setCompactSearchOpen(next);
      setSearchOpen(next);
      if (next) {
        setActiveSearchIndex(-1);
        window.setTimeout(() => document.getElementById("v2-global-search")?.focus({ preventScroll: true }), 60);
      }
      return;
    }
    setMobileSearch(location.pathname === "/library" ? searchValue : "");
    setCompactSearchOpen(false);
    setNavOpen(true);
    window.setTimeout(() => mobileSearchRef.current?.focus(), 60);
  };

  const openManage = useCallback((triggerId?: string) => {
    manageReturnFocusRef.current = triggerId || (document.activeElement instanceof HTMLElement ? document.activeElement.id : "") || "header-manage-btn";
    setNavOpen(false);
    setCompactSearchOpen(false);
    setAccountMenuOpen(false);
    setManageOpen(true);
    setManageNonce((value) => value + 1);
  }, []);

  const closeManage = useCallback(() => {
    setManageOpen(false);
    scheduleFocusRestore(manageReturnFocusRef.current, "v2-main");
  }, []);

  const locateManagedWork = async (workId: string) => {
    setManageOpen(false);
    let page = 1;
    try {
      const pageSize = 100;
      let current = 1;
      let totalPages = 1;
      let globalIndex = -1;
      do {
        const result = await client.v2.works({ scope: "local", sort: "title", page: current, pageSize });
        totalPages = Math.max(1, result.totalPages);
        const index = result.items.findIndex((item) => item.workId === workId);
        if (index >= 0) {
          globalIndex = (current - 1) * pageSize + index;
          break;
        }
        current += 1;
      } while (current <= totalPages);
      if (globalIndex >= 0) page = Math.floor(globalIndex / LIBRARY_PAGE_SIZE) + 1;
    } catch {
      page = 1;
    }
    const params = new URLSearchParams({ scope: "local", layout: "C", selected: workId });
    if (page > 1) params.set("page", String(page));
    navigate(`/library?${params.toString()}`, { state: { locateWorkId: workId } });
  };

  const librarySearchLink = (value: string) => {
    const params = new URLSearchParams(location.pathname === "/library" ? location.search : "");
    params.delete("page");
    params.delete("selected");
    // Searching from the video home keeps the flat per-video results: every
    // matching visible video file is shown and plays directly by item id.
    if (location.pathname === "/") {
      params.set("mediaType", "video");
      const home = new URLSearchParams(location.search);
      for (const key of ["sort", "tag", "category", "treeCategory"]) {
        const filter = home.get(key);
        if (filter) params.set(key, filter);
      }
    }
    if (value) params.set("q", value.slice(0, 200));
    else params.delete("q");
    return params.toString() ? `/library?${params}` : "/library";
  };

  const allVideoResults = (value: string) => {
    const url = new URL(librarySearchLink(value), window.location.origin);
    if (url.searchParams.get("mediaType") === "video") return null;
    url.searchParams.set("mediaType", "video");
    return <Link className="v2-search-panel__all" to={url.pathname + url.search} onClick={() => {
      setSearchOpen(false);
      setNavOpen(false);
    }}>查看全部匹配视频</Link>;
  };

  const submitGlobalSearch = (value: string) => {
    const trimmed = value.trim();
    setSearchOpen(false);
    setCompactSearchOpen(false);
    setNavOpen(false);
    setActiveSearchIndex(-1);
    navigate(librarySearchLink(trimmed), {
      state: { focusResults: true },
    });
    scheduleFocusRestore("results-heading", "v2-main");
  };

  const navigateSearchAction = (action: SearchAction) => {
    setSearchOpen(false);
    setCompactSearchOpen(false);
    setNavOpen(false);
    setActiveSearchIndex(-1);
    navigate(action.to, { state: action.state });
    if (action.focusResults) scheduleFocusRestore("results-heading", "v2-main");
  };

  const submitMobileSearch = (event: FormEvent) => {
    event.preventDefault();
    submitGlobalSearch(mobileSearch);
  };

  const chooseTheme = (pref: ThemePreference) => {
    setThemePref(pref);
    setThemeMenuOpen(false);
  };

  const themeLabel = themePref === "auto" ? "自动" : themePref === "light" ? "白色" : "黑色";
  const themeTitle = `配色：${themePref === "auto" ? "跟随系统" : themeLabel}`;

  const accountMenuItems = () => Array.from(
    accountWrapRef.current?.querySelectorAll<HTMLElement>('[role="menuitem"]:not([disabled])') ?? [],
  );

  const toggleAccountMenu = () => {
    setThemeMenuOpen(false);
    setCompactSearchOpen(false);
    setAccountMenuOpen((open) => !open);
  };

  const handleAccountTriggerKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    event.preventDefault();
    const which = event.key === "ArrowDown" ? "first" : "last";
    setThemeMenuOpen(false);
    if (accountMenuOpen) {
      const items = accountMenuItems();
      const target = which === "first" ? items[0] : items[items.length - 1];
      target?.focus({ preventScroll: true });
      return;
    }
    pendingAccountFocusRef.current = which;
    setAccountMenuOpen(true);
  };

  const handleAccountMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const items = accountMenuItems();
    if (!items.length) return;
    const current = items.indexOf(document.activeElement as HTMLElement);
    if (event.key === "ArrowDown") {
      event.preventDefault();
      items[(current + 1) % items.length].focus({ preventScroll: true });
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      items[(current - 1 + items.length) % items.length].focus({ preventScroll: true });
    } else if (event.key === "Home") {
      event.preventDefault();
      items[0].focus({ preventScroll: true });
    } else if (event.key === "End") {
      event.preventDefault();
      items[items.length - 1].focus({ preventScroll: true });
    }
  };

  const handleLogout = async () => {
    if (loggingOut) return;
    setLoggingOut(true);
    try {
      await logout();
    } finally {
      setLoggingOut(false);
      setNavOpen(false);
      setAccountMenuOpen(false);
      navigate("/login", { replace: true });
    }
  };

  const hasResultGroups =
    suggestions.videos.length > 0 ||
    suggestions.works.length > 0 ||
    suggestions.collections.length > 0 ||
    suggestions.subjects.length > 0 ||
    suggestions.series.length > 0;
  const trimmedSearch = searchValue.trim();
  const showPanel = searchOpen && !searchComposing && trimmedSearch.length > 0;
  const videoOffset = 0;
  const workOffset = videoOffset + suggestions.videos.length;
  const collectionOffset = workOffset + suggestions.works.length;
  const subjectOffset = collectionOffset + suggestions.collections.length;
  const seriesOffset = subjectOffset + suggestions.subjects.length;
  const allIndex = seriesOffset + suggestions.series.length;
  const flatActions: SearchAction[] = hasResultGroups
    ? [
        ...suggestions.videos.map((item) => ({
          key: `video-${item.itemId}`,
          to: item.to,
          state: item.state,
        })),
        ...suggestions.works.map((item) => ({ key: `work-${item.id}`, to: workLink(item.id) })),
        ...suggestions.collections.map((item) => ({ key: `collection-${item.id}`, to: collectionLink(item.id) })),
        ...suggestions.subjects.map((item) => ({ key: `subject-${item.id}`, to: subjectLink(item.id) })),
        ...suggestions.series.map((item) => ({ key: `series-${item.id}`, to: seriesLink(item.id) })),
        {
          key: "all",
          to: librarySearchLink(trimmedSearch),
          state: { focusResults: true },
          focusResults: true,
        },
      ]
    : [];
  const searchOptionProps = (index: number) => ({
    role: "option" as const,
    id: `v2-search-option-${index}`,
    "data-search-index": index,
    "data-search-active": activeSearchIndex === index ? "true" : undefined,
    "aria-selected": activeSearchIndex === index,
    onMouseEnter: () => setActiveSearchIndex(index),
    onFocus: () => setActiveSearchIndex(index),
  });
  const handleGlobalSearchKeyDown = (event: ReactKeyboardEvent<HTMLInputElement>) => {
    const composing = searchComposingRef.current || event.nativeEvent.isComposing || event.keyCode === 229;
    if (event.key === "Escape") {
      if (composing) return;
      setSearchOpen(false);
      setActiveSearchIndex(-1);
      event.currentTarget.blur();
      return;
    }
    if (composing || !showPanel) return;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      if (flatActions.length === 0) return;
      event.preventDefault();
      setActiveSearchIndex((previous) =>
        stepGlobalSearchIndex(previous, flatActions.length, event.key === "ArrowDown" ? 1 : -1),
      );
      return;
    }
    if (event.key === "Home" && flatActions.length > 0) {
      event.preventDefault();
      setActiveSearchIndex(0);
      return;
    }
    if (event.key === "End" && flatActions.length > 0) {
      event.preventDefault();
      setActiveSearchIndex(flatActions.length - 1);
      return;
    }
    if (event.key === "Enter" && activeSearchIndex >= 0 && flatActions[activeSearchIndex]) {
      event.preventDefault();
      navigateSearchAction(flatActions[activeSearchIndex]);
    }
  };
  const activeOptionId = activeSearchIndex >= 0 && flatActions[activeSearchIndex]
    ? `v2-search-option-${activeSearchIndex}`
    : undefined;

  const contextValue = useMemo(() => ({ setPageInert, openLocalLibraryManage: openManage, playerOrigin }), [openManage, playerOrigin]);

  return (
    <V2OverlayContext.Provider value={contextValue}>
      <div className="v2-root" style={playing ? { visibility: "hidden" } : undefined}>
        <a className="v2-skip-link" href="#v2-main">跳到主要内容</a>
        <div
          className="v2-page"
          inert={pageInert || navOpen}
          aria-hidden={pageInert || navOpen ? true : undefined}
        >
          <header className={`v2-header${compactSearchOpen ? " is-search-open" : ""}`}>
            <div className="v2-header__inner">
              <Link to="/" className="v2-brand" aria-label={siteName + " 私人媒体库首页"} onClick={handleHomeLinkClick}>
                <BrandMark className="v2-brand__mark" />
                <span className="v2-brand__copy">
                  <b>{siteName}</b>
                </span>
              </Link>

              <nav className="v2-nav" aria-label="主导航">
                {NAV_LINKS.map((item) => (
                  <Link
                    key={item.key}
                    to={item.to}
                    className={`v2-nav__link${navKey === item.key ? " is-active" : ""}`}
                    aria-current={navKey === item.key ? "page" : undefined}
                    onClick={item.key === "home" ? handleHomeLinkClick : undefined}
                  >
                    {item.label}
                  </Link>
                ))}
              </nav>

              <div className="v2-global-search" ref={searchWrapRef}>
                <form
                  role="search"
                  className="v2-search-form"
                  onSubmit={(event) => {
                    event.preventDefault();
                    submitGlobalSearch(searchValue);
                  }}
                >
                  <Search size={16} className="v2-search-form__icon" aria-hidden="true" />
                  <input
                    id="v2-global-search"
                    type="search"
                    role="combobox"
                    aria-autocomplete="list"
                    value={searchValue}
                    onChange={(event) => {
                      setSearchValue(event.target.value);
                      setSearchOpen(true);
                      setActiveSearchIndex(-1);
                    }}
                    onCompositionStart={() => {
                      searchComposingRef.current = true;
                      setSearchComposing(true);
                      setActiveSearchIndex(-1);
                    }}
                    onCompositionEnd={(event) => {
                      searchComposingRef.current = false;
                      setSearchComposing(false);
                      setSearchValue(event.currentTarget.value);
                      setSearchOpen(true);
                      setActiveSearchIndex(-1);
                    }}
                    onFocus={() => setSearchOpen(true)}
                    onKeyDown={handleGlobalSearchKeyDown}
                    placeholder="搜索视频、目录、作品、作者…"
                    aria-label="统一搜索"
                    aria-controls="v2-search-suggestions"
                    aria-expanded={showPanel}
                    aria-activedescendant={showPanel ? activeOptionId : undefined}
                    autoComplete="off"
                    spellCheck={false}
                  />
                  {searchValue && (
                    <button
                      type="button"
                      className="v2-search-form__clear"
                      aria-label="清除搜索"
                      onClick={() => {
                        setSearchValue("");
                        setSuggestions(EMPTY_SUGGESTIONS);
                        setActiveSearchIndex(-1);
                      }}
                    >
                      <X size={14} aria-hidden="true" />
                    </button>
                  )}
                </form>
                {showPanel && (
                  <div
                    id="v2-search-suggestions"
                    ref={suggestionsPanelRef}
                    className="v2-search-panel"
                    role="listbox"
                    aria-label="统一搜索结果"
                  >
                    {!hasResultGroups && suggestions.loading ? (
                      <div className="v2-search-panel__empty">正在搜索…</div>
                    ) : !hasResultGroups ? (
                      <div className="v2-search-panel__empty">没有匹配的结果，按 Enter 在作品库查看。</div>
                    ) : (
                      <>
                        {suggestions.videos.length > 0 && (
                          <div className="v2-search-group" role="group" aria-label="视频">
                            <div className="v2-search-group__title" role="presentation">视频</div>
                            {allVideoResults(trimmedSearch)}
                            {suggestions.videos.map((item, index) => {
                              const optionIndex = videoOffset + index;
                              return (
                                <Link
                                  key={item.itemId}
                                  to={item.to}
                                  state={item.state}
                                  {...searchOptionProps(optionIndex)}
                                  className={`v2-search-item${activeSearchIndex === optionIndex ? " is-active" : ""}`}
                                  onClick={() => {
                                    setSearchOpen(false);
                                    setActiveSearchIndex(-1);
                                  }}
                                >
                                  <span className="v2-search-item__icon" aria-hidden="true"><Play size={15} /></span>
                                  <span className="v2-search-item__copy"><b>{item.title}</b><em>{item.meta}</em></span>
                                  <ArrowRight size={14} aria-hidden="true" />
                                </Link>
                              );
                            })}
                          </div>
                        )}
                        {suggestions.works.length > 0 && (
                          <div className="v2-search-group" role="group" aria-label="作品">
                            <div className="v2-search-group__title" role="presentation">作品</div>
                            {suggestions.works.map((item, index) => {
                              const optionIndex = workOffset + index;
                              return (
                                <Link
                                  key={item.id}
                                  to={workLink(item.id)}
                                  {...searchOptionProps(optionIndex)}
                                  className={`v2-search-item${activeSearchIndex === optionIndex ? " is-active" : ""}`}
                                  onClick={() => {
                                    setSearchOpen(false);
                                    setActiveSearchIndex(-1);
                                  }}
                                >
                                  <span className="v2-search-item__icon" aria-hidden="true"><LibraryBig size={15} /></span>
                                  <span className="v2-search-item__copy"><b>{item.title}</b><em>{item.meta}</em></span>
                                  <ArrowRight size={14} aria-hidden="true" />
                                </Link>
                              );
                            })}
                          </div>
                        )}
                        {suggestions.collections.length > 0 && (
                          <div className="v2-search-group" role="group" aria-label="合集">
                            <div className="v2-search-group__title" role="presentation">合集</div>
                            {suggestions.collections.map((item, index) => {
                              const optionIndex = collectionOffset + index;
                              return (
                                <Link
                                  key={item.id}
                                  to={collectionLink(item.id)}
                                  {...searchOptionProps(optionIndex)}
                                  className={`v2-search-item${activeSearchIndex === optionIndex ? " is-active" : ""}`}
                                  onClick={() => {
                                    setSearchOpen(false);
                                    setActiveSearchIndex(-1);
                                  }}
                                >
                                  <span className="v2-search-item__icon" aria-hidden="true"><FolderOpen size={15} /></span>
                                  <span className="v2-search-item__copy"><b>{item.title}</b><em>{item.meta}</em></span>
                                  <ArrowRight size={14} aria-hidden="true" />
                                </Link>
                              );
                            })}
                          </div>
                        )}
                        {suggestions.subjects.length > 0 && (
                          <div className="v2-search-group" role="group" aria-label="作者与来源">
                            <div className="v2-search-group__title" role="presentation">作者与来源</div>
                            {suggestions.subjects.map((item, index) => {
                              const optionIndex = subjectOffset + index;
                              return (
                                <Link
                                  key={item.id}
                                  to={subjectLink(item.id)}
                                  {...searchOptionProps(optionIndex)}
                                  className={`v2-search-item${activeSearchIndex === optionIndex ? " is-active" : ""}`}
                                  onClick={() => {
                                    setSearchOpen(false);
                                    setActiveSearchIndex(-1);
                                  }}
                                >
                                  <span className="v2-search-item__icon" aria-hidden="true"><User size={15} /></span>
                                  <span className="v2-search-item__copy"><b>{item.title}</b><em>{item.meta}</em></span>
                                  <ArrowRight size={14} aria-hidden="true" />
                                </Link>
                              );
                            })}
                          </div>
                        )}
                        {suggestions.series.length > 0 && (
                          <div className="v2-search-group" role="group" aria-label="系列">
                            <div className="v2-search-group__title" role="presentation">系列</div>
                            {suggestions.series.map((item, index) => {
                              const optionIndex = seriesOffset + index;
                              return (
                                <Link
                                  key={item.id}
                                  to={seriesLink(item.id)}
                                  {...searchOptionProps(optionIndex)}
                                  className={`v2-search-item${activeSearchIndex === optionIndex ? " is-active" : ""}`}
                                  onClick={() => {
                                    setSearchOpen(false);
                                    setActiveSearchIndex(-1);
                                  }}
                                >
                                  <span className="v2-search-item__icon" aria-hidden="true"><Layers size={15} /></span>
                                  <span className="v2-search-item__copy"><b>{item.title}</b><em>{item.meta}</em></span>
                                  <ArrowRight size={14} aria-hidden="true" />
                                </Link>
                              );
                            })}
                          </div>
                        )}
                        <Link
                          to={flatActions[allIndex]?.to ?? librarySearchLink(trimmedSearch)}
                          state={{ focusResults: true }}
                          {...searchOptionProps(allIndex)}
                          className={`v2-search-panel__all${activeSearchIndex === allIndex ? " is-active" : ""}`}
                          onClick={() => {
                            setSearchOpen(false);
                            setActiveSearchIndex(-1);
                            scheduleFocusRestore("results-heading", "v2-main");
                          }}
                        >
                          查看「{trimmedSearch}」的全部匹配结果 <ArrowRight size={14} aria-hidden="true" />
                        </Link>
                      </>
                    )}
                  </div>
                )}
              </div>

              <div className="v2-header__actions">
                <Link
                  to="/library/favorites"
                  id="header-favorites-link"
                  className={`v2-header-count${navKey === "favorites" ? " is-active" : ""}`}
                  aria-label={`我的收藏，共 ${summary ? summary.favorites.total : 0} 项`}
                  title="我的收藏"
                >
                  <Heart size={17} aria-hidden="true" />
                  <span className="v2-header-count__label">收藏</span>
                  <em id="header-fav-count">{summary ? summary.favorites.total : "…"}</em>
                </Link>
                <Link
                  to="/library/history"
                  id="header-history-link"
                  className={`v2-header-count${navKey === "history" ? " is-active" : ""}`}
                  aria-label={`历史记录，共 ${summary ? summary.history.total : 0} 条`}
                  title="历史记录"
                >
                  <History size={17} aria-hidden="true" />
                  <span className="v2-header-count__label">历史</span>
                  <em id="header-history-count">{summary ? summary.history.total : "…"}</em>
                </Link>
                <Link
                  to="/library/watch-later"
                  id="header-watch-later-link"
                  className="v2-header-count"
                  aria-label={`稍后观看，共 ${watch.snapshot.watchLater.length} 条（仅本设备）`}
                  title="稍后观看（仅本设备，按账号隔离）"
                >
                  <Bookmark size={17} aria-hidden="true" />
                  <span className="v2-header-count__label">稍后看</span>
                  <em id="header-watch-later-count">{watch.snapshot.watchLater.length}</em>
                </Link>
                <Link
                  to="/library/queue"
                  id="header-queue-link"
                  className="v2-header-count"
                  aria-label={`播放队列，共 ${watch.snapshot.queue.length} 条（仅本设备）`}
                  title="播放队列（仅本设备，按账号隔离）"
                >
                  <ListVideo size={17} aria-hidden="true" />
                  <span className="v2-header-count__label">队列</span>
                  <em id="header-queue-count">{watch.snapshot.queue.length}</em>
                </Link>
                <button
                  type="button"
                  id="header-manage-btn"
                  className="v2-icon-btn v2-header-manage"
                  aria-label="管理本地库"
                  title="管理本地库"
                  onClick={() => openManage("header-manage-btn")}
                >
                  <FolderOpen size={17} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  id="v2-mobile-search-btn"
                  className={`v2-icon-btn v2-mobile-search-btn${compactSearchOpen ? " is-open" : ""}`}
                  aria-label={compactSearchOpen ? "关闭搜索" : "搜索"}
                  title={compactSearchOpen ? "关闭搜索" : "搜索"}
                  aria-expanded={compactSearchOpen}
                  aria-controls="v2-global-search"
                  onClick={openSearch}
                >
                  <Search size={18} aria-hidden="true" />
                </button>
                <div className="v2-theme-wrap" ref={themeWrapRef}>
                  <button
                    type="button"
                    id="v2-theme-toggle"
                    className={`v2-icon-btn v2-theme-toggle${themeMenuOpen ? " is-open" : ""}`}
                    aria-haspopup="menu"
                    aria-expanded={themeMenuOpen}
                    aria-controls="v2-theme-menu"
                    aria-label={themeTitle}
                    title={themeTitle}
                    onClick={() => {
                      setAccountMenuOpen(false);
                      setCompactSearchOpen(false);
                      setThemeMenuOpen((open) => !open);
                    }}
                  >
                    {theme === "dark" ? <Moon size={16} aria-hidden="true" /> : <Sun size={16} aria-hidden="true" />}
                    <span data-theme-label>{themeLabel}</span>
                  </button>
                  {themeMenuOpen && (
                    <div className="v8-theme-menu" id="v2-theme-menu" role="menu" aria-label="配色">
                      <p className="v8-theme-menu__head">配色</p>
                      {THEME_OPTIONS.map((option) => {
                        const active = themePref === option.value;
                        const desc = option.value === "auto"
                          ? `当前系统为${theme === "dark" ? "黑色" : "白色"}，系统切换时实时跟随`
                          : option.desc;
                        return (
                          <button
                            key={option.value}
                            type="button"
                            role="menuitemradio"
                            aria-checked={active}
                            className={`v8-theme-opt${active ? " is-on" : ""}`}
                            data-theme-pref={option.value}
                            onClick={() => chooseTheme(option.value)}
                          >
                            <span className="v8-theme-opt__txt">
                              <b>{option.label}</b>
                              <small>{desc}</small>
                            </span>
                            <span className="v8-theme-opt__check" aria-hidden="true">
                              {active ? <Check size={15} /> : null}
                            </span>
                          </button>
                        );
                      })}
                      <p className="v8-theme-menu__note">布局与尺寸完全一致，只换颜色。</p>
                    </div>
                  )}
                </div>
                {isAdmin && (
                  <Link to="/admin" className="v2-header__admin">后台</Link>
                )}
                {status === "authed" && (
                  <div
                    className="v2-account-wrap"
                    ref={accountWrapRef}
                    onBlur={(event) => {
                      if (!(event.relatedTarget instanceof Node)) return;
                      if (event.currentTarget.contains(event.relatedTarget)) return;
                      setAccountMenuOpen(false);
                    }}
                  >
                    <button
                      ref={accountTriggerRef}
                      type="button"
                      id="v2-account-toggle"
                      className={`v2-icon-btn v2-account-toggle${accountMenuOpen ? " is-open" : ""}`}
                      aria-haspopup="menu"
                      aria-expanded={accountMenuOpen}
                      aria-controls="v2-account-menu"
                      aria-label={`账号：${username || "已登录"}，打开账号菜单`}
                      title={`账号：${username || "已登录"}`}
                      disabled={loggingOut}
                      onClick={toggleAccountMenu}
                      onKeyDown={handleAccountTriggerKeyDown}
                    >
                      <User size={17} aria-hidden="true" />
                      <span className="v2-account-toggle__name">{username || "已登录"}</span>
                    </button>
                    {accountMenuOpen && (
                      <div
                        className="v2-account-menu"
                        id="v2-account-menu"
                        role="menu"
                        aria-label="账号菜单"
                        onKeyDown={handleAccountMenuKeyDown}
                      >
                        <p className="v2-account-menu__head" role="presentation">当前账号</p>
                        <p className="v2-account-menu__user" role="presentation">{username || "已登录"}</p>
                        {isAdmin && (
                          <Link
                            to="/admin"
                            className="v2-account-menu__item v2-account-menu__admin"
                            role="menuitem"
                            onClick={() => setAccountMenuOpen(false)}
                          >
                            <ArrowRight size={15} aria-hidden="true" /> 管理后台
                          </Link>
                        )}
                        <button
                          type="button"
                          className="v2-account-menu__item v2-account-menu__logout"
                          role="menuitem"
                          disabled={loggingOut}
                          onClick={() => void handleLogout()}
                        >
                          <LogOut size={15} aria-hidden="true" /> {loggingOut ? "正在退出…" : "退出登录"}
                        </button>
                      </div>
                    )}
                  </div>
                )}
                <button
                  type="button"
                  id="v2-menu-toggle"
                  className="v2-icon-btn v2-mobile-menu-btn"
                  aria-label={navOpen ? "关闭菜单" : "打开菜单"}
                  aria-expanded={navOpen}
                  onClick={openNav}
                >
                  <Menu size={20} aria-hidden="true" />
                </button>
              </div>
            </div>
          </header>

          <main id="v2-main" className="v2-main" tabIndex={-1}>
            <Outlet />
          </main>

          <footer className="v2-footer">
            <div className="v2-footer__inner">
              <div className="v2-footer__brand">
                <BrandMark className="v2-brand__mark v2-brand__mark--small" />
                <div>
                  <b>{siteName} · 私人媒体库</b>
                  <span>{attribution}</span>
                </div>
              </div>
              <div className="v2-footer__links">
                <Link to="/shorts">短视频</Link>
                <Link to="/library">作品库</Link>
                <Link to="/library/collections">合集</Link>
                <Link to="/library/subjects">作者与来源</Link>
                <Link to="/library/series">系列</Link>
                <Link to="/library/favorites">我的收藏</Link>
                <Link to="/library/watch-later">稍后观看</Link>
                <Link to="/library/queue">播放队列</Link>
                <Link to="/library/history">历史记录</Link>
                <Link to="/library/online">在线资源</Link>
                {showLegacy && <Link to="/list">旧版视频</Link>}
                {isAdmin && <Link to="/library/diagnostics" id="v2-dev-diagnostics-link">开发诊断</Link>}
              </div>
            </div>
          </footer>
        </div>

        <V2Dialog
          open={navOpen}
          onClose={() => closeNav(true)}
          className="v2-drawer v2-nav-drawer"
          labelledBy="v2-nav-drawer-title"
        >
          <div className="v2-drawer__head">
            <div>
              <div className="v2-eyebrow">NAVIGATION</div>
              <h2 id="v2-nav-drawer-title">导航与搜索</h2>
            </div>
            <button
              type="button"
              className="v2-icon-btn"
              aria-label="关闭菜单"
              data-autofocus
              onClick={() => closeNav(true)}
            >
              <X size={19} aria-hidden="true" />
            </button>
          </div>
          <form className="v2-drawer-search" role="search" onSubmit={submitMobileSearch}>
            <Search size={16} aria-hidden="true" />
            <input
              ref={mobileSearchRef}
              type="search"
              value={mobileSearch}
              onChange={(event) => setMobileSearch(event.target.value)}
              onCompositionStart={() => setSearchComposing(true)}
              onCompositionEnd={() => setSearchComposing(false)}
              onBlur={() => setSearchComposing(false)}
              placeholder="搜索视频、目录、作品、作者…"
              aria-label="统一搜索"
              autoComplete="off"
            />
            <button type="submit" className="v2-button v2-button--primary v2-button--sm">搜索</button>
          </form>
          {suggestions.query === mobileSearch.trim() && suggestions.videos.length > 0 && (
            <div className="v2-search-group" role="group" aria-label="视频">
              {allVideoResults(mobileSearch.trim())}
              {suggestions.videos.map((item) => (
                <Link key={item.itemId} className="v2-search-item" to={item.to} state={item.state} onClick={() => setNavOpen(false)}>
                  <span className="v2-search-item__icon" aria-hidden="true"><Play size={15} /></span>
                  <span className="v2-search-item__copy"><b>{item.title}</b><em>{item.meta}</em></span>
                  <ArrowRight size={14} aria-hidden="true" />
                </Link>
              ))}
            </div>
          )}
          <nav className="v2-drawer-nav" aria-label="主导航">
            {NAV_LINKS.map((item) => (
              <Link
                key={item.key}
                to={item.to}
                className={`v2-drawer-nav__link${navKey === item.key ? " is-active" : ""}`}
                onClick={(event) => {
                  const stayedOnHome = item.key === "home" ? handleHomeLinkClick(event) : false;
                  setNavOpen(false);
                  if (stayedOnHome) return;
                  window.requestAnimationFrame(() => {
                    const target = document.getElementById("results-heading") ?? document.getElementById("v2-main");
                    target?.focus({ preventScroll: true });
                  });
                }}
              >
                <span>{item.label}</span>
                <ArrowRight size={15} aria-hidden="true" />
              </Link>
            ))}
            <button
              type="button"
              id="drawer-manage-btn"
              className="v2-drawer-nav__link"
              onClick={() => openManage("v2-menu-toggle")}
            >
              <span>管理本地库</span>
              <em id="drawer-manage-count">{localLibrary ? `${localLibrary.downloadedCount} 部已下载` : "…"}</em>
              <ArrowRight size={15} aria-hidden="true" />
            </button>
            {isAdmin && (
              <Link to="/admin" className="v2-drawer-nav__link" onClick={() => setNavOpen(false)}>
                <span>管理后台</span>
                <ArrowRight size={15} aria-hidden="true" />
              </Link>
            )}
            <Link
              to="/library/favorites"
              id="drawer-favorites-link"
              className={`v2-drawer-nav__link${navKey === "favorites" ? " is-active" : ""}`}
              onClick={() => setNavOpen(false)}
            >
              <span>我的收藏</span>
              <em id="drawer-fav-count">{summary ? summary.favorites.total : "…"}</em>
              <ArrowRight size={15} aria-hidden="true" />
            </Link>
            {SECONDARY_LINKS.filter((item) => showLegacy || item.key !== "legacy").map((item) => (
              <Link
                key={item.key}
                to={item.to}
                className="v2-drawer-nav__link"
                onClick={() => setNavOpen(false)}
              >
                <span>{item.label}</span>
                {item.key === "history" && (
                  <em id="drawer-history-count">{summary ? summary.history.total : "…"}</em>
                )}
                {item.key === "watch-later" && (
                  <em id="drawer-watch-later-count">{watch.snapshot.watchLater.length}</em>
                )}
                {item.key === "queue" && (
                  <em id="drawer-queue-count">{watch.snapshot.queue.length}</em>
                )}
                <ArrowRight size={15} aria-hidden="true" />
              </Link>
            ))}
            <Link
              to="/library?scope=local"
              id="drawer-local-link"
              className="v2-drawer-nav__link"
              onClick={() => setNavOpen(false)}
            >
              <span>本地库</span>
              <em id="drawer-local-count">{localLibrary ? localLibrary.works : "…"}</em>
              <ArrowRight size={15} aria-hidden="true" />
            </Link>
            {isAdmin && (
              <Link
                to="/library/diagnostics"
                className="v2-drawer-nav__link"
                id="v2-drawer-diagnostics-link"
                onClick={() => setNavOpen(false)}
              >
                <span>开发诊断</span>
                <ArrowRight size={15} aria-hidden="true" />
              </Link>
            )}
          </nav>
          <div className="v2-drawer-theme" role="group" aria-label="配色">
            <span className="v2-drawer-theme__icon" aria-hidden="true">
              {theme === "dark" ? <Moon size={17} /> : <Sun size={17} />}
            </span>
            <span className="v2-drawer-theme__copy">
              <b>配色</b>
              <em>当前显示：{theme === "dark" ? "黑色" : "白色"}</em>
            </span>
            <div className="v2-drawer-theme__opts">
              {THEME_OPTIONS.map((option) => (
                <button
                  key={option.value}
                  type="button"
                  className={`v2-drawer-theme__opt${themePref === option.value ? " is-active" : ""}`}
                  aria-pressed={themePref === option.value}
                  data-theme-pref={option.value}
                  onClick={() => applyThemePreference(option.value)}
                >
                  {option.label}
                </button>
              ))}
            </div>
          </div>
          {status === "authed" && (
            <button type="button" className="v2-drawer-logout" onClick={handleLogout}>
              <LogOut size={16} aria-hidden="true" /> 退出登录
            </button>
          )}
        </V2Dialog>

        <V2Dialog
          open={manageOpen}
          onClose={closeManage}
          className="v2-drawer v2-manage-dialog"
          labelledBy="manage-title"
        >
          <div className="v2-drawer__head">
            <div>
              <div className="v2-eyebrow">LIBRARY CARE · 本地库管理</div>
              <h2 id="manage-title">管理本地媒体库</h2>
              <p className="v2-drawer__sub">查看本地库统计与已下载的在线副本；这里只读展示，不提供删除操作。</p>
            </div>
            <button
              type="button"
              id="manage-close"
              className="v2-icon-btn"
              aria-label="关闭管理"
              data-autofocus
              onClick={closeManage}
            >
              <X size={19} aria-hidden="true" />
            </button>
          </div>
          <div className="v2-manage-body">
            <div className="v2-manage-stats" id="manage-stats">
              <div><span>本地作品</span><b id="manage-stat-works">{localLibrary ? localLibrary.works : "…"}</b><em>可见作品</em></div>
              <div><span>在线下载副本</span><b id="manage-stat-downloaded">{localLibrary ? localLibrary.downloadedCount : "…"}</b><em>按作品去重</em></div>
              <div><span>收藏</span><b id="manage-stat-favorites">{summary ? summary.favorites.total : "…"}</b><em>与图片共用</em></div>
              <div><span>浏览记录</span><b id="manage-stat-history">{summary ? summary.history.total : "…"}</b><em>最近活动</em></div>
            </div>
            <div className="v2-manage-storage" id="manage-storage">
              <div><span><FolderOpen size={15} aria-hidden="true" /> 本地库占用</span><b id="manage-stat-bytes">{localLibrary ? formatBytes(localLibrary.bytes) : "…"}</b></div>
              <p>{localLibrary ? `${localLibrary.items} 个可见文件。` : "正在读取本地库统计…"}</p>
            </div>
            <section className="v2-manage-section">
              <div className="v2-manage-section__head">
                <div>
                  <h3>已下载的在线副本</h3>
                  <p>列出在线源已启用且已下载到本地的副本，可定位到对应作品。</p>
                </div>
                <span id="manage-downloaded-count">{localLibrary ? `${localLibrary.downloadedCount} 部` : "…"}</span>
              </div>
              {localLibraryQuery.error ? (
                <div className="v2-inline-error" role="alert">读取本地库统计失败：{errorMessage(localLibraryQuery.error)}</div>
              ) : !localLibrary ? (
                <div className="v2-manage-empty">正在读取已下载副本…</div>
              ) : localLibrary.downloaded.length === 0 ? (
                <div className="v2-manage-empty" id="manage-download-empty">
                  <div>
                    <b>还没有从在线源下载的作品</b>
                    <p>在在线源下载完成的作品会显示在这里，可定位到本地库对应作品。</p>
                  </div>
                  {showLegacy && (
                    <Link to="/library/online" className="v2-button v2-button--outline v2-button--sm" id="manage-go-online" onClick={() => setManageOpen(false)}>
                      去在线源
                    </Link>
                  )}
                </div>
              ) : (
                <div className="v2-manage-download-list" id="manage-download-list">
                  {localLibrary.downloaded.map((entry) => (
                    <div className="v2-manage-row" id={`manage-row-${entry.workId}`} key={entry.workId}>
                      <div className="v2-manage-row__copy">
                        <b>{entry.title}</b>
                        <span>来源 {entry.sources.join("、")} · {entry.episodeCount} 个分集 · {entry.itemCount} 个文件 · {formatBytes(entry.itemBytes)}</span>
                        {entry.updatedAt && <em>最近入库 {entry.updatedAt}</em>}
                      </div>
                      <div className="v2-manage-row__actions">
                        <button
                          type="button"
                          id={`manage-locate-${entry.workId}`}
                          className="v2-button v2-button--outline v2-button--sm"
                          onClick={() => { void locateManagedWork(entry.workId); }}
                        >
                          <ArrowRight size={13} aria-hidden="true" /> 定位
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </section>
            <section className="v2-manage-section">
              <div className="v2-manage-section__head">
                <div>
                  <h3>浏览记录</h3>
                  <p>共 {summary ? summary.history.total : "…"} 条；管理面板只读，清空记录请前往历史页面按现有流程操作。</p>
                </div>
                <Link to="/library/history" className="v2-button v2-button--outline v2-button--sm" id="manage-history-link" onClick={() => setManageOpen(false)}>
                  查看历史
                </Link>
              </div>
            </section>
            <p className="v2-manage-note">
              <Info size={14} aria-hidden="true" />
              只读管理：不提供删除或移除操作；已下载副本随在线源启停状态更新。
            </p>
          </div>
          <div className="v2-manage-foot">
            <button type="button" id="manage-done-btn" className="v2-button v2-button--primary" onClick={closeManage}>
              完成
            </button>
          </div>
        </V2Dialog>
      </div>
    </V2OverlayContext.Provider>
  );
}
