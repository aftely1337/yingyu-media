import {
  Fragment,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
} from "react";
import {
  ArrowLeft,
  ArrowRight,
  BookOpen,
  Check,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Heart,
  ImageOff,
  LoaderCircle,
  RotateCcw,
} from "lucide-react";
import { APIResponseError } from "@91/client";
import type { V2Comic, V2ComicPage } from "@91/client";
import { client } from "@/client";
import { V2Dialog } from "./shared";
import { errorMessage } from "./hooks";
import { useUserData } from "./userData";
import {
  COMIC_PRELOAD_FACTOR,
  COMIC_WINDOW_CHUNK,
  COMIC_WINDOW_MAX,
  chapterForGlobal,
  clampGlobalIndex,
  comicPercent,
  findChapterIndex,
  isChapterComplete,
  parsePageJump,
  sortComicPages,
  windowForTarget,
} from "./comicReaderModel";

type ComicReaderProps = {
  open: boolean;
  workId: string;
  workTitle: string;
  initialFromStart?: boolean;
  initialChapterId?: string;
  workFavorited?: boolean;
  favoritePending?: boolean;
  onToggleWorkFavorite?: () => void;
  onClose: () => void;
};

type SaveStatus = "idle" | "saving" | "saved" | "error";
type WindowMode = "replace" | "append" | "prepend";
type WindowRequest = { offset: number; limit: number; mode: WindowMode };

function findPageElement(container: HTMLElement, globalIndex: number): HTMLElement | null {
  const nodes = container.querySelectorAll<HTMLElement>("[data-comic-page]");
  for (const node of nodes) {
    if (Number(node.dataset.comicPage) === globalIndex) return node;
  }
  return null;
}

function findPageElementById(container: HTMLElement, pageId: string): HTMLElement | null {
  const nodes = container.querySelectorAll<HTMLElement>("[data-page-id]");
  for (const node of nodes) {
    if (node.dataset.pageId === pageId) return node;
  }
  return null;
}

