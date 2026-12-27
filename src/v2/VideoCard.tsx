import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { Link } from "react-router";
import { Bookmark, BookmarkCheck, Check, Ellipsis, File, Folder, ListCheck, ListPlus, Play, ThumbsUp, VideoOff, X } from "lucide-react";
import type { V2VideoListItem } from "@91/client";
import { client } from "@/client";
import { ViewportImage, whenMediaIdle } from "./ViewportImage";
import { categoryLabel, formatBytes } from "./format";
import { formatPlaybackTime } from "./videoPlayerModel";
import { videoLink } from "./VideoPanels";
import { HoverPreviewVideo } from "./quickPreview";

export type VideoDurationInfo = {
  durationMs: number;
  durationState: string;
};

export type VideoMetaInfo = VideoDurationInfo & {
  quality: string;
};

export function effectiveMeta(
  item: V2VideoListItem,
  metaMap: Record<string, VideoMetaInfo>,
): VideoMetaInfo {
  const fetched = metaMap[item.itemId];
  if (fetched) return fetched;
  return {
    durationMs: item.durationMs,
    durationState: item.durationState,
    quality: item.quality ?? "unknown",
  };
}

export function durationLabel(duration: VideoDurationInfo): string {
  if (duration.durationState === "ready" && duration.durationMs > 0) {
    return formatPlaybackTime(duration.durationMs / 1000);
  }
  if (duration.durationState === "unavailable") return "时长未知";
  return "时长读取中…";
}

export function qualityLabel(quality: string | undefined): string {
  switch (quality) {
    case "sd": return "低于 720p";
    case "hd": return "720p";
    case "fullhd": return "1080p";
    case "uhd": return "4K+";
    default: return "清晰度未知";
  }
}

function progressPercent(item: V2VideoListItem): number {
  const progress = item.progress;
  if (!progress.saved) return 0;
  if (progress.finished) return 100;
  if (progress.percent > 0) return Math.max(0, Math.min(100, progress.percent));
  if (progress.durationMs > 0 && progress.positionMs > 0) {
    return Math.max(0, Math.min(100, Math.round((progress.positionMs / progress.durationMs) * 100)));
  }
  return 0;
}

/**
 * Durations and quality are probed on demand with a small worker pool; cards
 * update in place as metadata arrives, and failures stay honest ("时长未知",
 * "清晰度未知"). Items that already have ready metadata are never re-probed.
 */
export function useVideoMetaProbe(items: V2VideoListItem[] | undefined): Record<string, VideoMetaInfo> {
  const [metaMap, setMetaMap] = useState<Record<string, VideoMetaInfo>>({});
  const completedRef = useRef<Set<string>>(new Set());

  useEffect(() => {
    if (!items) return;
    const pending = items.filter(
      (item) => item.durationState === "pending" && !completedRef.current.has(item.itemId),
    );
    if (pending.length === 0) return;
    const controller = new AbortController();
    const queue = new Set<V2VideoListItem>();
    const started = new Set<string>();
    let active = 0;
    const worker = async () => {
      active++;
      while (!controller.signal.aborted && queue.size) {
        const item = queue.values().next().value!;
        queue.delete(item);
        started.add(item.itemId);
        try {
          const meta = await client.v2.videoMeta(item.workId, item.itemId, controller.signal);
          if (controller.signal.aborted) return;
          setMetaMap((previous) => ({
            ...previous,
            [item.itemId]: {
              durationMs: meta.durationMs,
              durationState: meta.durationState,
              quality: meta.quality ?? "unknown",
            },
          }));
        } catch {
          if (controller.signal.aborted) return;
          setMetaMap((previous) => ({
            ...previous,
            [item.itemId]: { durationMs: 0, durationState: "unavailable", quality: "unknown" },
          }));
        }
        completedRef.current.add(item.itemId);
      }
      active--;
    };
    const drain = () => {
      while (!controller.signal.aborted && active < 4 && queue.size) void worker();
    };
    if (typeof IntersectionObserver === "undefined") {
      pending.forEach((item) => queue.add(item));
      drain();
      return () => controller.abort();
    }
    const byCard = new Map<Element, V2VideoListItem>();
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        const item = byCard.get(entry.target);
        if (!item || started.has(item.itemId)) continue;
        if (entry.isIntersecting) queue.add(item);
        else queue.delete(item);
      }
      drain();
    });
    for (const item of pending) {
      const card = document.getElementById(`video-card-${item.itemId}`);
      if (!card) continue;
      byCard.set(card, item);
      observer.observe(card);
    }
    return () => {
      observer.disconnect();
      controller.abort();
    };
  }, [items]);

  return metaMap;
}

