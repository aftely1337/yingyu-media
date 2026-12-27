import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
  type TouchEvent as ReactTouchEvent,
} from "react";
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  Eye,
  EyeOff,
  GalleryVerticalEnd,
  Heart,
  ImageOff,
  Keyboard,
  LoaderCircle,
  Pause,
  Play,
  ZoomIn,
  ZoomOut,
} from "lucide-react";
import { client } from "@/client";
import { ViewportImage, whenMediaIdle } from "./ViewportImage";
import type { V2ItemSort, V2WorkItem } from "@91/client";
import { V2Dialog } from "./shared";
import { formatBytes } from "./format";
import { errorMessage, useMediaQuery } from "./hooks";
import {
  AUTOPLAY_INTERVAL_MS,
  CONTINUOUS_WINDOW_CHUNK,
  IMAGE_MAX_ZOOM,
  clampImageIndex,
  clampPan,
  clampZoom,
  continuousWindow,
  fetchAllImageItems,
  findImageIndex,
  imageCounter,
  nextZoom,
  preloadNeighborIndexes,
  stepImageIndex,
  swipeDelta,
  touchDistance,
} from "./imageViewerModel";
import type { ImageFavoritesStatus } from "./useImageFavorites";

type ImageViewerProps = {
  open: boolean;
  workId: string;
  workTitle: string;
  initialItem: V2WorkItem | null;
  sort: V2ItemSort;
  favorites: Set<string>;
  favoritesStatus: ImageFavoritesStatus;
  favoritePending: Set<string>;
  favoriteError: string | null;
  onToggleFavorite: (item: V2WorkItem) => void;
  onRetryFavorites: () => void;
  onClose: () => void;
  onViewImage?: (item: V2WorkItem) => void;
  /** Test seam: defaults to the real slideshow interval. */
  autoplayIntervalMs?: number;
};

type ImageLoadState = { itemId: string; state: "loading" | "loaded" | "error" };
function cancelOnDetach(image: HTMLImageElement | null) {
  if (!image) return;
  if (!image.hasAttribute("src") && image.dataset.original) image.src = image.dataset.original;
  return () => {
    image.dataset.original = image.src;
    if (!image.complete) image.removeAttribute("src");
  };
}

type ImageViewMode = "single" | "continuous";
type ContinuousWindow = { start: number; end: number };

type TouchTracker = {
  startX: number;
  startY: number;
  ignore: boolean;
  multi: boolean;
  pinchBase: {
    distance: number;
    zoom: number;
    panX: number;
    panY: number;
    midX: number;
    midY: number;
  } | null;
  panBase: { x: number; y: number; panX: number; panY: number } | null;
};

function emptyTouch(): TouchTracker {
  return { startX: 0, startY: 0, ignore: false, multi: false, pinchBase: null, panBase: null };
}

const CONTINUOUS_JUMP_OFFSET = 8;
const INTERACTIVE_SELECTOR = "button, a, input, select, textarea, [role='button']";

function isInteractiveTarget(target: EventTarget | null): boolean {
  const element = target as Element | null;
  return Boolean(element && typeof element.closest === "function" && element.closest(INTERACTIVE_SELECTOR));
}