export function ComicReader({
  open,
  workId,
  workTitle,
  initialFromStart = false,
  initialChapterId = "",
  workFavorited = false,
  favoritePending = false,
  onToggleWorkFavorite,
  onClose,
}: ComicReaderProps) {
  const { historyEpoch, recordHistory } = useUserData();
  const historyEpochRef = useRef(historyEpoch);
  historyEpochRef.current = historyEpoch;
  const recordHistoryRef = useRef(recordHistory);
  recordHistoryRef.current = recordHistory;
  const [structure, setStructure] = useState<V2Comic | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [loadRevision, setLoadRevision] = useState(0);
  const [pages, setPages] = useState<V2ComicPage[]>([]);
  const [windowLoading, setWindowLoading] = useState(false);
  const [windowError, setWindowError] = useState<string | null>(null);
  const [activeGlobal, setActiveGlobal] = useState(0);
  const [layoutTick, setLayoutTick] = useState(0);
  const [imageState, setImageState] = useState<Record<string, "loading" | "loaded" | "error">>({});
  const [reloadNonce, setReloadNonce] = useState<Record<string, number>>({});
  const [saveStatus, setSaveStatus] = useState<SaveStatus>("idle");
  const [saveError, setSaveError] = useState<string | null>(null);
  const [jumpInput, setJumpInput] = useState("1");
  const [jumpError, setJumpError] = useState<string | null>(null);
  const [closing, setClosing] = useState(false);

  const scrollRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const structureRef = useRef<V2Comic | null>(null);
  const pagesRef = useRef<V2ComicPage[]>([]);
  const activeRef = useRef(0);
  const revisionRef = useRef(0);
  const loadGenRef = useRef(0);
  const windowReqRef = useRef(0);
  const loadingWindowRef = useRef(false);
  const lastWindowRequestRef = useRef<WindowRequest | null>(null);
  const pendingJumpRef = useRef<{ global: number; offset: number } | null>(null);
  const pendingAnchorRef = useRef<{ pageId: string; top: number } | null>(null);
  const anchorRef = useRef<{ pageId: string; top: number } | null>(null);
  const scrollRafRef = useRef(0);
  const pendingSaveGlobalRef = useRef<number | null>(null);
  const dirtyRef = useRef(false);
  const saveTimerRef = useRef<number | null>(null);
  const saveSeqRef = useRef(0);
  const latestSaveSeqRef = useRef(0);
  const inflightRef = useRef<Promise<void> | null>(null);
  const closingRef = useRef(false);
  const consumedRef = useRef(false);
  const lastWorkRef = useRef("");
  const initialOptionsRef = useRef({ fromStart: initialFromStart, chapterId: initialChapterId });

  const loadWindowRef = useRef<(offset: number, limit: number, mode: WindowMode, generation: number) => Promise<boolean>>(async () => false);
  const runSaveRef = useRef<(page: V2ComicPage, allowRetry: boolean) => Promise<void>>(async () => {});
  const flushGlobalRef = useRef<(global: number) => Promise<void>>(async () => {});
  const queueSaveRef = useRef<(global: number, immediate: boolean) => void>(() => {});
  const sendKeepaliveRef = useRef<() => void>(() => {});
  const handleCloseRef = useRef<() => Promise<void>>(async () => {});

  const cancelSaveTimer = useCallback(() => {
    if (saveTimerRef.current !== null) {
      window.clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
  }, []);

  const loadWindow = useCallback(async (offset: number, limit: number, mode: WindowMode, generation: number): Promise<boolean> => {
    if (limit <= 0) return false;
    const request: WindowRequest = { offset, limit, mode };
    lastWindowRequestRef.current = request;
    const req = ++windowReqRef.current;
    loadingWindowRef.current = true;
    setWindowLoading(true);
    setWindowError(null);
    try {
      const result = await client.v2.comicPages(workId, { offset, limit });
      if (generation !== loadGenRef.current || req !== windowReqRef.current) return false;
      const incoming = result.pages;
      let next: V2ComicPage[];
      if (mode === "replace") {
        next = sortComicPages(incoming);
      } else if (mode === "append") {
        const map = new Map(pagesRef.current.map((page) => [page.pageId, page]));
        for (const page of incoming) map.set(page.pageId, page);
        next = sortComicPages([...map.values()]);
      } else {
        const map = new Map(incoming.map((page) => [page.pageId, page]));
        for (const page of pagesRef.current) map.set(page.pageId, page);
        next = sortComicPages([...map.values()]);
      }
      let anchor: { pageId: string; top: number } | null = null;
      if (next.length > COMIC_WINDOW_MAX) {
        const active = activeRef.current;
        const keepStart = Math.max(next[0].globalIndex, active - 4);
        const keepEnd = Math.min(next[next.length - 1].globalIndex, active + 4 + COMIC_WINDOW_CHUNK);
        const trimmed = next.filter((page) => page.globalIndex >= keepStart && page.globalIndex <= keepEnd);
        if (trimmed.length > 0 && trimmed.length < next.length) {
          anchor = anchorRef.current;
          next = trimmed;
        }
      }
      if (mode === "prepend" && !anchor && pagesRef.current.length > 0 && next.length > pagesRef.current.length) {
        anchor = anchorRef.current;
      }
      if (anchor && !pendingJumpRef.current) pendingAnchorRef.current = anchor;
      pagesRef.current = next;
      setPages(next);
      loadingWindowRef.current = false;
      setWindowLoading(false);
      const pendingSave = pendingSaveGlobalRef.current;
      if (pendingSave !== null) {
        pendingSaveGlobalRef.current = null;
        void flushGlobalRef.current(pendingSave);
      }
      return true;
    } catch (error) {
      if (generation === loadGenRef.current && req === windowReqRef.current) {
        loadingWindowRef.current = false;
        setWindowLoading(false);
        setWindowError(errorMessage(error));
      }
      return false;
    }
  }, [workId]);
  loadWindowRef.current = loadWindow;

  const runSave = useCallback(async (page: V2ComicPage, allowRetry: boolean): Promise<void> => {
    const seq = ++saveSeqRef.current;
    latestSaveSeqRef.current = seq;
    const revision = revisionRef.current + 1;
    revisionRef.current = revision;
    setSaveStatus("saving");
    setSaveError(null);
    const task = (async () => {
      try {
        const saved = await client.v2.saveComicProgress(workId, {
          chapterId: page.chapterId,
          pageId: page.pageId,
          revision,
          ...(historyEpochRef.current > 0 ? { historyEpoch: historyEpochRef.current } : {}),
        });
        if (seq !== latestSaveSeqRef.current) return;
        revisionRef.current = Math.max(revisionRef.current, saved.revision);
        dirtyRef.current = false;
        setSaveStatus("saved");
      } catch (error) {
        if (seq !== latestSaveSeqRef.current) return;
        if (allowRetry && error instanceof APIResponseError && error.status === 409) {
          try {
            const server = await client.v2.comicProgress(workId);
            if (seq !== latestSaveSeqRef.current) return;
            revisionRef.current = Math.max(revisionRef.current, server.revision);
            const currentGlobal = activeRef.current;
            const currentPage = pagesRef.current.find((entry) => entry.globalIndex === currentGlobal) ?? page;
            await runSaveRef.current(currentPage, false);
            return;
          } catch (reconcileError) {
            if (seq !== latestSaveSeqRef.current) return;
            setSaveStatus("error");
            setSaveError(errorMessage(reconcileError));
            return;
          }
        }
        setSaveStatus("error");
        setSaveError(errorMessage(error));
      }
    })();
    inflightRef.current = task;
    try {
      await task;
    } finally {
      if (inflightRef.current === task) inflightRef.current = null;
    }
  }, [workId]);
  runSaveRef.current = runSave;

  const flushGlobal = useCallback(async (global: number): Promise<void> => {
    cancelSaveTimer();
    const comic = structureRef.current;
    if (!comic || comic.totalPages <= 0) return;
    const target = clampGlobalIndex(global, comic.totalPages);
    let page = pagesRef.current.find((entry) => entry.globalIndex === target);
    if (!page) {
      try {
        const result = await client.v2.comicPages(workId, { offset: target, limit: 1 });
        page = result.pages.find((entry) => entry.globalIndex === target);
      } catch (error) {
        if (target === activeRef.current) {
          setSaveStatus("error");
          setSaveError(errorMessage(error));
        }
        return;
      }
    }
    // A delayed flush for an old page must never be sent after the reader
    // moved elsewhere; the server revision guard is the second line of defense.
    if (!page || target !== activeRef.current) return;
    await runSaveRef.current(page, true);
  }, [cancelSaveTimer, workId]);
  flushGlobalRef.current = flushGlobal;

  const queueSave = useCallback((global: number, immediate: boolean) => {
    dirtyRef.current = true;
    cancelSaveTimer();
    if (immediate) {
      void flushGlobalRef.current(global);
      return;
    }
    saveTimerRef.current = window.setTimeout(() => {
      saveTimerRef.current = null;
      void flushGlobalRef.current(global);
    }, 280);
  }, [cancelSaveTimer]);
  queueSaveRef.current = queueSave;

  const sendKeepalive = useCallback(() => {
    if (!dirtyRef.current) return;
    const page = pagesRef.current.find((entry) => entry.globalIndex === activeRef.current);
    if (!page) return;
    const revision = revisionRef.current + 1;
    revisionRef.current = revision;
    try {
      void fetch(`/api/works/${encodeURIComponent(workId)}/comic/progress`, {
        method: "PUT",
        credentials: "include",
        keepalive: true,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          chapterId: page.chapterId,
          pageId: page.pageId,
          revision,
          ...(historyEpochRef.current > 0 ? { historyEpoch: historyEpochRef.current } : {}),
        }),
      });
    } catch {
      /* best effort while the page is being hidden or torn down */
    }
  }, [workId]);
  sendKeepaliveRef.current = sendKeepalive;

  const handleClose = useCallback(async () => {
    if (closingRef.current) return;
    closingRef.current = true;
    setClosing(true);
    cancelSaveTimer();
    try {
      if (structureRef.current && structureRef.current.totalPages > 0 && dirtyRef.current) {
        await flushGlobalRef.current(activeRef.current);
      }
      if (inflightRef.current) {
        await Promise.race([
          inflightRef.current,
          new Promise<void>((resolve) => window.setTimeout(resolve, 1800)),
        ]);
      }
    } finally {
      onClose();
    }
  }, [cancelSaveTimer, onClose]);
  handleCloseRef.current = handleClose;

  // Place a jump target at its offset; while images above it are still
  // loading the scroll container may clamp, so the pending jump stays active
  // until the target can actually reach the offset (or the viewport bottom).
  const placePendingJump = (container: HTMLElement, jump: { global: number; offset: number }): boolean => {
    const element = findPageElement(container, jump.global);
    if (!element) return false;
    const cRect = container.getBoundingClientRect();
    const currentTop = element.getBoundingClientRect().top - cRect.top;
    const delta = currentTop - jump.offset;
    if (Math.abs(delta) > 1) {
      const maxScroll = Math.max(0, container.scrollHeight - container.clientHeight);
      container.scrollTop = Math.max(0, Math.min(maxScroll, container.scrollTop + delta));
    }
    const afterTop = element.getBoundingClientRect().top - cRect.top;
    anchorRef.current = {
      pageId: element.dataset.pageId ?? "",
      top: afterTop,
    };
    if (Math.abs(afterTop - jump.offset) <= 2) {
      pendingJumpRef.current = null;
      pendingAnchorRef.current = null;
      return true;
    }
    return false;
  };

  // Load structure and saved progress, then fetch only the first page window.
  useEffect(() => {
    if (!open) return;
    if (lastWorkRef.current !== workId) {
      lastWorkRef.current = workId;
      consumedRef.current = false;
      initialOptionsRef.current = { fromStart: initialFromStart, chapterId: initialChapterId };
    }
    const generation = ++loadGenRef.current;
    windowReqRef.current += 1;
    loadingWindowRef.current = false;
    cancelSaveTimer();
    saveSeqRef.current = 0;
    latestSaveSeqRef.current = 0;
    inflightRef.current = null;
    dirtyRef.current = false;
    pendingSaveGlobalRef.current = null;
    pendingJumpRef.current = null;
    pendingAnchorRef.current = null;
    anchorRef.current = null;
    closingRef.current = false;
    setClosing(false);
    setStructure(null);
    structureRef.current = null;
    setLoadError(null);
    setPages([]);
    pagesRef.current = [];
    setActiveGlobal(0);
    activeRef.current = 0;
    revisionRef.current = 0;
    setSaveStatus("idle");
    setSaveError(null);
    setWindowLoading(false);
    setWindowError(null);
    setImageState({});
    setReloadNonce({});
    setJumpInput("1");
    setJumpError(null);
    let cancelled = false;
    Promise.all([client.v2.comic(workId), client.v2.comicProgress(workId)])
      .then(async ([comic, progress]) => {
        if (cancelled || generation !== loadGenRef.current) return;
        structureRef.current = comic;
        setStructure(comic);
        const options = consumedRef.current ? { fromStart: false, chapterId: "" } : initialOptionsRef.current;
        consumedRef.current = true;
        let target = 0;
        if (options.chapterId) {
          const chapter = comic.chapters.find((entry) => entry.chapterId === options.chapterId);
          if (chapter) target = chapter.startPage;
        } else if (options.fromStart) {
          target = 0;
        } else if (progress.saved && progress.globalIndex >= 0 && progress.globalIndex < comic.totalPages) {
          target = progress.globalIndex;
        }
        target = clampGlobalIndex(target, comic.totalPages);
        revisionRef.current = progress.revision;
        activeRef.current = target;
        setActiveGlobal(target);
        setJumpInput(String(target + 1));
        if (progress.saved && progress.globalIndex === target && !options.fromStart && !options.chapterId) {
          setSaveStatus("saved");
        }
        if (comic.totalPages <= 0) return;
        void recordHistoryRef.current({ workId, kind: "comic" });
        const win = windowForTarget(target, comic.totalPages);
        pendingJumpRef.current = { global: target, offset: 8 };
        const loaded = await loadWindowRef.current(win.offset, win.limit, "replace", generation);
        if (cancelled || generation !== loadGenRef.current || !loaded) return;
        const needsInitialSave = !progress.saved || options.fromStart || Boolean(options.chapterId) || progress.globalIndex !== target;
        if (needsInitialSave) {
          dirtyRef.current = true;
          void flushGlobalRef.current(target);
        }
      })
      .catch((error) => {
        if (cancelled || generation !== loadGenRef.current) return;
        setLoadError(errorMessage(error));
      });
    return () => {
      cancelled = true;
    };
  }, [open, workId, loadRevision, initialFromStart, initialChapterId, cancelSaveTimer]);

  useEffect(() => {
    const onPageHide = () => sendKeepaliveRef.current();
    const onVisibility = () => {
      if (document.visibilityState === "hidden") sendKeepaliveRef.current();
    };
    window.addEventListener("pagehide", onPageHide);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.removeEventListener("pagehide", onPageHide);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, []);

  useEffect(() => () => {
    cancelSaveTimer();
    if (dirtyRef.current) sendKeepaliveRef.current();
    loadGenRef.current += 1;
    windowReqRef.current += 1;
    if (scrollRafRef.current) window.cancelAnimationFrame(scrollRafRef.current);
  }, [cancelSaveTimer]);

  // Keep the active page visually anchored while images above it change height.
  useEffect(() => {
    const content = contentRef.current;
    const container = scrollRef.current;
    if (!content || !container || typeof ResizeObserver === "undefined") return;
    let raf = 0;
    const observer = new ResizeObserver(() => {
      if (pendingAnchorRef.current) return;
      if (!pendingJumpRef.current && !anchorRef.current) return;
      if (raf) window.cancelAnimationFrame(raf);
      raf = window.requestAnimationFrame(() => {
        raf = 0;
        const jump = pendingJumpRef.current;
        if (jump) {
          placePendingJump(container, jump);
          return;
        }
        const anchor = anchorRef.current;
        if (!anchor) return;
        const element = findPageElementById(container, anchor.pageId);
        if (!element) return;
        const cRect = container.getBoundingClientRect();
        const currentTop = element.getBoundingClientRect().top - cRect.top;
        const delta = currentTop - anchor.top;
        if (Math.abs(delta) > 0.5) container.scrollTop += delta;
      });
    });
    observer.observe(content);
    return () => {
      if (raf) window.cancelAnimationFrame(raf);
      observer.disconnect();
    };
  }, [structure]);

  useLayoutEffect(() => {
    const container = scrollRef.current;
    if (!container) return;
    const pendingJump = pendingJumpRef.current;
    if (pendingJump) {
      placePendingJump(container, pendingJump);
      return;
    }
    const anchor = pendingAnchorRef.current;
    if (!anchor) return;
    pendingAnchorRef.current = null;
    const element = findPageElementById(container, anchor.pageId);
    if (!element) return;
    const cRect = container.getBoundingClientRect();
    const currentTop = element.getBoundingClientRect().top - cRect.top;
    container.scrollTop += currentTop - anchor.top;
    anchorRef.current = anchor;
  }, [pages, layoutTick, structure]);

  const jumpToGlobal = useCallback((rawTarget: number, options: { save?: boolean } = {}) => {
    const comic = structureRef.current;
    if (!comic || comic.totalPages <= 0) return;
    const target = clampGlobalIndex(rawTarget, comic.totalPages);
    cancelSaveTimer();
    setJumpError(null);
    activeRef.current = target;
    setActiveGlobal(target);
    setJumpInput(String(target + 1));
    pendingJumpRef.current = { global: target, offset: 8 };
    const existing = pagesRef.current.some((page) => page.globalIndex === target);
    if (existing) {
      setLayoutTick((value) => value + 1);
    } else {
      windowReqRef.current += 1;
      loadingWindowRef.current = false;
      const win = windowForTarget(target, comic.totalPages);
      void loadWindowRef.current(win.offset, win.limit, "replace", loadGenRef.current);
    }
    if (options.save !== false) {
      dirtyRef.current = true;
      void flushGlobalRef.current(target);
    }
  }, [cancelSaveTimer]);

  const jumpToChapter = useCallback((chapterIndex: number) => {
    const comic = structureRef.current;
    if (!comic) return;
    const chapter = comic.chapters[chapterIndex];
    if (!chapter) return;
    jumpToGlobal(chapter.startPage);
  }, [jumpToGlobal]);

  const handleScroll = () => {
    if (scrollRafRef.current) return;
    scrollRafRef.current = window.requestAnimationFrame(() => {
      scrollRafRef.current = 0;
      const container = scrollRef.current;
      const comic = structureRef.current;
      if (!container || !comic || comic.totalPages <= 0) return;
      // Programmatic jump scrolls (and their clamped intermediate positions
      // while images load) must not overwrite the target page.
      if (pendingJumpRef.current) return;
      const pageEls = Array.from(container.querySelectorAll<HTMLElement>("[data-comic-page]"));
      if (pageEls.length === 0) return;
      const cRect = container.getBoundingClientRect();
      const marker = cRect.top + container.clientHeight * 0.35;
      let activeEl = pageEls[0];
      for (const element of pageEls) {
        if (element.getBoundingClientRect().top <= marker) activeEl = element;
        else break;
      }
      if (container.scrollTop + container.clientHeight >= container.scrollHeight - 4) {
        activeEl = pageEls[pageEls.length - 1];
      }
      const global = Number(activeEl.dataset.comicPage ?? "0");
      const pageId = activeEl.dataset.pageId ?? "";
      anchorRef.current = {
        pageId,
        top: activeEl.getBoundingClientRect().top - cRect.top,
      };
      if (Number.isFinite(global) && global !== activeRef.current) {
        activeRef.current = global;
        setActiveGlobal(global);
        setJumpInput(String(global + 1));
        setJumpError(null);
        queueSaveRef.current(global, false);
      }
      if (loadingWindowRef.current) return;
      const firstPage = pagesRef.current[0];
      const lastPage = pagesRef.current[pagesRef.current.length - 1];
      if (!firstPage || !lastPage) return;
      const firstEl = pageEls[0];
      const lastEl = pageEls[pageEls.length - 1];
      const lastRect = lastEl.getBoundingClientRect();
      const firstRect = firstEl.getBoundingClientRect();
      if (lastPage.globalIndex < comic.totalPages - 1 && lastRect.bottom <= cRect.bottom + cRect.height * COMIC_PRELOAD_FACTOR) {
        const offset = lastPage.globalIndex + 1;
        const limit = Math.min(COMIC_WINDOW_CHUNK, comic.totalPages - offset);
        void loadWindowRef.current(offset, limit, "append", loadGenRef.current);
      } else if (firstPage.globalIndex > 0 && firstRect.top >= cRect.top - cRect.height * 0.5) {
        const offset = Math.max(0, firstPage.globalIndex - COMIC_WINDOW_CHUNK);
        const limit = firstPage.globalIndex - offset;
        void loadWindowRef.current(offset, limit, "prepend", loadGenRef.current);
      }
    });
  };

  const handleJumpSubmit = (event: FormEvent) => {
    event.preventDefault();
    const comic = structureRef.current;
    if (!comic || comic.totalPages <= 0) return;
    const raw = jumpInput.trim();
    const parsed = parsePageJump(raw, comic.totalPages);
    const value = Number(raw);
    if (parsed === null || !/^\d+$/.test(raw) || value < 1 || value > comic.totalPages) {
      setJumpError(`请输入 1 到 ${comic.totalPages} 之间的页码`);
      return;
    }
    jumpToGlobal(parsed - 1);
  };

  const retryWindow = () => {
    const request = lastWindowRequestRef.current;
    if (!request) return;
    void loadWindowRef.current(request.offset, request.limit, request.mode, loadGenRef.current);
  };

  const markLoaded = (pageId: string) => {
    setImageState((previous) => (previous[pageId] === "loaded" ? previous : { ...previous, [pageId]: "loaded" }));
  };
  const markError = (pageId: string) => {
    setImageState((previous) => (previous[pageId] === "error" ? previous : { ...previous, [pageId]: "error" }));
  };
  const retryPage = (pageId: string) => {
    setImageState((previous) => ({ ...previous, [pageId]: "loading" }));
    setReloadNonce((previous) => ({ ...previous, [pageId]: (previous[pageId] ?? 0) + 1 }));
  };

  const chapterByPage = useMemo(() => {
    const map = new Map<string, NonNullable<ReturnType<typeof chapterForGlobal>>>();
    for (const chapter of structure?.chapters ?? []) map.set(chapter.chapterId, chapter);
    return map;
  }, [structure]);

  if (!open) return null;

  if (!structure) {
    return (
      <V2Dialog
        open={open}
        onClose={() => { void handleCloseRef.current(); }}
        className="v2-reader"
        ariaLabel={`漫画阅读器：${workTitle}`}
      >
        <div className="v2-reader__state" id="reader-loading" role="status" aria-live="polite">
          {loadError ? (
            <>
              <ImageOff size={30} aria-hidden="true" />
              <b>无法打开漫画阅读器</b>
              <p id="reader-load-error">{loadError}</p>
              <div className="v2-reader__state-actions">
                <button type="button" id="reader-load-retry" className="v2-button v2-button--primary" onClick={() => setLoadRevision((value) => value + 1)}>
                  <RotateCcw size={14} aria-hidden="true" /> 重试
                </button>
                <button type="button" id="reader-load-close" className="v2-button v2-button--outline" onClick={() => { void handleCloseRef.current(); }}>
                  返回
                </button>
              </div>
            </>
          ) : (
            <>
              <LoaderCircle size={26} className="v2-spin" aria-hidden="true" />
              <span>正在读取漫画结构与阅读进度…</span>
            </>
          )}
        </div>
      </V2Dialog>
    );
  }

  const totalPages = structure.totalPages;
  if (totalPages <= 0) {
    return (
      <V2Dialog
        open={open}
        onClose={() => { void handleCloseRef.current(); }}
        className="v2-reader"
        ariaLabel={`漫画阅读器：${structure.title}`}
      >
        <div className="v2-reader__state" id="reader-empty">
          <BookOpen size={30} aria-hidden="true" />
          <b>{structure.title}</b>
          <p>{structure.evidenceNote || "该作品暂无可阅读的图片页"}</p>
          <div className="v2-reader__state-actions">
            <button type="button" id="reader-empty-close" className="v2-button v2-button--primary" onClick={() => { void handleCloseRef.current(); }}>
              返回
            </button>
          </div>
        </div>
      </V2Dialog>
    );
  }

  const chapters = structure.chapters;
  const safeActive = clampGlobalIndex(activeGlobal, totalPages);
  const percent = comicPercent(safeActive, totalPages);
  const isFinished = safeActive >= totalPages - 1;
  const activeChapterIndex = findChapterIndex(chapters, safeActive);
  const activeChapter = chapterForGlobal(chapters, safeActive);
  const hasPrevChapter = activeChapterIndex > 0;
  const hasNextChapter = activeChapterIndex >= 0 && activeChapterIndex < chapters.length - 1;
  const firstGlobal = pages[0]?.globalIndex ?? safeActive;
  const lastGlobal = pages[pages.length - 1]?.globalIndex ?? safeActive;
  const saveStatusText = saveStatus === "saving"
    ? "保存中…"
    : saveStatus === "error"
      ? "保存失败"
      : saveStatus === "saved"
        ? "已保存"
        : "进度未保存";
  const readerLabel = activeChapter?.title ?? "全一卷";

  return (
    <V2Dialog
      open={open}
      onClose={() => { void handleCloseRef.current(); }}
      className="v2-reader"
      ariaLabel={`漫画阅读器：${structure.title}`}
    >
      <div className="v2-reader__inner">
        <header className="v2-reader__top" id="reader-topbar">
          <button
            type="button"
            id="reader-close"
            className="v2-reader__back"
            onClick={() => { void handleCloseRef.current(); }}
            disabled={closing}
            aria-label="返回上一页"
          >
            <ArrowLeft size={16} aria-hidden="true" /> 返回
          </button>
          <div className="v2-reader__title">
            <span className="v2-reader__chip">连读漫画</span>
            <b>{structure.title}</b>
            <span className="v2-reader__sep">·</span>
            <span id="reader-chapter-label">{readerLabel}</span>
          </div>
          <div className="v2-reader__actions">
            {onToggleWorkFavorite && (
              <button
                type="button"
                id="reader-favorite-btn"
                className={`v2-reader__chapter-btn v2-reader__fav${workFavorited ? " is-fav" : ""}`}
                aria-pressed={workFavorited}
                aria-label={workFavorited ? "取消收藏作品" : "收藏作品"}
                disabled={favoritePending}
                onClick={onToggleWorkFavorite}
              >
                <Heart size={15} fill={workFavorited ? "currentColor" : "none"} aria-hidden="true" />
                {workFavorited ? "已收藏" : "收藏"}
              </button>
            )}
            <span
              id="reader-save-status"
              className={`v2-reader__save is-${saveStatus}`}
              data-save-status={saveStatus}
              title={saveError ?? undefined}
              role="status"
            >
              {saveStatusText}
            </span>
            <span id="reader-percent" className="v2-reader__pct">已读 {percent}%</span>
            {isFinished && <span id="reader-finished-badge" className="v2-reader__done">已读完</span>}
            <button
              type="button"
              id="reader-prev-chapter"
              className="v2-reader__chapter-btn"
              disabled={!hasPrevChapter}
              onClick={() => jumpToChapter(activeChapterIndex - 1)}
              aria-label="上一章"
            >
              <ChevronLeft size={15} aria-hidden="true" /> 上一章
            </button>
            <button
              type="button"
              id="reader-next-chapter"
              className="v2-reader__chapter-btn"
              disabled={!hasNextChapter}
              onClick={() => jumpToChapter(activeChapterIndex + 1)}
              aria-label="下一章"
            >
              下一章 <ChevronRight size={15} aria-hidden="true" />
            </button>
          </div>
        </header>

        <div
          className="v2-reader__progress"
          id="reader-progress-bar"
          role="progressbar"
          aria-label="阅读进度"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percent}
        >
          <span style={{ width: `${percent}%` }} />
        </div>

        <div className="v2-reader__controls">
          <div className="v2-reader__pills" id="reader-chapter-pills" aria-label="章节跳转">
            {chapters.map((chapter, index) => {
              const active = index === activeChapterIndex;
              const complete = isChapterComplete(chapter, safeActive, isFinished);
              return (
                <button
                  key={chapter.chapterId}
                  type="button"
                  id={`reader-pill-${index}`}
                  data-chapter-id={chapter.chapterId}
                  className={`v2-reader__pill${active ? " is-active" : ""}${complete ? " is-read" : ""}`}
                  aria-current={active ? "true" : undefined}
                  onClick={() => jumpToChapter(index)}
                  title={`${chapter.title} · ${chapter.pageCount} 页`}
                >
                  <span>{chapter.title}</span>
                  {complete && <Check size={12} aria-hidden="true" />}
                </button>
              );
            })}
          </div>
          <form className="v2-reader__jump" onSubmit={handleJumpSubmit} noValidate>
            <label htmlFor="reader-page-input">页码</label>
            <input
              id="reader-page-input"
              type="number"
              min={1}
              max={totalPages}
              inputMode="numeric"
              value={jumpInput}
              onChange={(event) => {
                setJumpInput(event.target.value);
                setJumpError(null);
              }}
              aria-label={`跳到页码，共 ${totalPages} 页`}
              aria-invalid={jumpError ? true : undefined}
              aria-describedby={jumpError ? "reader-jump-error" : undefined}
            />
            <span className="v2-reader__jump-total">/ {totalPages}</span>
            <button type="submit" id="reader-page-jump" className="v2-button v2-button--primary v2-button--sm">跳转</button>
          </form>
        </div>
        {jumpError && <div className="v2-reader__notice" id="reader-jump-error" role="alert">{jumpError}</div>}
        {windowError && (
          <div className="v2-reader__notice" id="reader-window-error" role="alert">
            <span>{windowError}</span>
            <button type="button" id="reader-window-retry" onClick={retryWindow}>重试加载</button>
          </div>
        )}

        <div
          className="v2-reader__scroll"
          id="comic-scroll"
          ref={scrollRef}
          tabIndex={0}
          data-autofocus
          onScroll={handleScroll}
          onWheel={() => { pendingJumpRef.current = null; }}
          onTouchStart={() => { pendingJumpRef.current = null; }}
          onPointerDown={() => { pendingJumpRef.current = null; }}
          onKeyDown={() => { pendingJumpRef.current = null; }}
          data-total-pages={totalPages}
          data-window-start={firstGlobal}
          data-window-end={lastGlobal}
          data-active-global={safeActive}
          data-percent={percent}
          data-finished={isFinished ? "true" : "false"}
          data-revision={revisionRef.current}
          data-save-status={saveStatus}
          aria-label="漫画连续滚动区域"
        >
          <div className="v2-reader__content" ref={contentRef}>
            {firstGlobal === 0 && (
              <div className="v2-reader__intro" id="reader-intro">
                <div className="v2-reader__intro-copy">
                  <span className="v2-eyebrow">READER · 连续阅读</span>
                  <h2>{structure.title}</h2>
                  <p>{structure.evidenceNote}</p>
                </div>
                <dl>
                  <div><dt>总页数</dt><dd>{totalPages}</dd></div>
                  <div><dt>章节</dt><dd>{chapters.length}</dd></div>
                  <div><dt>页序依据</dt><dd>{structure.evidence === "chapter_directories" ? "章节目录标记" : "单卷自然排序"}</dd></div>
                </dl>
              </div>
            )}

            {pages.map((page) => {
              const chapter = chapterByPage.get(page.chapterId) ?? chapterForGlobal(chapters, page.globalIndex);
              const isFirstOfChapter = page.pageIndex === 0;
              const isLastOfChapter = chapter ? page.pageIndex === chapter.pageCount - 1 : false;
              const isFinalPage = page.globalIndex === totalPages - 1;
              const nextChapter = chapter ? chapters[chapter.index + 1] : undefined;
              const state = imageState[page.pageId] ?? "loading";
              const nonce = reloadNonce[page.pageId] ?? 0;
              return (
                <Fragment key={page.pageId}>
                  {isFirstOfChapter && chapter && (
                    <div
                      className="v2-reader__chapter-head"
                      id={`comic-chapter-${chapter.index}`}
                      data-chapter-id={chapter.chapterId}
                    >
                      <span>{structure.evidence === "chapter_directories" ? `第 ${chapter.index + 1} 章` : "单卷"}</span>
                      <h2>{chapter.title}</h2>
                      <p>本章 {chapter.pageCount} 页 · 从第 {chapter.startPage + 1} 页开始</p>
                    </div>
                  )}
                  <figure
                    className="v2-reader__page"
                    id={`comic-page-${page.globalIndex}`}
                    data-comic-page={page.globalIndex}
                    data-page-id={page.pageId}
                    data-chapter-id={page.chapterId}
                  >
                    <div className="v2-reader__page-art" data-state={state}>
                      {state === "error" ? (
                        <div className="v2-reader__missing" id={`comic-page-error-${page.globalIndex}`} role="alert">
                          <ImageOff size={30} aria-hidden="true" />
                          <b>第 {page.globalIndex + 1} 页暂时无法显示</b>
                          <p>图片可能缺失、损坏或超出读取限制，可重新加载该页。</p>
                          <button
                            type="button"
                            id={`comic-page-retry-${page.globalIndex}`}
                            className="v2-reader__retry"
                            onClick={() => retryPage(page.pageId)}
                          >
                            重新加载
                          </button>
                        </div>
                      ) : (
                        <>
                          {state !== "loaded" && (
                            <div className="v2-reader__placeholder" aria-hidden="true">
                              <LoaderCircle size={22} className="v2-spin" />
                              <span>正在加载第 {page.globalIndex + 1} 页…</span>
                            </div>
                          )}
                          <img
                            key={`${page.pageId}:${nonce}`}
                            id={`comic-page-img-${page.globalIndex}`}
                            className={`v2-reader__img${state === "loaded" ? " is-loaded" : ""}`}
                            data-image-page={page.globalIndex}
                            src={client.v2.imageOriginalUrl(workId, page.pageId)}
                            alt={`第 ${page.globalIndex + 1} 页 · ${page.fileName}`}
                            draggable={false}
                            decoding="async"
                            loading="eager"
                            onLoad={() => markLoaded(page.pageId)}
                            onError={() => markError(page.pageId)}
                          />
                        </>
                      )}
                    </div>
                    <figcaption>
                      第 {page.globalIndex + 1} / {totalPages} 页 · {page.fileName}
                    </figcaption>
                  </figure>
                  {isLastOfChapter && !isFinalPage && chapter && nextChapter && (
                    <div className="v2-reader__chapter-end" id={`comic-chapter-end-${chapter.index}`}>
                      <div>
                        <span>本章完</span>
                        <b>{chapter.title}</b>
                        <p>下一章：{nextChapter.title} · 共 {nextChapter.pageCount} 页</p>
                      </div>
                      <button
                        type="button"
                        id={`comic-chapter-next-${chapter.index}`}
                        className="v2-button v2-button--primary"
                        onClick={() => jumpToChapter(chapter.index + 1)}
                      >
                        下一章：{nextChapter.title} <ArrowRight size={15} aria-hidden="true" />
                      </button>
                    </div>
                  )}
                  {isFinalPage && (
                    <div
                      className={`v2-reader__finish${isFinished ? " is-done" : ""}`}
                      id="reader-finished"
                      data-finished={isFinished ? "true" : "false"}
                      aria-live="polite"
                    >
                      <span className="v2-reader__finish-icon" aria-hidden="true">
                        {isFinished ? <CheckCircle2 size={26} /> : <BookOpen size={26} />}
                      </span>
                      <div>
                        <span className="v2-eyebrow">READING COMPLETE</span>
                        <h3>{isFinished ? "已读完" : "已到达最后一页"}</h3>
                        <p>{structure.title} · 共 {totalPages} 页 · 已读 {percent}%</p>
                      </div>
                      <button
                        type="button"
                        id="reader-restart"
                        className="v2-button v2-button--outline"
                        onClick={() => jumpToGlobal(0)}
                      >
                        <RotateCcw size={14} aria-hidden="true" /> 从头重读
                      </button>
                    </div>
                  )}
                </Fragment>
              );
            })}

            {windowLoading && (
              <div className="v2-reader__window-loading" id="reader-window-loading" role="status">
                <LoaderCircle size={18} className="v2-spin" aria-hidden="true" />
                <span>正在按需加载更多页面…</span>
              </div>
            )}
          </div>
        </div>
      </div>
    </V2Dialog>
  );
}
