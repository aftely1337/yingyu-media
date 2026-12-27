import { useCallback, useEffect, useRef, useState } from "react";
import { client } from "@/client";
import { loadPreviewEnabled } from "./previewSetting";
import { pickInitialEpisode } from "./videoPlayerModel";

export const QUICK_PREVIEW_DELAY_MS = 320;
export const HOVER_PREVIEW_DELAY_MS = QUICK_PREVIEW_DELAY_MS;
const HOVER_PREVIEW_POLL_MS = 350;
const HOVER_PREVIEW_POLL_LIMIT = 20;

/** Hover previews only run on desktop pointers; touch simply never triggers them. */
export function canHoverPreview(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  try {
    return window.matchMedia("(hover: hover) and (pointer: fine)").matches;
  } catch {
    return false;
  }
}

/** Public preview policy shared by every V2 hover/quick preview surface. */
export function usePreviewPolicy(active = true): boolean {
  const [enabled, setEnabled] = useState(false);
  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    void loadPreviewEnabled().then((value) => {
      if (!cancelled) setEnabled(value);
    });
    return () => {
      cancelled = true;
    };
  }, [active]);
  return enabled;
}

/**
 * Plays the bounded low-resolution silent hover clip. It never falls back to
 * the original stream, records no history/progress, pauses when the document
 * is hidden and releases its media source on unmount or id change.
 */
export function HoverPreviewVideo({
  workId,
  itemId,
  className = "v2-vhome-preview",
}: {
  workId: string;
  itemId: string;
  className?: string;
}) {
  const [src, setSrc] = useState("");
  const ref = useRef<HTMLVideoElement>(null);

  useEffect(() => {
    let cancelled = false;
    let timer: number | null = null;
    setSrc("");
    const load = async (attempt: number) => {
      if (cancelled) return;
      try {
        if (typeof client.v2.videoHover !== "function") return;
        const hover = await client.v2.videoHover(workId, itemId);
        if (cancelled) return;
        if (hover?.status === "ready" && hover.url) {
          setSrc(hover.url);
          return;
        }
        if (hover?.status === "processing" && attempt < HOVER_PREVIEW_POLL_LIMIT) {
          timer = window.setTimeout(() => {
            timer = null;
            void load(attempt + 1);
          }, HOVER_PREVIEW_POLL_MS);
        }
      } catch {
        /* Hover previews are optional; stay on the cover image. */
      }
    };
    void load(0);
    return () => {
      cancelled = true;
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [workId, itemId]);

  useEffect(() => {
    const video = ref.current;
    if (!video || !src) return;
    video.muted = true;
    const started = video.play?.();
    if (started && typeof started.catch === "function") started.catch(() => {});
    return () => {
      try {
        video.pause();
        video.removeAttribute("src");
        video.load?.();
      } catch { /* ignore */ }
    };
  }, [src]);

  useEffect(() => {
    if (!src || typeof document === "undefined") return;
    const onVisibility = () => {
      const video = ref.current;
      if (!video) return;
      if (document.hidden) {
        try { video.pause(); } catch { /* ignore */ }
        return;
      }
      try {
        video.muted = true;
        const started = video.play?.();
        if (started && typeof started.catch === "function") started.catch(() => {});
      } catch { /* ignore */ }
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [src]);

  if (!src) return null;
  return (
    <video
      ref={ref}
      className={className}
      data-preview="active"
      src={src}
      muted
      loop
      playsInline
      preload="metadata"
      aria-hidden="true"
      tabIndex={-1}
    />
  );
}

/** Per-card pointer hover state with delay and cleanup on leave/blur/hide. */
export function useHoverPreview(enabled: boolean, delayMs = QUICK_PREVIEW_DELAY_MS) {
  const [previewing, setPreviewing] = useState(false);
  const timerRef = useRef<number | null>(null);

  const clear = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const stop = useCallback(() => {
    clear();
    setPreviewing(false);
  }, [clear]);

  const start = useCallback(() => {
    if (!enabled || !canHoverPreview()) return;
    clear();
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      setPreviewing(true);
    }, delayMs);
  }, [clear, delayMs, enabled]);

  useEffect(() => {
    if (!enabled) stop();
  }, [enabled, stop]);

  useEffect(() => {
    const onVisibility = () => {
      if (document.hidden) stop();
    };
    window.addEventListener("blur", stop);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      clear();
      window.removeEventListener("blur", stop);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [clear, stop]);

  return { previewing, start, stop, onMouseEnter: start, onMouseLeave: stop };
}

/**
 * Quick-preview video for one work: resolves the same initial episode the
 * player would open, then requests the bounded hover clip for that item. Used
 * by the library quick-preview inspector (desktop) and quick sheet (mobile),
 * so touch users get the preview without hovering.
 */
export function WorkQuickPreview({
  workId,
  hasVideo,
  active = true,
  className = "v2-inspector-preview",
}: {
  workId: string;
  hasVideo: boolean;
  active?: boolean;
  className?: string;
}) {
  const previewEnabled = usePreviewPolicy(active && hasVideo);
  const [resolved, setResolved] = useState<{ workId: string; itemId: string } | null>(null);

  useEffect(() => {
    if (!active || !hasVideo || !previewEnabled || !workId) {
      setResolved(null);
      return;
    }
    let cancelled = false;
    setResolved(null);
    const timer = window.setTimeout(() => {
      if (typeof client.v2.videoWork !== "function") return;
      client.v2.videoWork(workId)
        .then((result) => {
          if (cancelled) return;
          const episode = pickInitialEpisode(result.episodes ?? []);
          setResolved(episode ? { workId, itemId: episode.itemId } : null);
        })
        .catch(() => {
          if (!cancelled) setResolved(null);
        });
    }, QUICK_PREVIEW_DELAY_MS);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [active, hasVideo, previewEnabled, workId]);

  if (!resolved || resolved.workId !== workId) return null;
  return <HoverPreviewVideo workId={workId} itemId={resolved.itemId} className={className} />;
}
