import { hlsManifestPolicy } from "../lib/hlsManifestPolicy";
import type Hls from "hls.js";

export type AdaptiveHlsHandle = {
  destroy(): void;
  seekGenerated?: (seconds: number, fallback: () => void, committed: boolean, onApplied: () => void) => void;
  cancelSeek?: () => void;
};

export type AdaptiveHlsFault = {
  kind: "network" | "media" | "other";
  status: number;
};

export type AttachHlsOptions = {
  onFatal?: (fault: AdaptiveHlsFault) => void;
  onUnsupported?: () => void;
  loadHls?: () => Promise<typeof Hls>;
};

function nativeHlsSupported(video: HTMLVideoElement): boolean {
  try {
    return typeof video.canPlayType === "function" && video.canPlayType("application/vnd.apple.mpegurl") !== "";
  } catch {
    return false;
  }
}

// Chrome/Edge desktop report `maybe` for application/vnd.apple.mpegurl even
// though they cannot actually play HLS natively. Prefer native HLS only on
// browsers without MSE (iOS Safari) or Safari itself; everything else with MSE
// (Chrome, Firefox, Edge, Android Chrome) goes through hls.js.
function prefersNativeHls(video: HTMLVideoElement): boolean {
  if (!nativeHlsSupported(video)) return false;
  const w = typeof window !== "undefined" ? (window as unknown as { MediaSource?: unknown; ManagedMediaSource?: unknown }) : undefined;
  const hasMSE = !!w && (typeof w.MediaSource !== "undefined" || typeof w.ManagedMediaSource !== "undefined");
  if (!hasMSE) return true;
  try {
    const ua = typeof navigator !== "undefined" ? navigator.userAgent || "" : "";
    const isIOS = /iPhone|iPad|iPod/i.test(ua) || (navigator.platform === "MacIntel" && (navigator.maxTouchPoints || 0) > 1);
    const isSafari = /Safari/i.test(ua) && !/Chrome|Chromium|CriOS|Edg|OPR|Android/i.test(ua);
    return isIOS || isSafari;
  } catch {
    return false;
  }
}

function absoluteURL(url: string): string {
  try {
    return new URL(url, window.location.href).href;
  } catch {
    return url;
  }
}

/**
 * Attach an adaptive HLS playlist to a media element. Native HLS is preferred
 * when the browser advertises it (Safari/iOS); everywhere else hls.js drives
 * the fMP4 EVENT playlist through MSE. Fatal errors and unsupported browsers
 * are surfaced to the caller for the conservative fallback chain.
 */
export function attachAdaptiveHls(
  video: HTMLVideoElement,
  url: string,
  options: AttachHlsOptions = {},
): AdaptiveHlsHandle {
  let destroyed = false;
  let instance: Hls | null = null;
  let usingNative = false;

  let pending: AbortController | undefined;
  const cancelSeek = () => {
    pending?.abort();
    pending = undefined;
  };
  const destroy = () => {
    cancelSeek();
    if (destroyed) return;
    destroyed = true;
    if (instance) {
      try {
        instance.destroy();
      } catch { /* ignore */ }
      instance = null;
    }
    if (usingNative) {
      usingNative = false;
      try {
        video.pause();
      } catch { /* ignore */ }
      try {
        video.removeAttribute("src");
        video.load();
      } catch { /* ignore */ }
    }
  };

  const useNative = (): boolean => {
    if (destroyed || !nativeHlsSupported(video)) return false;
    try {
      usingNative = true;
      video.src = url;
      video.load();
      return true;
    } catch {
      usingNative = false;
      return false;
    }
  };

  if (prefersNativeHls(video)) {
    useNative();
    return { destroy };
  }

  const handle: AdaptiveHlsHandle = { destroy, cancelSeek };
  void (async () => {
    try {
      const Ctor = await (options.loadHls?.() ?? import("hls.js/light").then((module) => module.default));
      if (destroyed) return;
      if (!Ctor.isSupported()) {
        if (!useNative()) options.onUnsupported?.();
        return;
      }
      const hls = new Ctor({
        enableWorker: true,
        backBufferLength: 30,
        maxBufferLength: 15,
        maxBufferSize: 8 * 1024 * 1024,
        startPosition: 0,
        manifestLoadPolicy: hlsManifestPolicy,
        fragLoadingMaxRetry: 2,
        lowLatencyMode: false,
      });
      instance = hls;
      // The EVENT playlist on disk often advances several segments before
      // hls.js polls again. Only refresh when this session covers the seek.
      handle.seekGenerated = (seconds, fallback, committed, onApplied) => {
        cancelSeek();
        const controller = new AbortController();
        pending = controller;
        const { signal } = controller;
        const request = new URL(url, window.location.href);
        request.searchParams.set("seekMs", String(Math.round(seconds * 1000)));
        const restart = () => {
          if (signal.aborted) return;
          cancelSeek();
          fallback();
        };
        const seek = () => {
          if (!signal.aborted && Number.isFinite(video.duration) && video.duration > seconds + 0.3) {
            video.currentTime = seconds;
            onApplied();
            cancelSeek();
          }
        };
        let timer = window.setTimeout(restart, 180);
        signal.addEventListener("abort", () => window.clearTimeout(timer), { once: true });
        const started = performance.now();
        void fetch(request, { method: "HEAD", signal, mode: "same-origin" }).then((response) => {
          if (signal.aborted) return;
          const level = hls.loadLevel;
          const levelInfo = hls.levels[level];
          if (!response.ok || !levelInfo || response.headers.get("X-HLS-Seekable") !== "1") {
            // Pointer-up already coalesces the whole drag. Only wait for
            // more input when the range sends individual changes.
            if (committed) return restart();
            window.clearTimeout(timer);
            timer = window.setTimeout(restart, Math.max(0, 80 - (performance.now() - started)));
            return;
          }
          video.addEventListener("durationchange", seek, { signal });
          hls.trigger(Ctor.Events.LEVEL_LOADING, {
            url: absoluteURL(url), level, levelInfo, id: 0, pathwayId: undefined, deliveryDirectives: null,
          });
          seek();
        }).catch(restart);
      };
      hls.on(Ctor.Events.ERROR, (_event, data) => {
        if (destroyed || !data.fatal) return;
        const status = data.response?.code ?? 0;
        const kind = data.type === "mediaError" ? "media" : data.type === "networkError" ? "network" : "other";
        options.onFatal?.({ kind, status });
      });
      hls.loadSource(absoluteURL(url));
      hls.attachMedia(video);
    } catch {
      if (!destroyed && !useNative()) options.onUnsupported?.();
    }
  })();

  return handle;
}