// An img error alone cannot distinguish an interrupted transfer from a 401.
// Retry only when this same-origin request has a matching timing entry.
function transientCoverFailure(image: HTMLImageElement) {
  if (!image.src || new URL(image.src).origin !== window.location.origin) return false;
  const entries = performance.getEntriesByName?.(image.src, "resource") ?? [];
  const entry = entries[entries.length - 1] as PerformanceResourceTiming | undefined;
  if (!entry || entry.initiatorType !== "img" || !image.dataset.requestStart) return false;
  if (entry.startTime < Number(image.dataset.requestStart)) return false;
  return [0, 408, 500, 502, 503, 504].includes(entry.responseStatus);
}

export function VideoCard({
  item,
  query,
  index,
  meta,
  coverFailed,
  previewEnabled,
  previewing,
  queued = false,
  watchLater = false,
  onCoverError,
  onOpen,
  onPreviewStart,
  onPreviewEnd,
  onToggleQueue,
  onToggleWatchLater,
  onDismiss,
}: {
  item: V2VideoListItem;
  query?: string;
  index: number;
  meta: VideoMetaInfo;
  coverFailed: boolean;
  previewEnabled: boolean;
  previewing: boolean;
  queued?: boolean;
  watchLater?: boolean;
  onCoverError: (itemId: string) => void;
  onOpen?: (item: V2VideoListItem) => void;
  onPreviewStart?: (item: V2VideoListItem) => void;
  onPreviewEnd?: () => void;
  onToggleQueue?: (item: V2VideoListItem) => void;
  onToggleWatchLater?: (item: V2VideoListItem) => void;
  onDismiss?: (item: V2VideoListItem) => void;
}) {
  const progress = item.progress;
  const resumable = Boolean(progress.saved && !progress.finished && progress.positionMs > 0);
  const finished = Boolean(progress.saved && progress.finished);
  const percent = progressPercent(item);
  const episodePrefix = item.episodeCount > 1 ? `第 ${item.episodeIndex} 集 · ` : "";
  const matchedFolder = query && item.folder?.toLowerCase().includes(query.toLowerCase()) ? item.folder : "";
  const folderSuffix = item.folder ? `（${item.folder}）` : "";
  const actionLabel = resumable ? "继续播放" : finished ? "重新播放" : "播放";
  const progressText = resumable
    ? `继续播放 · ${formatPlaybackTime(progress.positionMs / 1000)}${
        progress.durationMs > 0 ? ` / ${formatPlaybackTime(progress.durationMs / 1000)}` : ""
      }`
    : finished
      ? "已看完 · 重新播放"
      : "";
  const coverUrl = client.v2.videoCoverUrl(item.workId, item.itemId) + "?revalidate=1";
  const ariaLabel = `${actionLabel}：${item.workTitle}${folderSuffix} · ${item.fileName}`;
  const duration = durationLabel(meta);
  const size = formatBytes(item.sizeBytes);
  const durationDescription = meta.durationState === "ready" && meta.durationMs > 0 ? "时长：" + duration : duration;
  const quality = meta.quality || "unknown";
  const menuId = `video-card-menu-${item.itemId}`;

  const [menuOpen, setMenuOpen] = useState(false);
  const [menuPlacement, setMenuPlacement] = useState<"down" | "up">("down");
  const articleRef = useRef<HTMLElement | null>(null);
  const [coverAttempt, setCoverAttempt] = useState<"initial" | "waiting" | "retry">("initial");
  useEffect(() => {
    const card = articleRef.current;
    if (coverAttempt !== "waiting" || !card) return;
    let left = false;
    let cancel: (() => void) | undefined;
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) {
          left = true;
          cancel?.();
        } else if (left) {
          left = false;
          cancel = whenMediaIdle(() => setCoverAttempt("retry"));
        }
      }
    });
    observer.observe(card);
    return () => {
      observer.disconnect();
      cancel?.();
    };
  }, [coverAttempt]);

  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const pendingFocusRef = useRef<"first" | "last" | null>(null);

  const focusTrigger = () => {
    triggerRef.current?.focus({ preventScroll: true });
  };

  const closeMenu = (restoreFocus = true) => {
    setMenuOpen(false);
    pendingFocusRef.current = null;
    if (restoreFocus) focusTrigger();
  };

  const menuItems = () => {
    const menu = menuRef.current;
    if (!menu) return [] as HTMLElement[];
    return Array.from(menu.querySelectorAll<HTMLElement>('[role="menuitem"]:not([disabled])'));
  };

  useEffect(() => {
    if (!menuOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target;
      if (!(target instanceof Node)) return;
      if (triggerRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      setMenuOpen(false);
      pendingFocusRef.current = null;
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        closeMenu(true);
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [menuOpen]);

  useLayoutEffect(() => {
    if (!menuOpen) return;
    const rect = triggerRef.current?.getBoundingClientRect();
    if (!rect) return;
    const needed = 184;
    const below = window.innerHeight - rect.bottom;
    const above = rect.top;
    setMenuPlacement(below < needed && above > needed ? "up" : "down");
  }, [menuOpen]);

  useLayoutEffect(() => {
    if (!menuOpen) return;
    const pending = pendingFocusRef.current;
    if (!pending) return;
    pendingFocusRef.current = null;
    const items = menuItems();
    const target = pending === "last" ? items[items.length - 1] : items[0];
    target?.focus({ preventScroll: true });
  }, [menuOpen]);

  const handleTriggerKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      onPreviewEnd?.();
      pendingFocusRef.current = event.key === "ArrowUp" ? "last" : "first";
      setMenuOpen(true);
      return;
    }
    if (event.key === "Escape" && menuOpen) {
      event.preventDefault();
      closeMenu(true);
    }
  };

  const handleMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const items = menuItems();
    if (items.length === 0) return;
    const currentIndex = items.indexOf(document.activeElement as HTMLElement);
    if (event.key === "ArrowDown") {
      event.preventDefault();
      items[(currentIndex + 1 + items.length) % items.length]?.focus({ preventScroll: true });
      return;
    }
    if (event.key === "ArrowUp") {
      event.preventDefault();
      items[(currentIndex - 1 + items.length) % items.length]?.focus({ preventScroll: true });
      return;
    }
    if (event.key === "Home") {
      event.preventDefault();
      items[0]?.focus({ preventScroll: true });
      return;
    }
    if (event.key === "End") {
      event.preventDefault();
      items[items.length - 1]?.focus({ preventScroll: true });
      return;
    }
    if (event.key === "Tab") {
      closeMenu(true);
    }
  };

  const selectMenuAction = (action?: () => void) => {
    closeMenu(true);
    action?.();
  };

  return (
    <article
      ref={articleRef}
      className="v2-vhome-card-wrap"
      data-menu-open={menuOpen ? "true" : undefined}
      onMouseEnter={onPreviewStart ? (event) => {
        if (menuOpen) return;
        const target = event.target as Element | null;
        if (target?.closest?.(".v2-vhome-more-wrap")) return;
        onPreviewStart(item);
      } : undefined}
      onMouseLeave={onPreviewEnd}
      onBlur={(event) => {
        if (!menuOpen) return;
        const next = event.relatedTarget as Node | null;
        if (next && articleRef.current?.contains(next)) return;
        setMenuOpen(false);
        pendingFocusRef.current = null;
      }}
    >
      <Link
        to={videoLink(item.workId, item.itemId)}
        id={`video-card-${item.itemId}`}
        className="v2-vhome-card"
        state={{ v2Return: true, v2PlayerFromList: true }}
        onClick={() => onOpen?.(item)}
        aria-label={ariaLabel}
        aria-description={durationDescription + "，" + (progressText || "文件大小：" + size)}
        data-item-id={item.itemId}
        data-work-id={item.workId}
        data-duration-state={meta.durationState}
        data-quality={quality}
      />
      <div className="v2-vhome-card-surface">
        <div className="v2-vhome-cover" data-previewing={previewing ? "true" : undefined}>
          {!coverFailed && coverAttempt !== "waiting" ? (
            <ViewportImage
              src={coverUrl}
              alt=""
              data-retry={coverAttempt === "retry" || undefined}
              fetchPriority={index < 4 ? "high" : "auto"}
              decoding="async"
              onError={(event) => {
                if (coverAttempt === "initial" && typeof IntersectionObserver !== "undefined" && transientCoverFailure(event.currentTarget)) {
                  setCoverAttempt("waiting");
                } else {
                  onCoverError(item.itemId);
                }
              }}
            />
          ) : (
            <div className="v2-vhome-cover__fallback" data-cover-state="error" role="img" aria-label="暂无封面">
              <VideoOff size={24} aria-hidden="true" />
              <span>暂无封面</span>
            </div>
          )}
          {previewEnabled && previewing && !menuOpen && (
            <HoverPreviewVideo workId={item.workId} itemId={item.itemId} />
          )}
          <span className="v2-vhome-cover__shade" aria-hidden="true" />
          {item.episodeCount > 1 && (
            <span className="v2-vhome-ep" aria-hidden="true">
              第 {item.episodeIndex} 集{item.episodeCount > 2 ? ` / ${item.episodeCount}` : ""}
            </span>
          )}
          <span className="v2-vhome-duration" data-duration-state={meta.durationState}>
            {duration}
          </span>
          <span
            className="v2-vhome-quality"
            data-quality={quality}
            data-quality-state={quality === "unknown" ? "unknown" : "ready"}
            title={`清晰度：${qualityLabel(quality)}`}
          >
            {qualityLabel(quality)}
          </span>
          <span className="v2-vhome-play" aria-hidden="true">
            <Play size={20} fill="currentColor" />
          </span>
          {progress.saved && (
            <span className="v2-vhome-progress" aria-hidden="true">
              <span style={{ width: `${percent}%` }} />
            </span>
          )}
        </div>
        <div className="v2-vhome-body">
          <div className="v2-vhome-title-row">
            <h2 className="v2-vhome-card-title" title={`${item.workTitle} · ${item.fileName}`}>
              {item.workTitle}
            </h2>
            <div className="v2-vhome-more-wrap">
              <button
                ref={triggerRef}
                type="button"
                id={`video-card-more-${item.itemId}`}
                className="v2-vhome-more-btn"
                aria-haspopup="menu"
                aria-expanded={menuOpen}
                aria-controls={menuId}
                aria-label={`更多操作：${item.workTitle}`}
                title="更多操作"
                data-feedback-menu-trigger="true"
                onClick={() => {
                  onPreviewEnd?.();
                  if (menuOpen) {
                    pendingFocusRef.current = null;
                    setMenuOpen(false);
                    return;
                  }
                  pendingFocusRef.current = "first";
                  setMenuOpen(true);
                }}
                onKeyDown={handleTriggerKeyDown}
              >
                <Ellipsis size={18} aria-hidden="true" />
              </button>
              {menuOpen && (
                <div
                  ref={menuRef}
                  className={`v2-vhome-action-menu${menuPlacement === "up" ? " is-up" : ""}`}
                  id={menuId}
                  role="menu"
                  aria-label={`更多操作：${item.workTitle}`}
                  data-feedback-menu="true"
                  onKeyDown={handleMenuKeyDown}
                >
                  <button
                    type="button"
                    role="menuitem"
                    id={`video-card-watch-later-${item.itemId}`}
                    className={`v2-vhome-action-menu__item${watchLater ? " is-on" : ""}`}
                    aria-label={watchLater ? `移出稍后观看：${item.workTitle}` : `稍后观看：${item.workTitle}`}
                    data-active={watchLater ? "true" : "false"}
                    title={watchLater ? "移出稍后观看（仅本设备，按账号隔离）" : "稍后观看（仅本设备，按账号隔离）"}
                    onClick={(event) => {
                      event.preventDefault();
                      event.stopPropagation();
                      selectMenuAction(() => onToggleWatchLater?.(item));
                    }}
                  >
                    {watchLater
                      ? <BookmarkCheck size={15} aria-hidden="true" />
                      : <Bookmark size={15} aria-hidden="true" />}
                    <span>{watchLater ? "移出稍后观看" : "稍后观看"}</span>
                    {watchLater && <Check size={14} className="v2-vhome-action-menu__check" aria-hidden="true" />}
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    id={`video-card-queue-${item.itemId}`}
                    className={`v2-vhome-action-menu__item${queued ? " is-on" : ""}`}
                    aria-label={queued ? `移出播放队列：${item.workTitle}` : `加入播放队列：${item.workTitle}`}
                    data-active={queued ? "true" : "false"}
                    title={queued ? "移出播放队列（仅本设备，按账号隔离）" : "加入播放队列（仅本设备，按账号隔离）"}
                    onClick={(event) => {
                      event.preventDefault();
                      event.stopPropagation();
                      selectMenuAction(() => onToggleQueue?.(item));
                    }}
                  >
                    {queued
                      ? <ListCheck size={15} aria-hidden="true" />
                      : <ListPlus size={15} aria-hidden="true" />}
                    <span>{queued ? "移出播放队列" : "加入播放队列"}</span>
                    {queued && <Check size={14} className="v2-vhome-action-menu__check" aria-hidden="true" />}
                  </button>
                  {onDismiss && (
                    <>
                      <div className="v2-vhome-action-menu__sep" role="separator" />
                      <button
                        type="button"
                        role="menuitem"
                        id={`video-card-dismiss-${item.itemId}`}
                        className="v2-vhome-action-menu__item v2-vhome-action-menu__item--dismiss"
                        data-feedback-dismiss="true"
                        data-work-id={item.workId}
                        aria-label={`不感兴趣：${item.workTitle}（仅此浏览器）`}
                        title="不感兴趣（仅此浏览器）"
                        onClick={(event) => {
                          event.preventDefault();
                          event.stopPropagation();
                          selectMenuAction(() => onDismiss(item));
                        }}
                      >
                        <X size={15} aria-hidden="true" />
                        <span>不感兴趣</span>
                        <small className="v2-vhome-action-menu__hint">仅此浏览器</small>
                      </button>
                    </>
                  )}
                </div>
              )}
            </div>
          </div>
          <p className="v2-vhome-file" title={item.fileName}>
            {matchedFolder && item.fileName === item.workTitle ? matchedFolder : (
              <>{episodePrefix}{matchedFolder && `${matchedFolder} · `}{item.fileName}</>
            )}
          </p>
          <div className="v2-vhome-meta">
            {item.folder && (
              <span className="v2-vhome-chip v2-vhome-chip--folder" title={`目录：${item.folder}`}>
                <Folder size={12} aria-hidden="true" />
                {item.folder}
              </span>
            )}
            {item.episodeCount > 1 && (
              <span className="v2-vhome-chip v2-vhome-chip--ep" title={`第 ${item.episodeIndex} / ${item.episodeCount} 集`}>
                {item.episodeIndex}/{item.episodeCount} 集
              </span>
            )}
            <span className="v2-vhome-chip v2-vhome-chip--cat">{categoryLabel(item.category)}</span>
            {item.reason && <span className="v2-vhome-chip">{item.reason}</span>}
            {(item.likes ?? 0) > 0 || (item.dislikes ?? 0) > 0 ? (
              <span className="v2-vhome-chip v2-vhome-chip--likes" title={`赞 ${item.likes ?? 0} · 踩 ${item.dislikes ?? 0}`}>
                <ThumbsUp size={12} aria-hidden="true" />
                {item.likes ?? 0}
              </span>
            ) : null}
            <span className="v2-vhome-chip v2-vhome-chip--id" title={`条目 ID：${item.itemId}`}>
              ID {item.itemId.slice(-6)}
            </span>
          </div>
          <div className="v2-vhome-foot">
            {progressText ? (
              <span
                className={`v2-vhome-state${finished ? " is-finished" : ""}`}
                data-progress-state={finished ? "finished" : "resume"}
              >
                {progressText}
              </span>
            ) : (
              <span className="v2-vhome-state v2-vhome-state--idle">
                <File size={12} aria-hidden="true" />
                {size}
              </span>
            )}
          </div>
        </div>
      </div>
    </article>
  );
}