export function ImageViewer({
  open,
  workId,
  workTitle,
  initialItem,
  sort,
  favorites,
  favoritesStatus,
  favoritePending,
  favoriteError,
  onToggleFavorite,
  onRetryFavorites,
  onClose,
  onViewImage,
  autoplayIntervalMs,
}: ImageViewerProps) {
  const isMobile = useMediaQuery("(max-width: 900px)");
  const [items, setItems] = useState<V2WorkItem[]>([]);
  const [index, setIndex] = useState(0);
  const [sequenceStatus, setSequenceStatus] = useState<"idle" | "loading" | "ready" | "error">("idle");
  const [sequenceError, setSequenceError] = useState<string | null>(null);
  const [sequenceRevision, setSequenceRevision] = useState(0);
  const [imageStatus, setImageStatus] = useState<ImageLoadState>({ itemId: "", state: "loading" });
  const [failedThumbs, setFailedThumbs] = useState<Set<string>>(() => new Set());
  const [reloadNonce, setReloadNonce] = useState(0);

  // Immersive controls state.
  const [controlsHidden, setControlsHidden] = useState(false);
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [panning, setPanning] = useState(false);
  const [viewMode, setViewMode] = useState<ImageViewMode>("single");
  const [playing, setPlaying] = useState(false);
  const [autoplayNotice, setAutoplayNotice] = useState("");
  const [failedPages, setFailedPages] = useState<Set<string>>(() => new Set());
  const [pageReloads, setPageReloads] = useState<Record<string, number>>({});
  const [cWindow, setCWindow] = useState<ContinuousWindow>({ start: 0, end: 0 });
  const [cLayoutTick, setCLayoutTick] = useState(0);

  const sequenceGenRef = useRef(0);
  const currentIdRef = useRef("");
  const onViewImageRef = useRef(onViewImage);
  onViewImageRef.current = onViewImage;
  const touchRef = useRef<TouchTracker>(emptyTouch());
  const thumbStripRef = useRef<HTMLDivElement>(null);
  const keyHandlerRef = useRef<(event: KeyboardEvent) => void>(() => {});
  const stageRef = useRef<HTMLDivElement>(null);
  const continuousRef = useRef<HTMLDivElement>(null);
  const continuousContentRef = useRef<HTMLDivElement>(null);
  const zoomRef = useRef(zoom);
  const panRef = useRef(pan);
  const viewModeRef = useRef(viewMode);
  const indexRef = useRef(0);
  const itemsRef = useRef<V2WorkItem[]>([]);
  const cWindowRef = useRef(cWindow);
  const cJumpRef = useRef<{ index: number; offset: number } | null>(null);
  const cAnchorRef = useRef<{ index: number; top: number } | null>(null);
  const scrollRafRef = useRef<number | null>(null);
  const pointerPanRef = useRef<{ pointerId: number; startX: number; startY: number; panX: number; panY: number } | null>(null);
  const wasOpenRef = useRef(false);
  const advanceRef = useRef<() => void>(() => {});
  const toggleAutoplayRef = useRef<() => void>(() => {});
  const applyZoomStepRef = useRef<(direction: 1 | -1) => void>(() => {});
  const resetImmersiveRef = useRef<() => void>(() => {});

  const safeIndex = clampImageIndex(index, items.length);
  const current = items[safeIndex] ?? null;
  currentIdRef.current = current?.itemId ?? "";
  const currentItemId = current?.itemId ?? "";
  const continuous = viewMode === "continuous";

  zoomRef.current = zoom;
  panRef.current = pan;
  viewModeRef.current = viewMode;
  indexRef.current = safeIndex;
  itemsRef.current = items;
  cWindowRef.current = cWindow;

  const resetImmersive = () => {
    setControlsHidden(false);
    setZoom(1);
    setPan({ x: 0, y: 0 });
    setPanning(false);
    setViewMode("single");
    setPlaying(false);
    setAutoplayNotice("");
    setFailedPages(new Set());
    setPageReloads({});
    setCWindow({ start: 0, end: 0 });
    cWindowRef.current = { start: 0, end: 0 };
    cJumpRef.current = null;
    cAnchorRef.current = null;
    pointerPanRef.current = null;
    touchRef.current = emptyTouch();
  };
  resetImmersiveRef.current = resetImmersive;

  const clampPanForView = (nextX: number, nextY: number, nextZoom: number) => {
    const stage = stageRef.current;
    const image = stage?.querySelector<HTMLElement>("#viewer-image");
    const width = image?.clientWidth || stage?.clientWidth || 0;
    const height = image?.clientHeight || stage?.clientHeight || 0;
    return clampPan(nextX, nextY, nextZoom, width, height);
  };

  const resetZoom = () => {
    setZoom(1);
    setPan({ x: 0, y: 0 });
  };

  const applyZoomStep = (direction: 1 | -1) => {
    if (viewModeRef.current === "continuous") return;
    setZoom((previous) => nextZoom(previous, direction));
    setPan({ x: 0, y: 0 });
  };
  applyZoomStepRef.current = applyZoomStep;

  const toggleZoom = () => {
    if (viewModeRef.current === "continuous") return;
    setZoom((previous) => (previous > 1 ? 1 : 2));
    setPan({ x: 0, y: 0 });
  };

  const toggleControls = () => setControlsHidden((previous) => !previous);

  const scrollToContinuous = (target: number, resetWindow: boolean) => {
    if (viewModeRef.current !== "continuous") return;
    const total = itemsRef.current.length;
    if (total <= 0) return;
    const nextIndex = clampImageIndex(target, total);
    const currentWindow = cWindowRef.current;
    const outside = nextIndex < currentWindow.start || nextIndex >= currentWindow.end;
    if (resetWindow || outside || currentWindow.end <= currentWindow.start) {
      const start = Math.max(0, nextIndex - 2);
      const end = Math.min(total, start + CONTINUOUS_WINDOW_CHUNK);
      const nextWindow = { start, end: Math.max(end, nextIndex + 1) };
      cJumpRef.current = { index: nextIndex, offset: CONTINUOUS_JUMP_OFFSET };
      cAnchorRef.current = null;
      cWindowRef.current = nextWindow;
      setCWindow(nextWindow);
    } else {
      cJumpRef.current = { index: nextIndex, offset: CONTINUOUS_JUMP_OFFSET };
    }
    setCLayoutTick((value) => value + 1);
  };

  const goTo = (nextIndex: number) => {
    const target = clampImageIndex(nextIndex, itemsRef.current.length);
    if (viewModeRef.current === "continuous") {
      setIndex(target);
      scrollToContinuous(target, false);
      return;
    }
    setIndex(target);
  };

  const step = (delta: number) => {
    const total = itemsRef.current.length;
    if (total <= 0) return;
    const target = stepImageIndex(indexRef.current, delta, total);
    if (target === indexRef.current && viewModeRef.current !== "continuous") return;
    setIndex(target);
    if (viewModeRef.current === "continuous") scrollToContinuous(target, false);
  };
  advanceRef.current = () => step(1);

  const toggleContinuous = () => {
    if (viewModeRef.current === "continuous") {
      cJumpRef.current = null;
      cAnchorRef.current = null;
      setViewMode("single");
      return;
    }
    const total = itemsRef.current.length;
    const target = clampImageIndex(indexRef.current, total);
    const nextWindow = continuousWindow(target, total);
    setZoom(1);
    setPan({ x: 0, y: 0 });
    setPanning(false);
    cJumpRef.current = { index: target, offset: CONTINUOUS_JUMP_OFFSET };
    cAnchorRef.current = null;
    cWindowRef.current = nextWindow;
    setCWindow(nextWindow);
    setViewMode("continuous");
    viewModeRef.current = "continuous";
    setCLayoutTick((value) => value + 1);
  };

  const toggleAutoplay = () => {
    if (playing) {
      setPlaying(false);
      setAutoplayNotice("自动播放已停止");
      return;
    }
    const total = itemsRef.current.length;
    if (total <= 1) {
      setAutoplayNotice("只有一张图片，无需自动播放");
      return;
    }
    const failedNow = viewModeRef.current === "continuous"
      ? failedPages.has(currentItemId)
      : imageStatus.itemId === currentItemId && imageStatus.state === "error";
    if (failedNow) {
      setAutoplayNotice("当前图片无法显示，请先重新加载");
      return;
    }
    if (indexRef.current >= total - 1) {
      goTo(0);
    }
    setAutoplayNotice("");
    setPlaying(true);
  };
  toggleAutoplayRef.current = toggleAutoplay;

  const retryPage = (itemId: string) => {
    setFailedPages((previous) => {
      if (!previous.has(itemId)) return previous;
      const next = new Set(previous);
      next.delete(itemId);
      return next;
    });
    setPageReloads((previous) => ({ ...previous, [itemId]: (previous[itemId] ?? 0) + 1 }));
  };

  // Reset all immersive controls whenever the viewer opens; reopening starts in
  // the familiar single-image view.
  useEffect(() => {
    if (!open) {
      wasOpenRef.current = false;
      return;
    }
    if (!wasOpenRef.current) {
      wasOpenRef.current = true;
      resetImmersiveRef.current();
    }
  }, [open, workId]);

  // Load the full image sequence for this work across API pages. Only the
  // latest open/retry generation may commit, so a slow earlier response cannot
  // replace a newer sequence.
  useEffect(() => {
    if (!open || !initialItem) return;
    const generation = ++sequenceGenRef.current;
    setItems([initialItem]);
    setIndex(0);
    setSequenceStatus("loading");
    setSequenceError(null);
    fetchAllImageItems((page, pageSize) =>
      client.v2.workItems(workId, { mediaType: "image", sort, page, pageSize }),
    )
      .then((all) => {
        if (sequenceGenRef.current !== generation) return;
        let next = all;
        let position = findImageIndex(next, initialItem.itemId);
        if (position < 0) {
          next = [initialItem, ...next];
          position = 0;
        }
        setItems(next);
        setIndex(position);
        setSequenceStatus("ready");
      })
      .catch((error) => {
        if (sequenceGenRef.current !== generation) return;
        setSequenceStatus("error");
        setSequenceError(errorMessage(error));
      });
    return () => {
      sequenceGenRef.current += 1;
    };
  }, [open, workId, sort, initialItem, sequenceRevision]);

  useEffect(() => {
    setFailedThumbs(new Set());
  }, [open, workId]);

  // Reset load state when the active image changes. Status updates are keyed
  // by item id, so late load/error events from a replaced <img> are ignored.
  useEffect(() => {
    if (!currentItemId) return;
    setImageStatus((prev) =>
      prev.itemId === currentItemId && prev.state === "loaded" ? prev : { itemId: currentItemId, state: "loading" },
    );
  }, [currentItemId]);

  // Each slide starts unzoomed so a gesture on the previous slide never leaks
  // into the next one.
  useLayoutEffect(() => {
    setZoom(1);
    setPan({ x: 0, y: 0 });
    setPanning(false);
    pointerPanRef.current = null;
  }, [currentItemId]);

  // Record an image view only after the slide settles, so rapid arrow-key
  // browsing does not flood history with every intermediate image.
  useEffect(() => {
    if (!open || !currentItemId) return;
    const item = items.find((entry) => entry.itemId === currentItemId);
    if (!item) return;
    const timer = window.setTimeout(() => onViewImageRef.current?.(item), 280);
    return () => window.clearTimeout(timer);
  }, [open, currentItemId, items]);

  // Preload the adjacent originals after the current slide settles. The stage
  // exposes the selected neighbor ids for acceptance checks.
  const preloadIndexes = useMemo(() => preloadNeighborIndexes(safeIndex, items.length), [safeIndex, items.length]);
  const preloadIds = useMemo(
    () => preloadIndexes.map((entry) => items[entry]?.itemId).filter((value): value is string => Boolean(value)),
    [preloadIndexes, items],
  );
  useEffect(() => {
    if (!open || continuous || imageStatus.itemId !== currentItemId || imageStatus.state !== "loaded") return;
    const preloaded: HTMLImageElement[] = [];
    const cancel = whenMediaIdle(() => {
      for (const id of preloadIds) {
        const image = new window.Image();
        image.decoding = "async";
        image.fetchPriority = "low";
        image.src = client.v2.imageOriginalUrl(workId, id);
        preloaded.push(image);
      }
    });
    return () => {
      cancel();
      for (const image of preloaded) image.removeAttribute("src");
    };
  }, [open, continuous, workId, currentItemId, imageStatus, preloadIds]);

  // Keep the active thumbnail visible inside the horizontal strip.
  useEffect(() => {
    if (!open || !current) return;
    const strip = thumbStripRef.current;
    const active = strip?.querySelector<HTMLElement>(".v2-viewer__thumb.is-active");
    if (!strip || !active || typeof strip.scrollTo !== "function") return;
    const left = active.offsetLeft - (strip.clientWidth - active.clientWidth) / 2;
    strip.scrollTo({ left: Math.max(0, left), behavior: "smooth" });
  }, [open, safeIndex, items.length, current]);

  // Keep continuous mode's mounted window valid when the sequence grows (for
  // example when the full page list arrives after the first image opened).
  useEffect(() => {
    if (!open || !continuous) return;
    const total = items.length;
    if (total <= 0) return;
    const target = clampImageIndex(indexRef.current, total);
    const win = cWindowRef.current;
    if (win.end <= win.start || target < win.start || target >= win.end) {
      const nextWindow = continuousWindow(target, total);
      cJumpRef.current = { index: target, offset: CONTINUOUS_JUMP_OFFSET };
      cWindowRef.current = nextWindow;
      setCWindow(nextWindow);
      setCLayoutTick((value) => value + 1);
      return;
    }
    if (total > win.end && win.end < win.start + CONTINUOUS_WINDOW_CHUNK) {
      const nextWindow = { start: win.start, end: Math.min(total, win.start + CONTINUOUS_WINDOW_CHUNK) };
      cWindowRef.current = nextWindow;
      setCWindow(nextWindow);
    }
  }, [open, continuous, items.length]);

  // Place the requested continuous page, or restore the anchor page after
  // pages are prepended above it. Runs after every window/layout change.
  useLayoutEffect(() => {
    if (!open || !continuous) return;
    const container = continuousRef.current;
    if (!container) return;
    const pending = cJumpRef.current;
    if (pending) {
      const element = container.querySelector<HTMLElement>(`[data-cpage-index="${pending.index}"]`);
      if (!element) return;
      const containerTop = container.getBoundingClientRect().top;
      const top = element.getBoundingClientRect().top - containerTop;
      if (Math.abs(top - pending.offset) > 1) container.scrollTop += top - pending.offset;
      // A distant jump can mount pages whose images have not loaded yet and
      // therefore have no height. Keep the jump pinned until the target page
      // has a real height and can actually reach the requested position (its
      // scroll range is limited while pages above it are still collapsed).
      const placedTop = element.getBoundingClientRect().top - containerTop;
      const settled = typeof ResizeObserver === "undefined"
        || (element.getBoundingClientRect().height >= 4 && Math.abs(placedTop - pending.offset) <= 2);
      if (settled) {
        cJumpRef.current = null;
        cAnchorRef.current = { index: pending.index, top: pending.offset };
      }
      return;
    }
    const anchor = cAnchorRef.current;
    if (!anchor) return;
    const element = container.querySelector<HTMLElement>(`[data-cpage-index="${anchor.index}"]`);
    if (!element) return;
    const containerTop = container.getBoundingClientRect().top;
    const top = element.getBoundingClientRect().top - containerTop;
    if (Math.abs(top - anchor.top) > 1) container.scrollTop += top - anchor.top;
  }, [open, continuous, cWindow, cLayoutTick]);

  // Images load asynchronously and change page heights; keep the anchor or
  // jump target pinned while they settle.
  useEffect(() => {
    if (!open || !continuous) return;
    const container = continuousRef.current;
    const content = continuousContentRef.current;
    if (!container || !content || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      const containerTop = container.getBoundingClientRect().top;
      const pending = cJumpRef.current;
      if (pending) {
        const element = container.querySelector<HTMLElement>(`[data-cpage-index="${pending.index}"]`);
        if (!element) return;
        const top = element.getBoundingClientRect().top - containerTop;
        if (Math.abs(top - pending.offset) > 1) container.scrollTop += top - pending.offset;
        const placedTop = element.getBoundingClientRect().top - containerTop;
        if (element.getBoundingClientRect().height >= 4 && Math.abs(placedTop - pending.offset) <= 2) {
          cJumpRef.current = null;
          cAnchorRef.current = { index: pending.index, top: pending.offset };
        }
        return;
      }
      const anchor = cAnchorRef.current;
      if (!anchor) return;
      const element = container.querySelector<HTMLElement>(`[data-cpage-index="${anchor.index}"]`);
      if (!element) return;
      const top = element.getBoundingClientRect().top - containerTop;
      if (Math.abs(top - anchor.top) > 1) container.scrollTop += top - anchor.top;
    });
    observer.observe(content);
    return () => observer.disconnect();
  }, [open, continuous]);

  // Wheel zoom stays on the stage only; continuous mode keeps native scrolling.
  // The stage mounts once items are available, so re-run when it appears.
  const hasCurrent = current !== null;
  useEffect(() => {
    if (!open || !hasCurrent) return;
    const stage = stageRef.current;
    if (!stage) return;
    let lastWheelAt = 0;
    const onWheel = (event: WheelEvent) => {
      if (viewModeRef.current !== "single") return;
      if (Math.abs(event.deltaY) < 1) return;
      event.preventDefault();
      const now = Date.now();
      if (now - lastWheelAt < 140) return;
      lastWheelAt = now;
      applyZoomStepRef.current(event.deltaY < 0 ? 1 : -1);
    };
    stage.addEventListener("wheel", onWheel, { passive: false });
    return () => stage.removeEventListener("wheel", onWheel);
  }, [open, hasCurrent]);

  // Autoplay advances one slide per interval and always stops at the last
  // image, on a failed image, or when the user stops it or closes the viewer.
  const autoplayInterval = autoplayIntervalMs ?? AUTOPLAY_INTERVAL_MS;
  const currentPageFailed = continuous
    ? failedPages.has(currentItemId)
    : imageStatus.itemId === currentItemId && imageStatus.state === "error";
  useEffect(() => {
    if (!open || !playing) return;
    if (items.length <= 1) {
      setPlaying(false);
      setAutoplayNotice("只有一张图片，无需自动播放");
      return;
    }
    if (currentPageFailed) {
      setPlaying(false);
      setAutoplayNotice("当前图片无法显示，自动播放已停止");
      return;
    }
    if (indexRef.current >= items.length - 1) {
      setPlaying(false);
      setAutoplayNotice("已到末尾，自动播放已停止");
      return;
    }
    const timer = window.setTimeout(() => advanceRef.current(), autoplayInterval);
    return () => window.clearTimeout(timer);
  }, [open, playing, safeIndex, items.length, currentPageFailed, autoplayInterval]);

  // Hiding the controls moves focus to the stage so keyboard shortcuts still
  // work; the restore button remains the first visible control.
  useEffect(() => {
    if (open && controlsHidden) stageRef.current?.focus();
  }, [open, controlsHidden]);

  // Cancel any pending continuous scroll frame on close.
  useEffect(() => {
    if (open) return;
    if (scrollRafRef.current !== null && typeof window.cancelAnimationFrame === "function") {
      window.cancelAnimationFrame(scrollRafRef.current);
    }
    scrollRafRef.current = null;
  }, [open]);

  keyHandlerRef.current = (event: KeyboardEvent) => {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const target = event.target as HTMLElement | null;
    if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT" || target.isContentEditable)) {
      return;
    }
    switch (event.key) {
      case "ArrowLeft":
        event.preventDefault();
        step(-1);
        break;
      case "ArrowRight":
        event.preventDefault();
        step(1);
        break;
      case "Home":
        event.preventDefault();
        goTo(0);
        break;
      case "End":
        event.preventDefault();
        goTo(items.length - 1);
        break;
      case "h":
      case "H":
        event.preventDefault();
        toggleControls();
        break;
      case "c":
      case "C":
        event.preventDefault();
        toggleContinuous();
        break;
      case "+":
      case "=":
        event.preventDefault();
        applyZoomStep(1);
        break;
      case "-":
      case "_":
        event.preventDefault();
        applyZoomStep(-1);
        break;
      case "0":
        event.preventDefault();
        resetZoom();
        break;
      case " ":
      case "Spacebar": {
        const interactive = target?.closest?.("button, a, input, select, textarea, [role='button']");
        if (interactive) break;
        event.preventDefault();
        toggleAutoplayRef.current();
        break;
      }
      default:
        break;
    }
  };

  // Listen on the document while open so navigation still works after a
  // focused control (for example the retry button) is replaced mid-load.
  useEffect(() => {
    if (!open) return;
    const listener = (event: KeyboardEvent) => keyHandlerRef.current(event);
    document.addEventListener("keydown", listener);
    return () => document.removeEventListener("keydown", listener);
  }, [open]);

  if (!open || !current) return null;

  const handleClose = () => {
    setPlaying(false);
    onClose();
  };

  const currentWindowStart = cWindow.start;
  const currentWindowEnd = cWindow.end;

  const syncContinuousFromScroll = () => {
    const container = continuousRef.current;
    if (!container) return;
    if (cJumpRef.current) return;
    const total = itemsRef.current.length;
    if (container.clientHeight <= 0) return;
    // Unloaded pages collapse to zero height; ignore them until they have a
    // real box so a jump during loading cannot pick the wrong page.
    const pages = Array.from(container.querySelectorAll<HTMLElement>("[data-cpage-index]"))
      .filter((element) => element.getBoundingClientRect().height >= 4);
    if (!pages.length) return;
    // Content that fits without scrolling (all pages still collapsed) has no
    // meaningful scroll position; keep the requested index and window.
    if (container.scrollHeight <= container.clientHeight + 4) return;
    const containerRect = container.getBoundingClientRect();
    // Scroll events also fire when we adjust scrollTop to keep a page pinned
    // while neighboring images finish loading. If the anchored page is still
    // exactly where the anchor expects it, this was not a user scroll.
    const keptAnchor = cAnchorRef.current;
    if (keptAnchor) {
      const anchorElement = container.querySelector<HTMLElement>(`[data-cpage-index="${keptAnchor.index}"]`);
      if (anchorElement && anchorElement.getBoundingClientRect().height >= 4) {
        const anchorTop = anchorElement.getBoundingClientRect().top - containerRect.top;
        if (Math.abs(anchorTop - keptAnchor.top) <= 2) return;
      }
    }
    const marker = containerRect.top + container.clientHeight * 0.35;
    let activeElement = pages[0];
    for (const element of pages) {
      if (element.getBoundingClientRect().top <= marker) activeElement = element;
      else break;
    }
    if (container.scrollTop + container.clientHeight >= container.scrollHeight - 4) {
      activeElement = pages[pages.length - 1];
    }
    const rawIndex = Number(activeElement.dataset.cpageIndex);
    if (!Number.isFinite(rawIndex)) return;
    const activeIndex = clampImageIndex(rawIndex, total);
    const activeTop = activeElement.getBoundingClientRect().top - containerRect.top;
    cAnchorRef.current = { index: activeIndex, top: activeTop };
    if (activeIndex !== indexRef.current) setIndex(activeIndex);

    const win = cWindowRef.current;
    const nearBottom = container.scrollTop + container.clientHeight >= container.scrollHeight - 400;
    const nearTop = container.scrollTop <= 400;
    if (nearBottom && win.end < total) {
      const nextWindow = { start: win.start, end: Math.min(total, win.end + CONTINUOUS_WINDOW_CHUNK) };
      cWindowRef.current = nextWindow;
      setCWindow(nextWindow);
    } else if (nearTop && win.start > 0) {
      const nextStart = Math.max(0, win.start - CONTINUOUS_WINDOW_CHUNK);
      const nextWindow = { start: nextStart, end: win.end };
      cWindowRef.current = nextWindow;
      setCWindow(nextWindow);
    }
  };

  const handleContinuousScroll = () => {
    if (scrollRafRef.current !== null) return;
    if (typeof window.requestAnimationFrame === "function") {
      scrollRafRef.current = window.requestAnimationFrame(() => {
        scrollRafRef.current = null;
        syncContinuousFromScroll();
      });
      return;
    }
    scrollRafRef.current = window.setTimeout(() => {
      scrollRafRef.current = null;
      syncContinuousFromScroll();
    }, 16) as unknown as number;
  };

  const handleDoubleClick = (event: ReactMouseEvent<HTMLDivElement>) => {
    if (viewModeRef.current === "continuous") return;
    if (isInteractiveTarget(event.target)) return;
    event.preventDefault();
    toggleZoom();
  };

  const handlePointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.pointerType !== "mouse" || event.button !== 0) return;
    if (viewModeRef.current === "continuous" || zoomRef.current <= 1) return;
    if (isInteractiveTarget(event.target)) return;
    pointerPanRef.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      panX: panRef.current.x,
      panY: panRef.current.y,
    };
    setPanning(true);
    try {
      event.currentTarget.setPointerCapture?.(event.pointerId);
    } catch {
      // Pointer capture is best-effort; dragging still works without it.
    }
  };
  const handlePointerMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const drag = pointerPanRef.current;
    if (!drag || drag.pointerId !== event.pointerId) return;
    setPan(clampPanForView(
      drag.panX + (event.clientX - drag.startX),
      drag.panY + (event.clientY - drag.startY),
      zoomRef.current,
    ));
  };
  const handlePointerEnd = (event: ReactPointerEvent<HTMLDivElement>) => {
    const drag = pointerPanRef.current;
    if (!drag || drag.pointerId !== event.pointerId) return;
    pointerPanRef.current = null;
    setPanning(false);
    try {
      event.currentTarget.releasePointerCapture?.(event.pointerId);
    } catch {
      // Ignore capture release failures.
    }
  };

  const handleTouchStart = (event: ReactTouchEvent<HTMLDivElement>) => {
    const touch = event.touches[0];
    if (!touch) return;
    const interactive = isInteractiveTarget(event.target);
    if (event.touches.length >= 2 && !continuous && !interactive) {
      const first = event.touches[0];
      const second = event.touches[1];
      touchRef.current = {
        startX: 0,
        startY: 0,
        ignore: false,
        multi: true,
        pinchBase: {
          distance: touchDistance(first, second),
          zoom: zoomRef.current,
          panX: panRef.current.x,
          panY: panRef.current.y,
          midX: (first.clientX + second.clientX) / 2,
          midY: (first.clientY + second.clientY) / 2,
        },
        panBase: null,
      };
      return;
    }
    touchRef.current = {
      startX: touch.clientX,
      startY: touch.clientY,
      ignore: interactive,
      multi: false,
      pinchBase: null,
      panBase: !continuous && zoomRef.current > 1 && !interactive
        ? { x: touch.clientX, y: touch.clientY, panX: panRef.current.x, panY: panRef.current.y }
        : null,
    };
  };

  const handleTouchMove = (event: ReactTouchEvent<HTMLDivElement>) => {
    const tracker = touchRef.current;
    if (tracker.ignore || continuous) return;
    if (event.touches.length >= 2) {
      const first = event.touches[0];
      const second = event.touches[1];
      if (!tracker.pinchBase) {
        tracker.pinchBase = {
          distance: touchDistance(first, second),
          zoom: zoomRef.current,
          panX: panRef.current.x,
          panY: panRef.current.y,
          midX: (first.clientX + second.clientX) / 2,
          midY: (first.clientY + second.clientY) / 2,
        };
        tracker.panBase = null;
        return;
      }
      if (tracker.pinchBase.distance <= 0) return;
      const distance = touchDistance(first, second);
      const nextLevel = clampZoom(tracker.pinchBase.zoom * (distance / tracker.pinchBase.distance));
      const midX = (first.clientX + second.clientX) / 2;
      const midY = (first.clientY + second.clientY) / 2;
      setZoom(nextLevel);
      setPan(nextLevel <= 1 ? { x: 0, y: 0 } : clampPanForView(
        tracker.pinchBase.panX + (midX - tracker.pinchBase.midX),
        tracker.pinchBase.panY + (midY - tracker.pinchBase.midY),
        nextLevel,
      ));
      return;
    }
    if (tracker.panBase && event.touches.length === 1 && zoomRef.current > 1) {
      const touch = event.touches[0];
      setPan(clampPanForView(
        tracker.panBase.panX + (touch.clientX - tracker.panBase.x),
        tracker.panBase.panY + (touch.clientY - tracker.panBase.y),
        zoomRef.current,
      ));
    }
  };

  const handleTouchEnd = (event: ReactTouchEvent<HTMLDivElement>) => {
    const tracker = touchRef.current;
    if (tracker.ignore) {
      if (event.touches.length === 0) touchRef.current = emptyTouch();
      return;
    }
    if (tracker.multi || event.touches.length > 0) {
      if (event.touches.length === 0) {
        touchRef.current = emptyTouch();
      } else if (event.touches.length === 1 && tracker.pinchBase) {
        const touch = event.touches[0];
        touchRef.current = {
          ...tracker,
          multi: true,
          pinchBase: null,
          panBase: zoomRef.current > 1
            ? { x: touch.clientX, y: touch.clientY, panX: panRef.current.x, panY: panRef.current.y }
            : null,
        };
      }
      return;
    }
    touchRef.current = emptyTouch();
    const touch = event.changedTouches[0];
    if (!touch) return;
    const delta = swipeDelta(tracker.startX, tracker.startY, touch.clientX, touch.clientY);
    if (delta !== 0) {
      if (!continuous) step(delta);
      return;
    }
    const dx = Math.abs(touch.clientX - tracker.startX);
    const dy = Math.abs(touch.clientY - tracker.startY);
    if (dx < 10 && dy < 10) toggleControls();
  };

  const favorited = favorites.has(current.itemId);
  const favoriteBusy = favoritePending.has(current.itemId);
  const favoriteDisabled = favoritesStatus !== "ready" || favoriteBusy;
  const loaded = imageStatus.itemId === current.itemId && imageStatus.state === "loaded";
  const failed = imageStatus.itemId === current.itemId && imageStatus.state === "error";
  const zoomLabel = `${Math.round(zoom * 100)}%`;
  const windowItems = items.slice(currentWindowStart, currentWindowEnd);

  return (
    <V2Dialog open={open} onClose={handleClose} className="v2-viewer" ariaLabel={`图片查看器：${workTitle}`}>
      <div className={`v2-viewer__inner${controlsHidden ? " is-controls-hidden" : ""}`} data-controls-hidden={controlsHidden ? "true" : "false"}>
        {controlsHidden && (
          <button
            type="button"
            id="viewer-show-controls"
            className="v2-viewer__restore"
            onClick={() => setControlsHidden(false)}
            aria-label="显示查看控件"
            title="显示控件（H）"
          >
            <Eye size={16} aria-hidden="true" />
          </button>
        )}
        <header className="v2-viewer__top">
          <button type="button" id="image-close" className="v2-viewer__back" onClick={handleClose} aria-label="返回作品详情">
            <ArrowLeft size={16} aria-hidden="true" /> 返回
          </button>
          <div className="v2-viewer__title">
            <span className="v2-viewer__chip">图片欣赏</span>
            <b>{workTitle}</b>
            <span className="v2-viewer__sep">·</span>
            <span>{current.fileName}</span>
          </div>
          <div className="v2-viewer__actions">
            <span className="v2-viewer__counter" id="image-counter">{imageCounter(safeIndex, items.length)}</span>
            <button
              type="button"
              id="viewer-favorite"
              className={`v2-viewer__fav${favorited ? " is-fav" : ""}`}
              aria-pressed={favorited}
              aria-label={favorited ? "取消收藏当前图片" : "收藏当前图片"}
              title={
                favoritesStatus === "loading"
                  ? "正在读取收藏状态"
                  : favoritesStatus === "error"
                    ? "收藏状态读取失败"
                    : favorited
                      ? "取消收藏当前图片"
                      : "收藏当前图片"
              }
              disabled={favoriteDisabled}
              onClick={() => onToggleFavorite(current)}
            >
              <Heart size={16} fill={favorited ? "currentColor" : "none"} aria-hidden="true" />
              <span>{favorited ? "已收藏" : "收藏"}</span>
            </button>
          </div>
        </header>

        <div className="v2-viewer__tools" id="viewer-tools" role="toolbar" aria-label="看图工具">
          <div className="v2-viewer__zoom-group" role="group" aria-label="缩放">
            <button
              type="button"
              id="viewer-zoom-out"
              className="v2-viewer__tool v2-viewer__tool--icon"
              onClick={() => applyZoomStep(-1)}
              disabled={continuous || zoom <= 1}
              aria-label="缩小图片"
              title="缩小（-）"
            >
              <ZoomOut size={15} aria-hidden="true" />
            </button>
            <button
              type="button"
              id="viewer-zoom-level"
              className="v2-viewer__tool v2-viewer__tool--level"
              onClick={resetZoom}
              disabled={continuous || zoom <= 1}
              aria-label={`当前缩放 ${zoomLabel}，点击还原`}
              title="还原缩放（0）"
            >
              {zoomLabel}
            </button>
            <button
              type="button"
              id="viewer-zoom-in"
              className="v2-viewer__tool v2-viewer__tool--icon"
              onClick={() => applyZoomStep(1)}
              disabled={continuous || zoom >= IMAGE_MAX_ZOOM}
              aria-label="放大图片"
              title="放大（+）"
            >
              <ZoomIn size={15} aria-hidden="true" />
            </button>
          </div>
          <button
            type="button"
            id="viewer-toggle-continuous"
            className={`v2-viewer__tool${continuous ? " is-active" : ""}`}
            aria-pressed={continuous}
            onClick={toggleContinuous}
            title={continuous ? "切回单张查看（C）" : "连续查看（C）"}
          >
            <GalleryVerticalEnd size={15} aria-hidden="true" />
            <span>{continuous ? "单张看" : "连续看"}</span>
          </button>
          <button
            type="button"
            id="viewer-autoplay"
            className={`v2-viewer__tool${playing ? " is-active" : ""}`}
            aria-pressed={playing}
            onClick={toggleAutoplay}
            title={playing ? "停止自动播放（空格）" : "自动播放（空格）"}
          >
            {playing ? <Pause size={15} aria-hidden="true" /> : <Play size={15} aria-hidden="true" />}
            <span>{playing ? "停止播放" : "自动播放"}</span>
          </button>
          <button
            type="button"
            id="viewer-toggle-controls"
            className="v2-viewer__tool"
            onClick={() => setControlsHidden(true)}
            title="隐藏控件（H）"
          >
            <EyeOff size={15} aria-hidden="true" />
            <span>隐藏控件</span>
          </button>
          <span className="v2-viewer__autoplay-status" id="viewer-autoplay-status" role="status" aria-live="polite">
            {playing ? "自动播放中" : autoplayNotice}
          </span>
        </div>

        {favoriteError && (
          <div className="v2-viewer__notice" id="viewer-favorite-error" role="status">
            <span>{favoriteError}</span>
            <button type="button" id="viewer-favorite-retry" onClick={onRetryFavorites}>重试</button>
          </div>
        )}
        {sequenceStatus === "error" && (
          <div className="v2-viewer__notice" id="viewer-sequence-error" role="status">
            <span>{sequenceError ?? "图片列表读取失败"} · 当前仅显示已选图片</span>
            <button type="button" id="viewer-sequence-retry" onClick={() => setSequenceRevision((value) => value + 1)}>重试</button>
          </div>
        )}

        <div
          ref={stageRef}
          className={`v2-viewer__stage${zoom > 1 && !continuous ? " is-zoomed" : ""}${panning ? " is-panning" : ""}`}
          id="image-stage"
          tabIndex={0}
          data-autofocus
          data-item-id={current.itemId}
          data-current-index={safeIndex}
          data-total={items.length}
          data-preload-ids={preloadIds.join(",")}
          data-mode={continuous ? "continuous" : "single"}
          data-zoom={zoom}
          data-playing={playing ? "true" : "false"}
          data-controls-hidden={controlsHidden ? "true" : "false"}
          aria-label={continuous
            ? "连续看图，上下滚动浏览，使用左右方向键切换当前图片，H 隐藏控件，空格自动播放"
            : "大图查看，使用左右方向键、Home、End 或左右滑动切换，双击或加减号缩放，H 隐藏控件"}
          onDoubleClick={handleDoubleClick}
          onPointerDown={handlePointerDown}
          onPointerMove={handlePointerMove}
          onPointerUp={handlePointerEnd}
          onPointerCancel={handlePointerEnd}
          onTouchStart={handleTouchStart}
          onTouchMove={handleTouchMove}
          onTouchEnd={handleTouchEnd}
          onTouchCancel={() => { touchRef.current = emptyTouch(); }}
        >
          {!continuous && (
            <>
              <button
                type="button"
                id="image-prev"
                className="v2-viewer__nav v2-viewer__nav--prev"
                disabled={safeIndex <= 0}
                onClick={() => step(-1)}
                aria-label="上一张"
              >
                <ChevronLeft size={28} aria-hidden="true" />
              </button>

              <div className="v2-viewer__art">
                {failed ? (
                  <div className="v2-viewer__fallback" id="viewer-image-error" role="alert">
                    <ImageOff size={36} aria-hidden="true" />
                    <b>图片暂时无法显示</b>
                    <p>{current.fileName} · 文件可能缺失、损坏或超出读取限制</p>
                    <button
                      type="button"
                      id="viewer-image-retry"
                      className="v2-viewer__retry"
                      onClick={() => {
                        setImageStatus({ itemId: current.itemId, state: "loading" });
                        setReloadNonce((value) => value + 1);
                      }}
                    >
                      重新加载
                    </button>
                  </div>
                ) : (
                  <>
                    <img
                      key={`${current.itemId}:${reloadNonce}`}
                      id="viewer-image"
                      fetchPriority="high"
                      ref={cancelOnDetach}
                      className={`v2-viewer__image${loaded ? " is-loaded" : ""}${zoom > 1 ? " is-zoomed" : ""}`}
                      data-image-item={current.itemId}
                      src={client.v2.imageOriginalUrl(workId, current.itemId)}
                      alt={current.fileName}
                      draggable={false}
                      decoding="async"
                      style={zoom > 1 ? { transform: `translate(${pan.x}px, ${pan.y}px) scale(${zoom})` } : undefined}
                      onLoad={() => {
                        if (currentIdRef.current === current.itemId) {
                          setImageStatus({ itemId: current.itemId, state: "loaded" });
                        }
                      }}
                      onError={() => {
                        if (currentIdRef.current === current.itemId) {
                          setImageStatus({ itemId: current.itemId, state: "error" });
                        }
                      }}
                    />
                    {!loaded && (
                      <div className="v2-viewer__loading" id="viewer-image-loading" role="status">
                        <LoaderCircle size={24} className="v2-spin" aria-hidden="true" />
                        <span>正在加载图片…</span>
                      </div>
                    )}
                  </>
                )}
              </div>

              <button
                type="button"
                id="image-next"
                className="v2-viewer__nav v2-viewer__nav--next"
                disabled={safeIndex >= items.length - 1}
                onClick={() => step(1)}
                aria-label="下一张"
              >
                <ChevronRight size={28} aria-hidden="true" />
              </button>
            </>
          )}

          {continuous && (
            <div
              ref={continuousRef}
              className="v2-viewer__continuous"
              id="image-continuous"
              role="list"
              aria-label="连续看图列表"
              onScroll={handleContinuousScroll}
            >
              <div ref={continuousContentRef} className="v2-viewer__continuous-inner">
                {windowItems.map((item, offset) => {
                  const itemIndex = currentWindowStart + offset;
                  const isActive = itemIndex === safeIndex;
                  const pageFailed = failedPages.has(item.itemId);
                  const nonce = pageReloads[item.itemId] ?? 0;
                  return (
                    <figure
                      key={item.itemId}
                      id={`viewer-cpage-${itemIndex}`}
                      className={`v2-viewer__cpage${isActive ? " is-active" : ""}${pageFailed ? " is-failed" : ""}`}
                      role="listitem"
                      data-cpage-index={itemIndex}
                      data-item-id={item.itemId}
                      data-active={isActive ? "true" : "false"}
                      aria-label={`第 ${itemIndex + 1} 张：${item.fileName}`}
                      aria-current={isActive ? "true" : undefined}
                    >
                      {pageFailed ? (
                        <div className="v2-viewer__cpage-error" role="alert">
                          <ImageOff size={26} aria-hidden="true" />
                          <span>第 {itemIndex + 1} 张暂时无法显示 · {item.fileName}</span>
                          <button
                            type="button"
                            id={`viewer-cpage-retry-${itemIndex}`}
                            className="v2-viewer__retry"
                            onClick={() => retryPage(item.itemId)}
                          >
                            重新加载
                          </button>
                        </div>
                      ) : (
                        <img
                          key={`${item.itemId}:${nonce}`}
                          ref={cancelOnDetach}
                          fetchPriority={isActive ? "high" : "low"}
                          id={`viewer-cimage-${itemIndex}`}
                          className="v2-viewer__cimage"
                          data-image-item={item.itemId}
                          src={client.v2.imageOriginalUrl(workId, item.itemId)}
                          alt={item.fileName}
                          loading={Math.abs(itemIndex - safeIndex) <= 2 ? "eager" : "lazy"}
                          draggable={false}
                          decoding="async"
                          onError={() => {
                            setFailedPages((previous) => {
                              if (previous.has(item.itemId)) return previous;
                              const next = new Set(previous);
                              next.add(item.itemId);
                              return next;
                            });
                          }}
                        />
                      )}
                      <figcaption className="v2-viewer__cpage-cap">
                        <span>{String(itemIndex + 1).padStart(2, "0")}</span>
                        <span>{item.fileName}</span>
                      </figcaption>
                    </figure>
                  );
                })}
              </div>
            </div>
          )}

          <div className="v2-viewer__caption">
            <div className="v2-viewer__caption-main">
              <span className="v2-viewer__no">{String(safeIndex + 1).padStart(2, "0")}</span>
              <div>
                <b>{current.fileName}</b>
                <p>
                  第 {safeIndex + 1} / {items.length} 张 · {formatBytes(current.sizeBytes)} · 顺序 #{current.order}
                  {continuous ? " · 连续看" : zoom > 1 ? ` · 缩放 ${zoomLabel}` : ""}
                </p>
              </div>
            </div>
            <div className="v2-viewer__hint">
              <Keyboard size={13} aria-hidden="true" />
              ← → 翻页 · Home / End · H 隐藏控件{isMobile ? " · 左右滑动 · 轻点隐藏控件" : ""} · Esc 返回
            </div>
          </div>
        </div>

        <div className="v2-viewer__thumbs" ref={thumbStripRef} aria-label="图片缩略图">
          {items.map((item, itemIndex) => {
            const active = itemIndex === safeIndex;
            const thumbFailed = failedThumbs.has(item.itemId);
            return (
              <button
                key={item.itemId}
                type="button"
                id={`viewer-thumb-${itemIndex}`}
                className={`v2-viewer__thumb${active ? " is-active" : ""}${thumbFailed ? " is-failed" : ""}`}
                aria-label={`第 ${itemIndex + 1} 张：${item.fileName}`}
                aria-current={active ? "true" : undefined}
                data-index={itemIndex}
                data-item-id={item.itemId}
                onClick={() => goTo(itemIndex)}
              >
                <ViewportImage
                  thumbnail
                  src={client.v2.imageThumbnailUrl(workId, item.itemId)}
                  alt=""
                  decoding="async"
                  draggable={false}
                  onError={(event) => {
                    event.currentTarget.style.visibility = "hidden";
                    setFailedThumbs((prev) => {
                      if (prev.has(item.itemId)) return prev;
                      const next = new Set(prev);
                      next.add(item.itemId);
                      return next;
                    });
                  }}
                />
                {thumbFailed && <span className="v2-viewer__thumb-missing">缺图</span>}
                <span>{String(itemIndex + 1).padStart(2, "0")}</span>
              </button>
            );
          })}
        </div>
      </div>
    </V2Dialog>
  );
}
