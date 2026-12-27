import { RelatedMedia } from "./RelatedMedia";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";
import {
  ArrowLeft,
  Bookmark,
  BookmarkCheck,
  ChevronLeft,
  ChevronRight,
  Heart,
  ListPlus,
  ListVideo,
  LoaderCircle,
  Maximize,
  Minimize,
  Pause,
  PictureInPicture2,
  Play,
  Repeat,
  RotateCcw,
  RotateCw,
  Subtitles,
  Timer,
  Trash2,
  VideoOff,
  Volume2,
  VolumeX,
  X,
} from "lucide-react";
import type {
  V2VideoEpisode,
  V2VideoPlaybackManifest,
  V2VideoPlaybackSource,
  V2VideoProgress,
  V2VideoSubtitle,
  V2VideoWork,
} from "@91/client";
import { client } from "@/client";
import { CONSERVATIVE_CAPS, detectPlaybackCapabilities } from "../lib/playerCapabilities";
import { attachAdaptiveHls, type AdaptiveHlsHandle } from "./adaptiveHls";
import { V2Dialog } from "./shared";
import { clearProgressOverride, recordProgressOverride } from "./progressOverrides";
import { notifyUserDataChanged, useUserData } from "./userData";
import { useWatchAccount, useWatchEntryDetails } from "./useWatchStore";
import {
  entryKey,
  getWatchSnapshot,
  inQueue,
  inWatchLater,
  nextQueueEntry,
  pickPreferredSubtitleIndex,
  queueCandidatesAfter,
  sameWatchEntry,
  subtitlePreferenceFromTrack,
  type SubtitlePreference,
  type WatchEntry,
} from "./watchStore";
import {
  SEEK_STEP_SECONDS,
  TIMER_OPTIONS,
  adjacentEpisode,
  clampPlaybackTime,
  episodeDisplayTitle,
  episodeIndexById,
  formatPlaybackTime,
  isAutoplayBlocked,
  nextPlaybackSpeed,
  pickInitialEpisode,
  playbackErrorMessage,
  playbackSource,
  progressPercent,
  resumePositionMs,
  srtToVtt,
  subtitleExtPlayable,
  timerButtonLabel,
  type PlaybackSpeed,
  type SleepTimerMode,
} from "./videoPlayerModel";

type VideoPlayerProps = {
  open: boolean;
  workId: string;
  workTitle: string;
  initialItemId?: string;
  workFavorited?: boolean;
  favoritePending?: boolean;
  onToggleWorkFavorite?: () => void;
  onEpisodeChange?: (itemId: string) => void;
  onOpenQueuedEntry?: (entry: WatchEntry) => Promise<boolean> | boolean;
  returnLabel?: string;
  onViewWork?: () => void;
  onClose: () => void;
};

type LoadPhase = "idle" | "loading" | "ready" | "error";

type HlsStreamState = {
  url: string;
  baseSeconds: number;
  label: string;
  strategy: string;
  durationMs: number;
};

type CompatRunOptions = {
  autoplay?: boolean;
  seekJump?: boolean;
};

const PROGRESS_SAVE_STEP_MS = 5000;
const COMPAT_POLL_ATTEMPTS = 80;
const PROBE_POLL_ATTEMPTS = 4;

function wait(ms: number): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, ms));
}

// Adaptive HLS sessions may begin at a non-zero offset (`-ss` on the server):
// the media element's clock starts at zero while the UI and saved progress use
// the logical position inside the original item.
function mediaDurationMs(video: HTMLVideoElement | null, fallbackMs = 0, baseSeconds = 0): number {
  const duration = video && Number.isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
  const fallback = Math.max(0, Math.round(fallbackMs));
  if (baseSeconds > 0) {
    return duration > 0 ? Math.max(fallback, Math.round((baseSeconds + duration) * 1000)) : fallback;
  }
  return duration > 0 ? Math.round(duration * 1000) : fallback;
}

// HLS playlists are EVENT playlists that grow while transcoding, so
// `video.duration` only covers the segments generated so far. For HLS the
// known/full manifest duration must win over that growing prefix (also when
// the session base is 0).
function knownPlaybackDurationMs(
  video: HTMLVideoElement | null,
  fallbackMs: number,
  baseSeconds: number,
  hls: boolean,
): number {
  if (!hls) return mediaDurationMs(video, fallbackMs, baseSeconds);
  const mediaSeconds = video && Number.isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
  return Math.max(0, Math.round(fullHlsDuration(baseSeconds, mediaSeconds, Math.max(0, Math.round(fallbackMs))) * 1000));
}

function mediaPositionMs(video: HTMLVideoElement | null, baseSeconds = 0): number {
  const local = video && Number.isFinite(video.currentTime) && video.currentTime > 0 ? video.currentTime : 0;
  const position = baseSeconds + local;
  if (position <= 0) return 0;
  return Math.round(position * 1000);
}

function fullHlsDuration(baseSeconds: number, mediaSeconds: number, knownMs: number): number {
  const known = knownMs > 0 ? knownMs / 1000 : 0;
  if (baseSeconds > 0) return Math.max(known, mediaSeconds > 0 ? baseSeconds + mediaSeconds : 0);
  return mediaSeconds > 0 ? Math.max(known, mediaSeconds) : known;
}

// A history traversal can remount this document or create a new one. Bind
// the one-shot pause to this entry, never to a URL, preference or session.
type PauseIntent = { userId: number | null; workId: string; itemId: string };
let pausedOnHide: PauseIntent | undefined;

function setEntryPause(intent?: PauseIntent) {
  try {
    const state = { ...window.history.state };
    if (intent) state.videoPause = intent;
    else delete state.videoPause;
    window.history.replaceState(state, "");
  } catch { /* A page already detached by the browser can only use BFCache memory. */ }
}

function takeEntryPause(): PauseIntent | undefined {
  const memory = pausedOnHide;
  pausedOnHide = undefined;
  const marker = window.history.state?.videoPause;
  if (!marker) return memory;
  setEntryPause();
  const navigation = window.performance.getEntriesByType?.("navigation")[0] as PerformanceNavigationTiming | undefined;
  return memory ?? (navigation?.type === "back_forward" && marker.userId > 0 ? marker : undefined);
}

export function VideoPlayer({
  open,
  workId,
  workTitle,
  initialItemId = "",
  workFavorited = false,
  favoritePending = false,
  onToggleWorkFavorite,
  onEpisodeChange,
  onOpenQueuedEntry,
  returnLabel,
  onViewWork,
  onClose,
}: VideoPlayerProps) {
  const { historyEpoch, recordHistory, videoWrites } = useUserData();
  const writesRef = useRef(videoWrites);
  writesRef.current = videoWrites;
  const watch = useWatchAccount();
  const historyEpochRef = useRef(historyEpoch);
  historyEpochRef.current = historyEpoch;
  const recordHistoryRef = useRef(recordHistory);
  recordHistoryRef.current = recordHistory;
  const [work, setWork] = useState<V2VideoWork | null>(null);
  const [workLoading, setWorkLoading] = useState(true);
  const [workError, setWorkError] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [currentItemId, setCurrentItemId] = useState("");
  const [phase, setPhase] = useState<LoadPhase>("idle");
  const [src, setSrc] = useState("");
  const [hlsStream, setHlsStream] = useState<HlsStreamState | null>(null);
  const [sourceMode, setSourceMode] = useState<"original" | "compat">("original");
  const [statusText, setStatusText] = useState("正在加载…");
  const [resumeNote, setResumeNote] = useState("");
  const [fallbackMessage, setFallbackMessage] = useState("");
  const [currentTime, setCurrentTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [playing, setPlaying] = useState(false);
  const [autoplayBlocked, setAutoplayBlocked] = useState(false);
  const [ended, setEnded] = useState(false);
  const [speed, setSpeed] = useState<PlaybackSpeed>(1);
  const [timerMode, setTimerMode] = useState<SleepTimerMode>("off");
  const [timerRemaining, setTimerRemaining] = useState(0);
  const [moreOpen, setMoreOpen] = useState(false);
  const moreRef = useRef<HTMLDivElement>(null);
  const [timerMenuOpen, setTimerMenuOpen] = useState(false);
  const [saveWarning, setSaveWarning] = useState("");
  const [muted, setMuted] = useState(false);
  const [volume, setVolume] = useState(1);
  const [loop, setLoop] = useState(false);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [webFullscreen, setWebFullscreen] = useState(false);
  const fullscreen = webFullscreen || isFullscreen;
  const [panelOpen, setPanelOpen] = useState(false);
  const fullscreenTrigger = useRef<HTMLElement | null>(null);
  const touchVideoRef = useRef(false);
  const [pipActive, setPipActive] = useState(false);
  const [subtitles, setSubtitles] = useState<V2VideoSubtitle[]>([]);
  const [subtitlesForItem, setSubtitlesForItem] = useState("");
  const [subtitleMenuOpen, setSubtitleMenuOpen] = useState(false);
  const [subtitleIndex, setSubtitleIndex] = useState<number | null>(null);
  const [subtitleTrackUrl, setSubtitleTrackUrl] = useState("");
  const [subtitleNotice, setSubtitleNotice] = useState("");
  const [seekHover, setSeekHover] = useState<{ ratio: number; x: number; time: number } | null>(null);
  const [gestureHud, setGestureHud] = useState<string | null>(null);
  const [brightness, setBrightness] = useState(1);
  const [autoNext, setAutoNext] = useState(true);
  const [watchNotice, setWatchNotice] = useState("");
  const [playerTab, setPlayerTab] = useState<"episodes" | "queue" | "related">("episodes");

  const videoRef = useRef<HTMLVideoElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const playerScrollRef = useRef<HTMLDivElement>(null);
  const playlistRef = useRef<HTMLDivElement>(null);
  const innerRef = useRef<HTMLDivElement>(null);
  const seekPreviewRef = useRef<HTMLVideoElement>(null);
  const durationRef = useRef(0);
  const subtitleReqRef = useRef(0);
  const hudTimerRef = useRef<number | null>(null);
  const longPressTimerRef = useRef<number | null>(null);
  const suppressClickRef = useRef(false);
  const gestureRef = useRef<{
    pointerId: number;
    mode: "pending" | "seek" | "brightness" | "volume" | "longpress";
    startX: number;
    startY: number;
    width: number;
    startPosition: number;
    startVolume: number;
    startBrightness: number;
    targetTime: number;
  } | null>(null);
  // The item whose media is actually loaded in <video>; a rapid episode switch
  // must never attribute the previous episode's time to the new item.
  const mediaItemRef = useRef("");
  // Bound to the work whose episode is actually active (selected/loaded). It
  // deliberately does not follow the prop until the new work's episode list
  // has arrived, so an in-flight save or event for the previous work stays on
  // that work instead of pairing a new work id with an old item id.
  const workIdRef = useRef(workId);
  const propWorkIdRef = useRef(workId);
  const workEpochRef = useRef(0);
  const onCloseRef = useRef(onClose);
  const onEpisodeChangeRef = useRef(onEpisodeChange);
  const currentItemRef = useRef("");
  const episodesRef = useRef<V2VideoEpisode[]>([]);
  const progressMapRef = useRef<Map<string, V2VideoProgress>>(new Map());
  const revisionRef = useRef(0);
  const intentSeqRef = useRef(0);
  const latestIntentSeqRef = useRef(0);
  const loadGenRef = useRef(0);
  const playbackAbortRef = useRef<AbortController | null>(null);
  const [dragTime, setDragTime] = useState<number | null>(null);
  const compatTriedRef = useRef(-1);
  const refreshCompatRef = useRef(false);
  const resumeTargetMsRef = useRef(0);
  const loadedSrcRef = useRef("");
  const autoplayTriedRef = useRef("");
  const phaseRef = useRef<LoadPhase>("idle");
  const sourceModeRef = useRef<"original" | "compat">("original");
  const playingRef = useRef(false);
  const closingRef = useRef(false);
  const switchingRef = useRef(false);
  const stopReasonRef = useRef<"user" | "timer" | "ended" | null>(null);
  const timerModeRef = useRef<SleepTimerMode>("off");
  const timerRemainingRef = useRef(0);
  const speedRef = useRef<PlaybackSpeed>(1);
  const onOpenQueuedEntryRef = useRef(onOpenQueuedEntry);
  const openRef = useRef(open);
  const watchRef = useRef(watch);
  const workUserRef = useRef(watch.userId);
  const autoNextRef = useRef(true);
  const volumeRef = useRef(1);
  const mutedRef = useRef(false);
  const subtitlePrefRef = useRef<SubtitlePreference>(null);
  const subtitleAutoKeyRef = useRef("");
  const selectSubtitleRef = useRef<(index: number | null, options?: { persist?: boolean }) => Promise<void>>(async () => {});
  const autoAdvanceKeyRef = useRef("");
  const autoAdvanceTimerRef = useRef<number | null>(null);
  const advanceToQueueRef = useRef<() => Promise<void>>(async () => {});
  const lastPeriodicSaveMsRef = useRef(0);
  const recordProgressRef = useRef<(itemId: string, positionMs: number, durationMs: number, finished: boolean, keepalive: boolean) => void>(() => {});
  const startCompatRef = useRef<(gen: number, itemId: string) => Promise<void>>(async () => {});
  const togglePlayRef = useRef<() => void>(() => {});
  const skipRef = useRef<(deltaSeconds: number) => void>(() => {});
  const saveCurrentRef = useRef<(keepalive: boolean) => void>(() => {});
  const stopForTimerRef = useRef<() => void>(() => {});
  const currentTimeRef = useRef(0);
  const hlsHandleRef = useRef<AdaptiveHlsHandle | null>(null);
  const pendingLookupRef = useRef<(() => void) | null>(null);
  const hlsActiveRef = useRef(false);
  const hlsUrlRef = useRef("");
  const hlsCancelUrlRef = useRef("");
  const streamBaseRef = useRef(0);
  const streamDurationMsRef = useRef(0);
  const streamLabelRef = useRef("");
  const autoplayPendingRef = useRef(true);
  const seekJumpRef = useRef(false);
  const restartingRef = useRef(false);
  // Seeking revokes the old media clock before the playback intent expires.
  const seekOwnerRef = useRef<{ itemId: string; gen: number } | null>(null);
  const hlsAttemptRef = useRef<"adaptive" | "conservative" | "">("");
  const prefetchGenRef = useRef(-1);
  const prefetchAbortRef = useRef<AbortController | null>(null);
  const preloadedManifestsRef = useRef<Map<string, V2VideoPlaybackManifest>>(new Map());
  const runCompatRef = useRef<(gen: number, itemId: string, startSeconds: number, refresh: boolean, caps: string, opts?: CompatRunOptions) => Promise<void>>(async () => {});
  const beginHlsRef = useRef<(compat: V2VideoPlaybackSource, manifest: V2VideoPlaybackManifest, gen: number, opts?: CompatRunOptions) => void>(() => {});
  const degradeHlsRef = useRef<(gen: number) => void>(() => {});
  const restartHlsRef = useRef<(targetSeconds: number) => void>(() => {});
  const stopHlsRef = useRef<(cancel?: boolean, keepalive?: boolean) => void>(() => {});
  const prefetchNextRef = useRef<() => void>(() => {});

  propWorkIdRef.current = workId;
  onCloseRef.current = onClose;
  onEpisodeChangeRef.current = onEpisodeChange;
  onOpenQueuedEntryRef.current = onOpenQueuedEntry;
  openRef.current = open;
  watchRef.current = watch;
  // AuthProvider may finish its initial account lookup after the work loads.
  workUserRef.current ??= watch.userId;
  autoNextRef.current = autoNext;
  volumeRef.current = volume;
  mutedRef.current = muted;
  phaseRef.current = phase;
  sourceModeRef.current = sourceMode;
  playingRef.current = playing;
  timerModeRef.current = timerMode;
  timerRemainingRef.current = timerRemaining;
  speedRef.current = speed;
  durationRef.current = duration;
  currentTimeRef.current = currentTime;
  episodesRef.current = work?.episodes ?? [];

  const queueDetails = useWatchEntryDetails(
    watch.snapshot.queue,
    work ? { workId: work.workId, title: work.title, episodes: work.episodes } : null,
  );

  const applyWork = useCallback((next: V2VideoWork) => {
    setWork(next);
    episodesRef.current = next.episodes;
    const map = new Map<string, V2VideoProgress>();
    for (const episode of next.episodes) map.set(episode.itemId, { ...episode.progress });
    progressMapRef.current = map;
    const maxRevision = next.episodes.reduce((max, episode) => Math.max(max, episode.progress.revision), 0);
    revisionRef.current = Math.max(revisionRef.current, maxRevision);
  }, []);

  // Load the episode list once per open/work/reload. The server response is the
  // source of truth for per-episode progress; local saves update it afterwards.
  useEffect(() => {
    const effectWorkId = workId;
    if (!open) {
      workEpochRef.current += 1;
      return;
    }
    let cancelled = false;
    // Start a new work epoch before resetting local state. Saves and responses
    // started for the previous work still complete on the server, but can no
    // longer mutate the new work's progress map, revision clock or UI.
    workEpochRef.current += 1;
    workUserRef.current = watchRef.current.userId;
    setWorkLoading(true);
    setWorkError(null);
    setWork(null);
    setCurrentItemId("");
    currentItemRef.current = "";
    episodesRef.current = [];
    preloadedManifestsRef.current.clear();
    prefetchGenRef.current = -1;
    revisionRef.current = 0;
    // Save intent sequence numbers stay monotonic for the whole mounted
    // player: an old work's late response can then still be recognised as
    // stale, while a separate revision clock starts for the new work.
    progressMapRef.current = new Map();
    mediaItemRef.current = "";
    loadGenRef.current += 1;
    setPhase("idle");
    setSrc("");
    setPlaying(false);
    setEnded(false);
    setAutoplayBlocked(false);
    setTimerMode("off");
    timerModeRef.current = "off";
    setTimerRemaining(0);
    timerRemainingRef.current = 0;
    setMoreOpen(false);
    setTimerMenuOpen(false);
    setSaveWarning("");
    setSubtitleMenuOpen(false);
    setSubtitleIndex(null);
    setSubtitleTrackUrl("");
    setSubtitleNotice("");
    setSubtitles([]);
    setSubtitlesForItem("");
    setSeekHover(null);
    setGestureHud(null);
    setWebFullscreen(false);
    setBrightness(1);
    setWatchNotice("");
    subtitleAutoKeyRef.current = "";
    autoAdvanceKeyRef.current = "";
    subtitleReqRef.current += 1;
    client.v2.videoWork(workId)
      .then((data) => {
        if (cancelled) return;
        // Bind item-scoped requests to this work only after its episode list
        // has arrived; the chosen item is always from these episodes.
        workIdRef.current = data.workId;
        const loaded = writesRef.current?.merge(data, true) ?? data;
        applyWork(loaded);
        const chosen = pickInitialEpisode(loaded.episodes, initialItemId);
        setWorkLoading(false);
        if (!chosen) {
          setPhase("error");
          setFallbackMessage("该作品暂无可播放的视频");
          return;
        }
        currentItemRef.current = chosen.itemId;
        setCurrentItemId(chosen.itemId);
        onEpisodeChangeRef.current?.(chosen.itemId);
        void recordHistoryRef.current({ workId: data.workId, kind: "video", itemId: chosen.itemId });
      })
      .catch((error) => {
        if (cancelled) return;
        setWorkLoading(false);
        setWorkError(playbackErrorMessage(error));
        setPhase("error");
        setFallbackMessage(playbackErrorMessage(error));
      });
    return () => {
      cancelled = true;
      // When the player is still open and the work prop has changed, the old
      // media is leaving this page: flush its progress before stopHls clears
      // stream metadata, suppress the pause handler's duplicate save, and
      // pause it so two items can never play at once. Unmount keeps the
      // existing keepalive flush in the unmount effect below.
      const switchingWork = propWorkIdRef.current !== effectWorkId;
      if (switchingWork && openRef.current && !closingRef.current) {
        if (autoAdvanceTimerRef.current !== null) {
          window.clearTimeout(autoAdvanceTimerRef.current);
          autoAdvanceTimerRef.current = null;
        }
        const itemId = currentItemRef.current;
        if (itemId && mediaItemRef.current === itemId) {
          const video = videoRef.current;
          if (!video?.ended && !video?.paused) saveCurrentRef.current(false);
          switchingRef.current = true;
          try {
            video?.pause();
          } catch { /* ignore */ }
          window.setTimeout(() => {
            switchingRef.current = false;
          }, 250);
        }
      }
      stopHlsRef.current?.(true, true);
    };
  }, [open, workId, reloadNonce, initialItemId, applyWork]);

  const showFallback = useCallback((gen: number, message: string) => {
    if (gen !== loadGenRef.current) return;
    setPhase("error");
    setFallbackMessage(message);
    setStatusText("播放失败");
    setPlaying(false);
    playingRef.current = false;
    try {
      videoRef.current?.pause();
    } catch { /* media element may not be ready */ }
  }, []);

  const cancelHlsSession = useCallback((url: string, keepalive: boolean) => {
    if (!url) return;
    const v2 = client.v2 as unknown as {
      cancelVideoPlaybackSession?: (target: string, options?: { keepalive?: boolean }) => Promise<unknown>;
    };
    if (typeof v2.cancelVideoPlaybackSession !== "function") return;
    try {
      void Promise.resolve(v2.cancelVideoPlaybackSession(url, { keepalive })).catch(() => {});
    } catch { /* Cancellation is best effort. */ }
  }, []);

  const stopHls = useCallback((cancel = true, keepalive = false) => {
    prefetchAbortRef.current?.abort();
    prefetchAbortRef.current = null;
    playbackAbortRef.current?.abort();
    playbackAbortRef.current = null;
    const wasHls = hlsActiveRef.current;
    if (wasHls) {
      try {
        videoRef.current?.pause();
      } catch { /* ignore */ }
    }
    const handle = hlsHandleRef.current;
    hlsHandleRef.current = null;
    pendingLookupRef.current = null;
    setDragTime(null);
    if (handle) {
      try {
        handle.destroy();
      } catch { /* ignore */ }
    }
    const cancelUrl = hlsCancelUrlRef.current;
    hlsCancelUrlRef.current = "";
    hlsActiveRef.current = false;
    hlsUrlRef.current = "";
    streamBaseRef.current = 0;
    streamDurationMsRef.current = 0;
    streamLabelRef.current = "";
    autoplayPendingRef.current = true;
    seekJumpRef.current = false;
    if (cancel && cancelUrl) cancelHlsSession(cancelUrl, keepalive);
    if (wasHls) {
      try {
        setHlsStream(null);
      } catch { /* ignore */ }
    }
  }, [cancelHlsSession]);
  stopHlsRef.current = stopHls;

  const beginHls = useCallback((
    compat: V2VideoPlaybackSource,
    manifest: V2VideoPlaybackManifest,
    gen: number,
    opts: CompatRunOptions = {},
  ) => {
    if (!compat.url || gen !== loadGenRef.current || closingRef.current) return;
    const video = videoRef.current;
    stopHls(true);
    const baseSeconds = typeof compat.startSeconds === "number" && compat.startSeconds > 0 ? compat.startSeconds : 0;
    const durationMs = compat.durationMs || manifest.durationMs || 0;
    const label = compat.label || "自适应播放";
    hlsAttemptRef.current = "adaptive";
    hlsActiveRef.current = true;
    hlsUrlRef.current = compat.url;
    hlsCancelUrlRef.current = compat.cancelUrl || "";
    streamBaseRef.current = baseSeconds;
    streamDurationMsRef.current = durationMs;
    streamLabelRef.current = label;
    autoplayPendingRef.current = opts.autoplay !== false;
    seekJumpRef.current = !!opts.seekJump;
    loadedSrcRef.current = "";
    autoplayTriedRef.current = "";
    mediaItemRef.current = "";
    setSourceMode("compat");
    sourceModeRef.current = "compat";
    setSrc("");
    setHlsStream({ url: compat.url, baseSeconds, label, strategy: compat.strategy || "", durationMs });
    setCurrentTime(baseSeconds);
    if (durationMs > 0) setDuration(durationMs / 1000);
    setEnded(false);
    setAutoplayBlocked(false);
    setPhase("ready");
    setStatusText(baseSeconds > 0.5 ? `正在准备从 ${formatPlaybackTime(baseSeconds)} 播放…` : "正在加载自适应播放…");
    if (!video) return;
    try {
      video.pause();
      video.removeAttribute("src");
      video.querySelectorAll("source").forEach((source) => source.remove());
      video.load();
    } catch { /* ignore */ }
    const handle = attachAdaptiveHls(video, compat.url, {
      onFatal: () => degradeHlsRef.current(gen),
      onUnsupported: () => degradeHlsRef.current(gen),
    });
    if (gen !== loadGenRef.current || closingRef.current) {
      handle.destroy();
      return;
    }
    hlsHandleRef.current = handle;
  }, [stopHls]);
  beginHlsRef.current = beginHls;

  const degradeHls = useCallback((gen: number) => {
    if (gen !== loadGenRef.current || closingRef.current) return;
    if (hlsAttemptRef.current === "conservative") {
      showFallback(gen, "兼容副本播放失败，文件可能已损坏或格式不受支持");
      return;
    }
    const itemId = currentItemRef.current;
    if (!itemId) {
      showFallback(gen, "浏览器无法播放该视频");
      return;
    }
    const video = videoRef.current;
    const logicalMs = mediaItemRef.current === itemId
      ? mediaPositionMs(video, streamBaseRef.current) || Math.round(currentTimeRef.current * 1000) || resumeTargetMsRef.current
      : resumeTargetMsRef.current;
    const wasPlaying = playingRef.current || Boolean(video && !video.paused && !video.ended);
    hlsAttemptRef.current = "conservative";
    stopHls(true);
    const nextGen = ++loadGenRef.current;
    compatTriedRef.current = nextGen;
    resumeTargetMsRef.current = logicalMs;
    loadedSrcRef.current = "";
    autoplayTriedRef.current = "";
    mediaItemRef.current = "";
    setPhase("loading");
    setStatusText("正在准备兼容副本…");
    void runCompatRef.current(nextGen, itemId, logicalMs / 1000, false, CONSERVATIVE_CAPS, { autoplay: wasPlaying });
  }, [showFallback, stopHls]);
  degradeHlsRef.current = degradeHls;

  const runCompat = useCallback(async (
    gen: number,
    itemId: string,
    startSeconds: number,
    refresh: boolean,
    caps: string,
    opts: CompatRunOptions = {},
  ) => {
    if (gen !== loadGenRef.current || closingRef.current) return;
    const targetWorkId = workIdRef.current;
    compatTriedRef.current = gen;
    setPhase("loading");
    setAutoplayBlocked(false);
    setStatusText("正在准备兼容副本…");
    const request = new AbortController();
    playbackAbortRef.current = request;
    const startParam = startSeconds > 0.5 ? Math.round(startSeconds * 100) / 100 : undefined;
    try {
      const prepared = await client.v2.prepareVideoPlayback(targetWorkId, itemId, {
        signal: request.signal,
        refresh,
        caps,
        start: startParam,
        preferCached: startParam !== undefined,
      });
      if (gen !== loadGenRef.current || closingRef.current || request.signal.aborted) {
        const abandoned = playbackSource(prepared, "compat");
        if (abandoned?.cancelUrl) cancelHlsSession(abandoned.cancelUrl, true);
        return;
      }
      let manifest = prepared;
      let compat = playbackSource(prepared, "compat");
      let attempts = 0;
      while (compat && compat.status === "processing" && attempts < COMPAT_POLL_ATTEMPTS) {
        hlsCancelUrlRef.current = compat.cancelUrl || "";
        await wait(attempts === 0 ? 250 : 600);
        if (gen !== loadGenRef.current || closingRef.current) return;
        const polled = await client.v2.videoPlayback(targetWorkId, itemId, {
          signal: request.signal,
          source: "compat",
          caps,
          start: startParam,
        });
        if (gen !== loadGenRef.current || closingRef.current) return;
        manifest = polled;
        compat = playbackSource(polled, "compat");
        attempts += 1;
      }
      if (gen !== loadGenRef.current || closingRef.current) return;
      if (compat?.status === "ready" && compat.url) {
        if (compat.protocol === "hls") {
          hlsCancelUrlRef.current = "";
          beginHlsRef.current(compat, manifest, gen, { autoplay: opts.autoplay !== false, seekJump: opts.seekJump });
          return;
        }
        const originalURL = client.v2.videoStreamUrl(targetWorkId, itemId, "original");
        if (compat.url === originalURL || compat.url === `/p/v2/${targetWorkId}/${itemId}`) {
          showFallback(gen, "原画播放失败，浏览器无法解码该视频");
          return;
        }
        stopHls(false);
        autoplayPendingRef.current = opts.autoplay !== false;
        setSourceMode("compat");
        sourceModeRef.current = "compat";
        setSrc(compat.url);
        setPhase("ready");
        setStatusText("正在加载兼容副本…");
        return;
      }
      stopHls(true);
      showFallback(gen, compat?.message || "该视频无法播放，文件可能已损坏或格式不受支持");
    } catch (error) {
      if (gen !== loadGenRef.current || closingRef.current || request.signal.aborted) return;
      stopHls(true);
      showFallback(gen, playbackErrorMessage(error));
    }
  }, [cancelHlsSession, showFallback, stopHls]);
  runCompatRef.current = runCompat;

  const restartHlsAt = useCallback((targetSeconds: number) => {
    if (closingRef.current) return;
    const targetMs = Math.round(targetSeconds * 1000);
    if (restartingRef.current && resumeTargetMsRef.current === targetMs) return;
    const itemId = currentItemRef.current;
    if (!itemId) return;
    const video = videoRef.current;
    // A later drag may supersede an in-flight prepare. The media element
    // has already been detached, so carry the original playback intent.
    const wasPlaying = restartingRef.current || !loadedSrcRef.current ? autoplayPendingRef.current
      : playingRef.current || Boolean(video && !video.paused && !video.ended);
    restartingRef.current = true;
    stopHls(true);
    autoplayPendingRef.current = wasPlaying;
    const gen = ++loadGenRef.current;
    seekOwnerRef.current = { itemId, gen };
    compatTriedRef.current = gen;
    hlsAttemptRef.current = "";
    resumeTargetMsRef.current = targetMs;
    loadedSrcRef.current = "";
    autoplayTriedRef.current = "";
    mediaItemRef.current = "";
    setEnded(false);
    setPlaying(false);
    playingRef.current = false;
    setCurrentTime(targetSeconds);
    setPhase("loading");
    setStatusText(targetSeconds > 0.5 ? `正在跳转到 ${formatPlaybackTime(targetSeconds)}…` : "正在准备播放…");
    const caps = detectPlaybackCapabilities(videoRef.current);
    void runCompatRef.current(gen, itemId, targetSeconds, false, caps, { autoplay: wasPlaying, seekJump: true })
      .finally(() => {
        if (gen === loadGenRef.current) restartingRef.current = false;
      });
  }, [stopHls]);
  restartHlsRef.current = restartHlsAt;

  const prefetchNext = useCallback(() => {
    const current = currentItemRef.current;
    if (!openRef.current || !current || mediaItemRef.current !== current) return;
    const gen = loadGenRef.current;
    if (prefetchGenRef.current === gen || closingRef.current) return;
    prefetchGenRef.current = gen;
    const targetWorkId = workIdRef.current;
    const next = adjacentEpisode(episodesRef.current, current, 1);
    if (!next) return;
    const caps = detectPlaybackCapabilities(videoRef.current);
    const request = new AbortController();
    prefetchAbortRef.current = request;
    client.v2.videoPlayback(targetWorkId, next.itemId, { caps, prefetch: true, signal: request.signal })
      .then((manifest) => {
        if (request.signal.aborted || gen !== loadGenRef.current || closingRef.current || !manifest) return;
        if (!manifest.preferred && manifest.probeState === "pending") return;
        preloadedManifestsRef.current.clear();
        preloadedManifestsRef.current.set(next.itemId, manifest);
      })
      .catch(() => { /* Preloading the next item is optional and never blocks playback. */ });
  }, []);
  prefetchNextRef.current = prefetchNext;

  const attemptPlay = useCallback((video: HTMLVideoElement, gen: number) => {
    let result: Promise<void> | undefined;
    try {
      result = video.play();
    } catch (error) {
      if (isAutoplayBlocked(error)) {
        setAutoplayBlocked(true);
        setStatusText("点击播放");
        return;
      }
      if (hlsActiveRef.current) {
        degradeHlsRef.current(gen);
        return;
      }
      if (sourceModeRef.current === "original" && compatTriedRef.current !== gen) {
        const itemId = currentItemRef.current;
        if (itemId) void startCompatRef.current(gen, itemId);
      } else {
        showFallback(gen, "浏览器无法播放该视频");
      }
      return;
    }
    if (!result || typeof result.catch !== "function") return;
    result.catch((error) => {
      if (gen !== loadGenRef.current || closingRef.current) return;
      if (isAutoplayBlocked(error)) {
        setAutoplayBlocked(true);
        setPlaying(false);
        playingRef.current = false;
        setStatusText("点击播放");
        return;
      }
      if ((error as { name?: string } | null)?.name === "AbortError") return;
      if (hlsActiveRef.current) {
        degradeHlsRef.current(gen);
        return;
      }
      if (sourceModeRef.current === "original" && compatTriedRef.current !== gen) {
        const itemId = currentItemRef.current;
        if (itemId) void startCompatRef.current(gen, itemId);
      } else {
        showFallback(gen, "浏览器无法播放该视频");
      }
    });
  }, [showFallback]);

  const startCompat = useCallback(async (gen: number, itemId: string) => {
    if (gen !== loadGenRef.current || closingRef.current) return;
    compatTriedRef.current = gen;
    hlsAttemptRef.current = "conservative";
    const video = videoRef.current;
    const positionMs = mediaPositionMs(video, streamBaseRef.current);
    if (positionMs > 500) resumeTargetMsRef.current = positionMs;
    await runCompatRef.current(
      gen, itemId, resumeTargetMsRef.current / 1000, refreshCompatRef.current, CONSERVATIVE_CAPS, { autoplay: autoplayPendingRef.current },
    );
  }, []);
  startCompatRef.current = startCompat;

  const startLoad = useCallback((itemId: string, refreshCompat = false) => {
    const targetWorkId = workIdRef.current;
    gestureRef.current = null;
    seekOwnerRef.current = null;
    const paused = takeEntryPause();
    const autoplay = !(paused && paused.workId === targetWorkId && paused.itemId === itemId
      && paused.userId === watchRef.current.userId);
    const gen = ++loadGenRef.current;
    stopHls(true);
    autoplayPendingRef.current = autoplay;
    restartingRef.current = false;
    compatTriedRef.current = -1;
    hlsAttemptRef.current = "";
    refreshCompatRef.current = refreshCompat;
    currentItemRef.current = itemId;
    mediaItemRef.current = "";
    const episode = episodesRef.current.find((entry) => entry.itemId === itemId);
    const progress = progressMapRef.current.get(itemId) ?? episode?.progress;
    const resumeMs = resumePositionMs(progress);
    resumeTargetMsRef.current = resumeMs;
    loadedSrcRef.current = "";
    autoplayTriedRef.current = "";
    lastPeriodicSaveMsRef.current = resumeMs;
    setPhase("loading");
    setSrc("");
    setHlsStream(null);
    setSourceMode("original");
    sourceModeRef.current = "original";
    setFallbackMessage("");
    setAutoplayBlocked(false);
    setPlaying(false);
    playingRef.current = false;
    setEnded(false);
    setResumeNote("");
    setSaveWarning("");
    setTimerMenuOpen(false);
    setCurrentTime(resumeMs / 1000);
    setDuration(progress?.durationMs ? progress.durationMs / 1000 : 0);
    setStatusText("正在加载…");
    const caps = detectPlaybackCapabilities(videoRef.current);
    const request = new AbortController();
    playbackAbortRef.current = request;
    const cached = !refreshCompat ? preloadedManifestsRef.current.get(itemId) : undefined;
    if (cached) preloadedManifestsRef.current.delete(itemId);
    const loadManifest = async (): Promise<V2VideoPlaybackManifest> => {
      let manifest = cached ?? await client.v2.videoPlayback(targetWorkId, itemId, { caps, signal: request.signal });
      let probeAttempts = 0;
      while (manifest && !manifest.preferred && manifest.probeState === "pending" && probeAttempts < PROBE_POLL_ATTEMPTS) {
        await wait(250);
        if (gen !== loadGenRef.current || closingRef.current) {
          throw new DOMException("Playback canceled", "AbortError");
        }
        manifest = await client.v2.videoPlayback(targetWorkId, itemId, { caps, signal: request.signal });
        probeAttempts += 1;
      }
      return manifest;
    };
    loadManifest()
      .then((manifest) => {
        if (gen !== loadGenRef.current || closingRef.current) return;
        if (manifest?.preferred === "compat") {
          void runCompatRef.current(gen, itemId, resumeMs / 1000, refreshCompat, caps, { autoplay });
          return;
        }
        const original = playbackSource(manifest, "original");
        if (manifest?.preferred === "original" || manifest?.probeState === "pending") {
          if (original && original.status === "ready" && original.url) {
            setSrc(original.url);
            setSourceMode("original");
            sourceModeRef.current = "original";
            setPhase("ready");
            setStatusText("正在加载…");
            if (typeof manifest.durationMs === "number" && manifest.durationMs > 0) setDuration(manifest.durationMs / 1000);
            return;
          }
          void startCompatRef.current(gen, itemId);
          return;
        }
        // Legacy manifest without capability negotiation keeps the
        // original-first playbook unchanged.
        if (!original || original.status !== "ready" || !original.url) {
          void startCompatRef.current(gen, itemId);
          return;
        }
        setSrc(original.url);
        setSourceMode("original");
        sourceModeRef.current = "original";
        setPhase("ready");
        setStatusText("正在加载…");
      })
      .catch((error) => {
        if (gen !== loadGenRef.current || closingRef.current) return;
        if ((error as { name?: string } | null)?.name === "AbortError") return;
        if ((error as { status?: number } | null)?.status === 404) {
          showFallback(gen, "视频暂不可用或已隐藏");
          return;
        }
        void startCompatRef.current(gen, itemId);
      });
  }, [showFallback, stopHls]);

  // Start loading whenever the active episode changes after the work arrives.
  // Only (re)load when the active episode/work changes. Progress saves refresh
  // the `work` object, which must not restart the media element mid-playback.
  useEffect(() => {
    if (!open || workLoading || !work || work.workId !== workId || !currentItemId) return;
    if (currentItemRef.current !== currentItemId) return;
    if (!work.episodes.some((episode) => episode.itemId === currentItemId)) return;
    startLoad(currentItemId, false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, workLoading, currentItemId, workId, work?.workId, reloadNonce]);

  const recordProgress = useCallback((itemId: string, rawPositionMs: number, rawDurationMs: number, finished: boolean, keepalive: boolean) => {
    if (!itemId) return;
    // Bind every save (including a 409 retry) to the work that owned this item
    // when the event happened, not to whichever prop is newest in the ref.
    const targetWorkId = workIdRef.current;
    const targetEpoch = workEpochRef.current;
    const targetUser = workUserRef.current;
    const historyEpoch = historyEpochRef.current;
    const writes = writesRef.current;
    if (watchRef.current.userId !== targetUser || (writes && writes.userId !== targetUser)) return;
    const isCurrentSession = () => workEpochRef.current === targetEpoch && workIdRef.current === targetWorkId;
    const durationMs = Math.max(0, Math.round(rawDurationMs));
    let positionMs = Math.max(0, Math.round(rawPositionMs));
    if (durationMs > 0) positionMs = Math.min(positionMs, durationMs);
    if (finished && durationMs > 0) positionMs = durationMs;
    const existing = progressMapRef.current.get(itemId);
    if (durationMs <= 0 && positionMs <= 0 && !existing?.saved) return;

    const revision = revisionRef.current + 1;
    revisionRef.current = revision;
    const seq = ++intentSeqRef.current;
    latestIntentSeqRef.current = seq;
    lastPeriodicSaveMsRef.current = positionMs;

    const optimistic: V2VideoProgress = {
      workId: targetWorkId,
      itemId,
      positionMs,
      durationMs,
      percent: progressPercent(positionMs, durationMs),
      finished: finished || (durationMs > 0 && positionMs >= durationMs - 500),
      revision,
      updatedAt: new Date().toISOString(),
      saved: true,
    };
    progressMapRef.current.set(itemId, optimistic);
    if (!writes) recordProgressOverride(optimistic);
    if (!keepalive && !closingRef.current) {
      setWork((previous) => previous
        ? {
            ...previous,
            episodes: previous.episodes.map((episode) => episode.itemId === itemId
              ? { ...episode, progress: optimistic }
              : episode),
          }
        : previous);
    }

    const isLatest = () => writes === writesRef.current && watchRef.current.userId === targetUser
      && seq === latestIntentSeqRef.current;
    const attempt = async (attemptRevision: number, retry: boolean): Promise<void> => {
      try {
        const saved = writes ? await writes.save(optimistic, keepalive) : await client.v2.saveVideoProgress(
          targetWorkId,
          itemId,
          {
            positionMs,
            durationMs,
            revision: attemptRevision,
            ...(historyEpoch > 0 ? { historyEpoch } : {}),
          },
          { keepalive: keepalive && !retry },
        );
        const current = isCurrentSession();
        if (!saved || !isLatest()) return;
        if (current) {
          revisionRef.current = Math.max(revisionRef.current, saved.revision);
          progressMapRef.current.set(itemId, saved);
          if (!writes) recordProgressOverride(saved);
          notifyUserDataChanged();
          if (!closingRef.current) {
            setWork((previous) => previous
              ? {
                  ...previous,
                  episodes: previous.episodes.map((episode) => episode.itemId === itemId
                    ? { ...episode, progress: saved }
                    : episode),
                }
              : previous);
            setSaveWarning("");
          }
        } else {
          // The outgoing work's latest intent is still a real server write;
          // publish it for other surfaces without touching the new work's
          // progress map or revision clock.
          if (!writes) recordProgressOverride(saved);
          notifyUserDataChanged();
        }
      } catch (error) {
        const current = isCurrentSession();
        // A newer save intent exists (for example after a rapid episode
        // switch): never retry an older position over newer progress. After a
        // work switch the intent sequence is monotonic, so only the outgoing
        // work's final intent may reconcile; an older periodic write must not.
        if (!isLatest()) return;
        if (!current && workIdRef.current === targetWorkId) return;
        if (!writes && (error as { status?: number } | null)?.status === 409 && !retry) {
          try {
            const server = await client.v2.videoProgress(targetWorkId, itemId);
            const sameSession = isCurrentSession();
            if (!isLatest()) return;
            if (!sameSession && workIdRef.current === targetWorkId) return;
            let nextRevision: number;
            if (sameSession) {
              revisionRef.current = Math.max(revisionRef.current, server.revision);
              nextRevision = revisionRef.current + 1;
              revisionRef.current = nextRevision;
            } else {
              nextRevision = Math.max(attemptRevision, server.revision) + 1;
            }
            await attempt(nextRevision, true);
            return;
          } catch {
            /* fall through to the save warning */
          }
        }
        const stillCurrent = isCurrentSession();
        if (!isLatest()) return;
        if (!stillCurrent && workIdRef.current === targetWorkId) return;
        if (!writes) clearProgressOverride(targetWorkId, itemId, revision);
        if (stillCurrent && !closingRef.current) setSaveWarning(writes?.warning(targetWorkId) || "进度保存失败，请检查网络后重试");
      }
    };
    void attempt(revision, false);
  }, []);
  recordProgressRef.current = recordProgress;

  const saveCurrent = useCallback((keepalive: boolean) => {
    const itemId = currentItemRef.current;
    if (!itemId || mediaItemRef.current !== itemId) return;
    const video = videoRef.current;
    if (!video) return;
    const baseSeconds = streamBaseRef.current;
    const existing = progressMapRef.current.get(itemId);
    const fallbackMs = Math.max(existing?.durationMs ?? 0, streamDurationMsRef.current);
    const durationMs = knownPlaybackDurationMs(video, fallbackMs, baseSeconds, hlsActiveRef.current);
    const finished = video.ended;
    const positionMs = finished ? durationMs : mediaPositionMs(video, baseSeconds);
    if (durationMs <= 0 && positionMs <= 0) return;
    if (keepalive) {
      if (durationMs <= 0 || positionMs <= 0) return;
      // Pause, ended or a prior lifecycle event may have saved this exact clock.
      if (!saveWarning && existing?.saved && existing.positionMs === positionMs && existing.durationMs === durationMs) return;
    }
    recordProgressRef.current(itemId, positionMs, durationMs, finished, keepalive);
  }, [saveWarning]);
  saveCurrentRef.current = saveCurrent;

  const stopForTimer = useCallback(() => {
    stopReasonRef.current = "timer";
    try {
      videoRef.current?.pause();
    } catch { /* media element may not be ready */ }
    setPlaying(false);
    playingRef.current = false;
    setTimerMode("off");
    timerModeRef.current = "off";
    setTimerRemaining(0);
    timerRemainingRef.current = 0;
    setStatusText("定时结束，已暂停播放");
    saveCurrentRef.current(false);
  }, []);
  stopForTimerRef.current = stopForTimer;

  // Countdown runs only while the video is actually playing; pausing freezes
  // the remaining time until playback resumes.
  useEffect(() => {
    if (!open || !playing || typeof timerMode !== "number") return;
    let last = Date.now();
    const id = window.setInterval(() => {
      const now = Date.now();
      const elapsed = Math.max(0, now - last);
      last = now;
      const next = Math.max(0, timerRemainingRef.current - elapsed);
      timerRemainingRef.current = next;
      setTimerRemaining(next);
      if (next <= 0) stopForTimerRef.current();
    }, 250);
    return () => window.clearInterval(id);
  }, [open, playing, timerMode]);

  const togglePlay = useCallback(() => {
    const video = videoRef.current;
    if (!video || phaseRef.current !== "ready") return;
    if (video.paused || video.ended) {
      if (video.ended) {
        if (hlsActiveRef.current && streamBaseRef.current > 0.5) {
          setEnded(false);
          setResumeNote("");
          lastPeriodicSaveMsRef.current = 0;
          restartHlsRef.current(0);
          return;
        }
        try {
          video.currentTime = 0;
        } catch { /* ignore */ }
        setCurrentTime(0);
        setEnded(false);
        setResumeNote("");
        lastPeriodicSaveMsRef.current = 0;
      }
      stopReasonRef.current = null;
      setAutoplayBlocked(false);
      attemptPlay(video, loadGenRef.current);
    } else {
      stopReasonRef.current = "user";
      video.pause();
    }
  }, [attemptPlay]);
  togglePlayRef.current = togglePlay;

  const seekTo = useCallback((value: number, committed = false) => {
    const video = videoRef.current;
    const itemId = currentItemRef.current;
    const gen = loadGenRef.current;
    const current = () => !closingRef.current && gen === loadGenRef.current && itemId === currentItemRef.current
      && workUserRef.current === watchRef.current.userId && workIdRef.current === propWorkIdRef.current;
    if (!video || !itemId || !current() || (phaseRef.current !== "ready" && !restartingRef.current)) return;
    const baseSeconds = streamBaseRef.current;
    const fallbackMs = Math.max(Math.round(duration * 1000), streamDurationMsRef.current);
    const knownDuration = restartingRef.current ? duration
      : knownPlaybackDurationMs(video, fallbackMs, baseSeconds, hlsActiveRef.current) / 1000;
    const target = clampPlaybackTime(value, knownDuration);
    if (hlsActiveRef.current || restartingRef.current) {
      const handle = hlsHandleRef.current;
      handle?.cancelSeek?.();
      pendingLookupRef.current = null;
      const mediaDuration = Number.isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
      const outsideSession = restartingRef.current || !loadedSrcRef.current || target < baseSeconds - 0.3 ||
        (mediaDuration > 0 && target > baseSeconds + mediaDuration - 0.3);
      if (outsideSession) {
        // Commit before HEAD/prepare. Until the seek takes effect, the old
        // media clock must not overwrite this intent on pause, exit or switch.
        mediaItemRef.current = "";
        if (!restartingRef.current) resumeTargetMsRef.current = Math.round(target * 1000);
        recordProgressRef.current(itemId, target * 1000, knownDuration * 1000, false, true);
        setCurrentTime(target);
        setEnded(false);
        const restart = () => {
          if (current()) restartHlsRef.current(target);
        };
        if (loadedSrcRef.current && target > baseSeconds && handle?.seekGenerated) {
          const lookup = () => {
            if (!current() || handle !== hlsHandleRef.current) return;
            handle.seekGenerated?.(target - baseSeconds, restart, committed, () => {
              pendingLookupRef.current = null;
              if (current()) mediaItemRef.current = itemId;
            });
          };
          seekOwnerRef.current = { itemId, gen };
          pendingLookupRef.current = lookup;
          lookup();
        } else {
          restart();
        }
        return;
      }
      try {
        video.currentTime = Math.max(0, target - baseSeconds);
        mediaItemRef.current = itemId;
      } catch { /* ignore */ }
      setCurrentTime(target);
      setEnded(false);
      return;
    }
    try {
      video.currentTime = target;
    } catch { /* ignore */ }
    setCurrentTime(target);
    setEnded(false);
  }, [duration]);

  const skip = useCallback((deltaSeconds: number) => {
    const video = videoRef.current;
    if (!video || phaseRef.current !== "ready") return;
    const current = Number.isFinite(video.currentTime) ? streamBaseRef.current + video.currentTime : currentTime;
    seekTo(current + deltaSeconds);
  }, [currentTime, seekTo]);
  skipRef.current = skip;

  // ---- Restored legacy player features: subtitles, volume, loop, fullscreen,
  // web fullscreen, picture-in-picture, seek preview, touch gestures and
  // long-press 2x speed. V2 progress saving and compat playback stay upstream. ----

  const applyHud = useCallback((label: string, autoHide: boolean) => {
    if (hudTimerRef.current !== null) {
      window.clearTimeout(hudTimerRef.current);
      hudTimerRef.current = null;
    }
    setGestureHud(label);
    if (autoHide) {
      hudTimerRef.current = window.setTimeout(() => {
        hudTimerRef.current = null;
        setGestureHud(null);
      }, 700);
    }
  }, []);

  const clearLongPressTimer = useCallback(() => {
    if (longPressTimerRef.current !== null) {
      window.clearTimeout(longPressTimerRef.current);
      longPressTimerRef.current = null;
    }
  }, []);

  // Apply volume/mute/loop whenever the media element (re)mounts or changes.
  useEffect(() => {
    const video = videoRef.current;
    if (!video) return;
    video.muted = muted;
    video.volume = volume;
    video.loop = loop;
  }, [muted, volume, loop, src, phase]);

  // Restore remembered playback preferences when the player opens or the
  // signed-in account changes. Storage is device-local and per-account; when
  // signed out the defaults apply and nothing is read from another account.
  const prefsUserId = watch.userId;
  useEffect(() => {
    if (!open) return;
    const prefs = getWatchSnapshot(prefsUserId).prefs;
    const restoredSpeed = prefs.speed as PlaybackSpeed;
    speedRef.current = restoredSpeed;
    setSpeed(restoredSpeed);
    volumeRef.current = prefs.volume;
    mutedRef.current = prefs.muted;
    setVolume(prefs.volume);
    setMuted(prefs.muted);
    autoNextRef.current = prefs.autoNext;
    setAutoNext(prefs.autoNext);
    subtitlePrefRef.current = prefs.subtitle;
    subtitleAutoKeyRef.current = "";
    autoAdvanceKeyRef.current = "";
    setWatchNotice("");
    const video = videoRef.current;
    if (video) {
      video.playbackRate = restoredSpeed;
      video.volume = prefs.volume;
      video.muted = prefs.muted;
    }
  }, [open, prefsUserId]);

  useEffect(() => {
    const onFullscreenChange = () => {
      const doc = document as Document & { webkitFullscreenElement?: Element | null };
      setIsFullscreen(Boolean(document.fullscreenElement ?? doc.webkitFullscreenElement ?? null));
    };
    document.addEventListener("fullscreenchange", onFullscreenChange);
    document.addEventListener("webkitfullscreenchange", onFullscreenChange);
    return () => {
      document.removeEventListener("fullscreenchange", onFullscreenChange);
      document.removeEventListener("webkitfullscreenchange", onFullscreenChange);
    };
  }, []);

  useEffect(() => {
    if (!open || phase !== "ready") return;
    const video = videoRef.current;
    if (!video) return;
    const onEnter = () => setPipActive(true);
    const onLeave = () => setPipActive(false);
    video.addEventListener("enterpictureinpicture", onEnter);
    video.addEventListener("leavepictureinpicture", onLeave);
    return () => {
      video.removeEventListener("enterpictureinpicture", onEnter);
      video.removeEventListener("leavepictureinpicture", onLeave);
    };
  }, [open, phase]);

  // Subtitles are loaded per episode (best effort; empty when unavailable).
  // Never request until the episode list belongs to this work and actually
  // contains the active item; late responses for an old pair are discarded.
  useEffect(() => {
    const ready = Boolean(
      open
      && work
      && work.workId === workId
      && currentItemId
      && work.episodes.some((episode) => episode.itemId === currentItemId)
      && currentItemRef.current === currentItemId,
    );
    if (!ready) {
      subtitleReqRef.current += 1;
      setSubtitles([]);
      setSubtitlesForItem("");
      return;
    }
    let cancelled = false;
    const requestId = ++subtitleReqRef.current;
    const targetWorkId = workId;
    const targetItemId = currentItemId;
    setSubtitles([]);
    setSubtitleIndex(null);
    setSubtitleTrackUrl("");
    setSubtitleNotice("");
    setSubtitleMenuOpen(false);
    setSubtitlesForItem("");
    subtitleAutoKeyRef.current = "";
    client.v2.videoSubtitles(targetWorkId, targetItemId).then(
      (list) => {
        if (cancelled || subtitleReqRef.current !== requestId) return;
        if (workIdRef.current !== targetWorkId || currentItemRef.current !== targetItemId) return;
        setSubtitles(Array.isArray(list) ? list : []);
        setSubtitlesForItem(targetItemId);
      },
      () => {
        if (cancelled || subtitleReqRef.current !== requestId) return;
        if (workIdRef.current !== targetWorkId || currentItemRef.current !== targetItemId) return;
        setSubtitles([]);
        setSubtitlesForItem(targetItemId);
      },
    );
    return () => {
      cancelled = true;
    };
  }, [open, workId, currentItemId, work?.workId]);

  // Re-apply a remembered playable subtitle (matched by language / format)
  // once per episode; the stored preference never contains a subtitle URL.
  useEffect(() => {
    if (!open || !currentItemId || !subtitlesForItem || subtitlesForItem !== currentItemId) return;
    if (!subtitles.length) return;
    if (subtitleAutoKeyRef.current === currentItemId) return;
    subtitleAutoKeyRef.current = currentItemId;
    const pref = subtitlePrefRef.current;
    if (!pref) return;
    const index = pickPreferredSubtitleIndex(subtitles, pref);
    if (index >= 0) void selectSubtitleRef.current(index);
  }, [open, currentItemId, subtitles, subtitlesForItem]);

  useEffect(() => {
    const video = videoRef.current;
    if (!video || !video.textTracks) return;
    for (let i = 0; i < video.textTracks.length; i += 1) {
      video.textTracks[i].mode = subtitleTrackUrl ? "showing" : "disabled";
    }
  }, [subtitleTrackUrl, src, phase]);

  useEffect(() => {
    return () => {
      if (subtitleTrackUrl.startsWith("blob:") && typeof URL.revokeObjectURL === "function") {
        URL.revokeObjectURL(subtitleTrackUrl);
      }
    };
  }, [subtitleTrackUrl]);

  useEffect(() => {
    if (!resumeNote || !playing) return;
    const timeout = window.setTimeout(() => setResumeNote(""), 3000);
    return () => window.clearTimeout(timeout);
  }, [resumeNote, playing]);

  const closeMore = useCallback(() => {
    setSubtitleMenuOpen(false);
    setTimerMenuOpen(false);
    setMoreOpen(false);
  }, []);

  useEffect(() => {
    if (!moreOpen) return;
    const outside = (event: PointerEvent) => {
      if (!moreRef.current?.contains(event.target as Node)) closeMore();
    };
    document.addEventListener("pointerdown", outside);
    return () => document.removeEventListener("pointerdown", outside);
  }, [moreOpen, closeMore]);

  useLayoutEffect(() => {
    if (fullscreen) {
      fullscreenTrigger.current = document.getElementById(webFullscreen ? "player-more-btn" : "player-fullscreen-btn");
      innerRef.current?.focus({ preventScroll: true });
    } else if (fullscreenTrigger.current) {
      setPanelOpen(false);
      closeMore();
      fullscreenTrigger.current.focus({ preventScroll: true });
      fullscreenTrigger.current = null;
    }
  }, [fullscreen, webFullscreen, closeMore]);

  useEffect(() => {
    const inner = innerRef.current;
    if (!inner || !fullscreen || !playing || panelOpen || moreOpen || dragTime !== null) return;
    let timeout: number;
    const wake = () => {
      delete inner.dataset.idle;
      window.clearTimeout(timeout);
      timeout = window.setTimeout(() => { inner.dataset.idle = "true"; }, 2500);
    };
    wake();
    inner.addEventListener("pointermove", wake);
    inner.addEventListener("pointerdown", wake);
    inner.addEventListener("focusin", wake);
    window.addEventListener("keydown", wake, true);
    return () => {
      delete inner.dataset.idle;
      window.clearTimeout(timeout);
      inner.removeEventListener("pointermove", wake);
      inner.removeEventListener("pointerdown", wake);
      inner.removeEventListener("focusin", wake);
      window.removeEventListener("keydown", wake, true);
    };
  }, [fullscreen, playing, panelOpen, moreOpen, dragTime]);

  useLayoutEffect(() => {
    if (panelOpen && fullscreen) document.getElementById("player-tab-episodes")?.focus({ preventScroll: true });
  }, [panelOpen, fullscreen]);

  const closePanel = useCallback(() => {
    setPanelOpen(false);
    document.getElementById("player-panel-toggle")?.focus({ preventScroll: true });
  }, []);

  // Handle the innermost surface before the dialog's document capture listener.
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      if (!event.repeat && !moreOpen && !webFullscreen && !isFullscreen && !timerMenuOpen && !subtitleMenuOpen) return;
      event.preventDefault();
      event.stopPropagation();
      if (event.repeat) return;
      if (timerMenuOpen || subtitleMenuOpen) {
        document.getElementById(timerMenuOpen ? "player-timer-btn" : "player-subtitle-btn")?.focus();
        setTimerMenuOpen(false);
        setSubtitleMenuOpen(false);
      } else if (moreOpen) {
        closeMore();
        document.getElementById("player-more-btn")?.focus();
      } else if (panelOpen) closePanel();
      else if (isFullscreen) toggleFullscreen();
      else setWebFullscreen(false);
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [open, moreOpen, timerMenuOpen, subtitleMenuOpen, webFullscreen, isFullscreen, closeMore, panelOpen, closePanel]);

  useEffect(() => {
    return () => {
      if (hudTimerRef.current !== null) window.clearTimeout(hudTimerRef.current);
      if (longPressTimerRef.current !== null) window.clearTimeout(longPressTimerRef.current);
    };
  }, []);

  // Sync the seek-preview frame with the hovered ratio.
  useEffect(() => {
    const preview = seekPreviewRef.current;
    if (!preview || !seekHover || durationRef.current <= 0) return;
    const target = seekHover.ratio * durationRef.current;
    preview.dataset.pendingTime = String(target);
    if (preview.readyState >= 1) {
      try {
        preview.currentTime = target;
      } catch { /* metadata not ready yet */ }
    }
  }, [seekHover, src]);

  const selectSubtitle = useCallback(async (index: number | null, options?: { persist?: boolean }) => {
    const persist = options?.persist !== false;
    subtitleReqRef.current += 1;
    const reqId = subtitleReqRef.current;
    setSubtitleIndex(index);
    setSubtitleMenuOpen(false);
    setSubtitleNotice("");
    setSubtitleTrackUrl("");
    if (index === null) {
      if (persist) {
        subtitlePrefRef.current = null;
        watchRef.current?.updatePrefs({ subtitle: null });
      }
      return;
    }
    const sub = subtitles[index];
    if (!sub) return;
    if (!subtitleExtPlayable(sub.ext)) {
      setSubtitleNotice("当前网页播放器仅支持 VTT / SRT 字幕");
      return;
    }
    if (persist) {
      const nextPref = subtitlePreferenceFromTrack(sub);
      subtitlePrefRef.current = nextPref;
      watchRef.current?.updatePrefs({ subtitle: nextPref });
    }
    try {
      const response = await fetch(sub.url, { credentials: "include", cache: "no-store" });
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      let text = await response.text();
      if (subtitleReqRef.current !== reqId) return;
      if (sub.ext.trim().toLowerCase() === "srt") text = srtToVtt(text);
      let url: string;
      if (typeof URL !== "undefined" && typeof URL.createObjectURL === "function" && typeof Blob !== "undefined") {
        url = URL.createObjectURL(new Blob([text], { type: "text/vtt" }));
      } else {
        url = `data:text/vtt;charset=utf-8,${encodeURIComponent(text)}`;
      }
      setSubtitleTrackUrl(url);
    } catch {
      if (subtitleReqRef.current === reqId) setSubtitleNotice("字幕加载失败，请稍后重试");
    }
  }, [subtitles]);
  selectSubtitleRef.current = selectSubtitle;

  const toggleMute = () => {
    const next = !mutedRef.current;
    mutedRef.current = next;
    setMuted(next);
    let nextVolume = volumeRef.current;
    if (!next && nextVolume === 0) {
      nextVolume = 0.8;
      volumeRef.current = nextVolume;
      setVolume(nextVolume);
    }
    watchRef.current?.updatePrefs({ muted: next, volume: nextVolume });
  };

  const changeVolume = (value: number) => {
    const next = Math.max(0, Math.min(1, Number.isFinite(value) ? value : 0));
    volumeRef.current = next;
    mutedRef.current = next === 0;
    setVolume(next);
    setMuted(next === 0);
    watchRef.current?.updatePrefs({ volume: next, muted: next === 0 });
  };

  const toggleLoop = () => setLoop((value) => !value);

  const toggleFullscreen = () => {
    const doc = document as Document & {
      webkitFullscreenElement?: Element | null;
      webkitExitFullscreen?: () => Promise<void> | void;
      webkitFullscreenEnabled?: boolean;
    };
    const active = document.fullscreenElement ?? doc.webkitFullscreenElement ?? null;
    if (active) {
      const exit = document.exitFullscreen ?? doc.webkitExitFullscreen;
      if (exit) void Promise.resolve(exit.call(document)).catch(() => {});
      return;
    }
    const target = (innerRef.current ?? stageRef.current) as (HTMLElement & {
      webkitRequestFullscreen?: () => Promise<void> | void;
    }) | null;
    if (!target) return;
    const request = target.requestFullscreen ?? target.webkitRequestFullscreen;
    if (!request) {
      setStatusText("当前浏览器不支持全屏");
      return;
    }
    try {
      const result = request.call(target) as Promise<void> | void;
      if (result && typeof result.catch === "function") {
        result.catch(() => setStatusText("当前浏览器不支持全屏"));
      }
    } catch {
      setStatusText("当前浏览器不支持全屏");
    }
  };

  const exitFullscreen = () => {
    if (isFullscreen) toggleFullscreen();
    else setWebFullscreen(false);
  };

  const togglePictureInPicture = () => {
    const video = videoRef.current as (HTMLVideoElement & { requestPictureInPicture?: () => Promise<unknown> }) | null;
    const doc = document as Document & {
      pictureInPictureElement?: Element | null;
      exitPictureInPicture?: () => Promise<void>;
    };
    if (doc.pictureInPictureElement) {
      void Promise.resolve(doc.exitPictureInPicture?.()).catch(() => {});
      return;
    }
    if (!video || typeof video.requestPictureInPicture !== "function") {
      setStatusText("当前浏览器不支持画中画");
      return;
    }
    try {
      void Promise.resolve(video.requestPictureInPicture()).catch(() => setStatusText("画中画启动失败"));
    } catch {
      setStatusText("画中画启动失败");
    }
  };

  const handleSeekHoverMove = (event: ReactMouseEvent<HTMLDivElement>) => {
    if (phaseRef.current !== "ready" || durationRef.current <= 0) return;
    const rect = event.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    const ratio = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
    const x = Math.min(Math.max(event.clientX - rect.left, 40), rect.width - 40);
    setSeekHover({ ratio, x, time: ratio * durationRef.current });
  };

  const handleStagePointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (phaseRef.current !== "ready") return;
    if (event.pointerType !== "touch" && event.pointerType !== "pen") return;
    const target = event.target as HTMLElement | null;
    if (target && typeof target.closest === "function" && target.closest("#player-controls, button")) return;
    const stage = stageRef.current;
    if (!stage) return;
    const rect = stage.getBoundingClientRect();
    const video = videoRef.current;
    gestureRef.current = {
      pointerId: event.pointerId ?? 0,
      mode: "pending",
      startX: event.clientX,
      startY: event.clientY,
      width: Math.max(rect.width, 1),
      startPosition: video && Number.isFinite(video.currentTime) ? streamBaseRef.current + video.currentTime : currentTime,
      startVolume: volume,
      startBrightness: brightness,
      targetTime: video && Number.isFinite(video.currentTime) ? streamBaseRef.current + video.currentTime : currentTime,
    };
    clearLongPressTimer();
    longPressTimerRef.current = window.setTimeout(() => {
      longPressTimerRef.current = null;
      const gesture = gestureRef.current;
      if (!gesture || gesture.mode !== "pending") return;
      gesture.mode = "longpress";
      const media = videoRef.current;
      if (media) media.playbackRate = 2;
      setGestureHud("2x 长按倍速中");
    }, 500);
  };

  const handleStagePointerMove = (event: ReactPointerEvent<HTMLDivElement>) => {
    const gesture = gestureRef.current;
    if (!gesture || (event.pointerId ?? 0) !== gesture.pointerId) return;
    if (gesture.mode === "longpress") return;
    const dx = event.clientX - gesture.startX;
    const dy = event.clientY - gesture.startY;
    if (gesture.mode === "pending") {
      if (Math.hypot(dx, dy) < 12) return;
      clearLongPressTimer();
      if (Math.abs(dx) >= Math.abs(dy)) {
        gesture.mode = "seek";
      } else {
        gesture.mode = gesture.startX < gesture.width / 2 ? "brightness" : "volume";
      }
    }
    if (gesture.mode === "seek") {
      const total = durationRef.current > 0 ? durationRef.current : 60;
      const delta = (dx / gesture.width) * Math.max(total, 30);
      const target = clampPlaybackTime(gesture.startPosition + delta, total);
      gesture.targetTime = target;
      const sign = delta >= 0 ? "+" : "-";
      applyHud(`快进/快退 ${sign}${formatPlaybackTime(Math.abs(delta))} · ${formatPlaybackTime(target)}`, false);
    } else if (gesture.mode === "brightness") {
      const next = Math.max(0.3, Math.min(1.6, gesture.startBrightness - dy / 200));
      setBrightness(next);
      applyHud(`亮度 ${Math.round(next * 100)}%`, false);
    } else if (gesture.mode === "volume") {
      const next = Math.max(0, Math.min(1, gesture.startVolume - dy / 200));
      volumeRef.current = next;
      mutedRef.current = next === 0;
      setVolume(next);
      setMuted(next === 0);
      const media = videoRef.current;
      if (media) {
        media.volume = next;
        media.muted = next === 0;
      }
      applyHud(`音量 ${Math.round(next * 100)}%`, false);
    }
  };

  const finishStageGesture = (event: ReactPointerEvent<HTMLDivElement>, cancelled = false) => {
    const gesture = gestureRef.current;
    if (!gesture) return;
    if ((event.pointerId ?? 0) !== gesture.pointerId) return;
    gestureRef.current = null;
    clearLongPressTimer();
    if (gesture.mode === "longpress") {
      const media = videoRef.current;
      if (media) media.playbackRate = speedRef.current;
      applyHud("已恢复原速", true);
      suppressClickRef.current = true;
      window.setTimeout(() => {
        suppressClickRef.current = false;
      }, 350);
      return;
    }
    if (gesture.mode === "seek") {
      if (!cancelled) seekTo(gesture.targetTime, true);
      suppressClickRef.current = true;
      window.setTimeout(() => {
        suppressClickRef.current = false;
      }, 350);
    }
    if (gesture.mode === "volume" && !cancelled) {
      watchRef.current?.updatePrefs({ volume: volumeRef.current, muted: mutedRef.current });
    }
    if (hudTimerRef.current !== null) window.clearTimeout(hudTimerRef.current);
    hudTimerRef.current = window.setTimeout(() => {
      hudTimerRef.current = null;
      setGestureHud(null);
    }, 450);
  };

  const switchEpisode = useCallback((itemId: string) => {
    if (!itemId || itemId === currentItemRef.current) return;
    if (autoAdvanceTimerRef.current !== null) {
      window.clearTimeout(autoAdvanceTimerRef.current);
      autoAdvanceTimerRef.current = null;
    }
    saveCurrentRef.current(false);
    switchingRef.current = true;
    stopReasonRef.current = null;
    const video = videoRef.current;
    if (video) {
      try {
        video.pause();
      } catch { /* ignore */ }
    }
    setTimerMode("off");
    timerModeRef.current = "off";
    setTimerRemaining(0);
    timerRemainingRef.current = 0;
    setTimerMenuOpen(false);
    currentItemRef.current = itemId;
    setCurrentItemId(itemId);
    setPlayerTab("episodes");
    autoAdvanceKeyRef.current = "";
    setWatchNotice("");
    onEpisodeChangeRef.current?.(itemId);
    void recordHistoryRef.current({ workId: workIdRef.current, kind: "video", itemId });
    window.setTimeout(() => {
      switchingRef.current = false;
    }, 250);
  }, []);

  const leavePlayer = useCallback((returnBack: boolean) => {
    if (closingRef.current) return;
    closingRef.current = true;
    loadGenRef.current += 1;
    if (autoAdvanceTimerRef.current !== null) {
      window.clearTimeout(autoAdvanceTimerRef.current);
      autoAdvanceTimerRef.current = null;
    }
    const itemId = currentItemRef.current;
    const sameMedia = mediaItemRef.current === itemId;
    const video = sameMedia ? videoRef.current : null;
    saveCurrentRef.current(true);
    try {
      video?.pause();
    } catch { /* ignore */ }
    stopHls(true, true);
    if (returnBack) onCloseRef.current();
  }, [stopHls]);
  const handleClose = useCallback(() => leavePlayer(true), [leavePlayer]);

  // Keyboard shortcuts: arrows seek, space toggles playback; native inputs and
  // buttons keep their own keyboard behavior.
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.altKey || event.ctrlKey || event.metaKey) return;
      const target = event.target as HTMLElement | null;
      if (target?.closest("[role=tablist], #player-more-panel")) return;
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA" || target.tagName === "SELECT" || target.isContentEditable)) return;
      if (event.key === "ArrowLeft") {
        event.preventDefault();
        skipRef.current(-SEEK_STEP_SECONDS);
      } else if (event.key === "ArrowRight") {
        event.preventDefault();
        skipRef.current(SEEK_STEP_SECONDS);
      } else if (event.key === " " || event.key === "Spacebar") {
        if (target && (target.tagName === "BUTTON" || target.tagName === "A")) return;
        event.preventDefault();
        togglePlayRef.current();
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [open]);

  // Flush progress on refresh, tab hide and unexpected unmount.
  useEffect(() => {
    if (!open) return;
    const flush = () => {
      if (!closingRef.current) saveCurrentRef.current(true);
    };
    const onVisibility = () => {
      if (document.visibilityState === "hidden") flush();
    };
    const pauseIntent = () => {
      const itemId = currentItemRef.current;
      const video = videoRef.current;
      const seek = seekOwnerRef.current;
      const seeking = seek?.itemId === itemId && seek.gen === loadGenRef.current;
      // HEAD still has a live element. During prepare the detached element is
      // always paused, so consult the intent carried into this load instead.
      const paused = mediaItemRef.current === itemId || (seeking && pendingLookupRef.current)
        ? video?.paused && !video.ended
        : seeking && !autoplayPendingRef.current;
      const userId = workUserRef.current;
      return !closingRef.current && itemId && paused
        && userId === watchRef.current.userId && workIdRef.current === propWorkIdRef.current
        ? { userId, workId: workIdRef.current, itemId }
        : undefined;
    };
    // During pagehide Chromium may already have snapshotted the old entry.
    const beforeUnload = () => {
      const intent = pauseIntent();
      if (intent?.userId || window.history.state?.videoPause) setEntryPause(intent);
      flush();
    };
    const onPageHide = (event: PageTransitionEvent) => {
      pausedOnHide = event.persisted ? pauseIntent() : undefined;
      // Release the transcode slot even if the browser freezes this document.
      leavePlayer(false);
    };
    window.addEventListener("pagehide", onPageHide);
    window.addEventListener("beforeunload", beforeUnload);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.removeEventListener("pagehide", onPageHide);
      window.removeEventListener("beforeunload", beforeUnload);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [open, leavePlayer]);

  useEffect(() => {
    return () => {
      if (autoAdvanceTimerRef.current !== null) {
        window.clearTimeout(autoAdvanceTimerRef.current);
        autoAdvanceTimerRef.current = null;
      }
      // Invalidate the session so any late response cannot setState on the
      // unmounted player, while the keepalive write still lands.
      workEpochRef.current += 1;
      loadGenRef.current += 1;
      stopHlsRef.current?.(true, true);
    };
  }, []);

  const handleLoadedMetadata = () => {
    if (closingRef.current) return;
    const video = videoRef.current;
    if (!video || (restartingRef.current && !hlsActiveRef.current)) return;
    const gen = loadGenRef.current;
    const hls = hlsActiveRef.current;
    const baseSeconds = streamBaseRef.current;
    const mediaSeconds = Number.isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
    const durationSeconds = hls
      ? fullHlsDuration(baseSeconds, mediaSeconds, streamDurationMsRef.current)
      : mediaSeconds;
    if (durationSeconds > 0) setDuration(durationSeconds);
    const srcKey = hls ? `hls:${gen}:${hlsUrlRef.current}:${baseSeconds}` : `${gen}:${src}`;
    if (loadedSrcRef.current !== srcKey) {
      loadedSrcRef.current = srcKey;
      mediaItemRef.current = currentItemRef.current;
      switchingRef.current = false;
      const targetSeconds = resumeTargetMsRef.current / 1000;
      if (hls) {
        const jump = seekJumpRef.current;
        seekJumpRef.current = false;
        const mediaTarget = targetSeconds - baseSeconds;
        const canSeekLocal = mediaTarget > 0.4 && (mediaSeconds <= 0 || mediaTarget < mediaSeconds - 0.2);
        if (canSeekLocal) {
          try {
            video.currentTime = mediaTarget;
          } catch { /* ignore */ }
        }
        setCurrentTime(canSeekLocal ? targetSeconds : baseSeconds);
        if (!jump && targetSeconds > 0.5) {
          setResumeNote(`已从 ${formatPlaybackTime(targetSeconds)} 继续播放`);
        } else {
          setResumeNote("");
        }
      } else if (targetSeconds > 0 && (durationSeconds <= 0 || targetSeconds < durationSeconds - 0.5)) {
        try {
          video.currentTime = durationSeconds > 0 ? Math.min(targetSeconds, Math.max(0, durationSeconds - 0.2)) : targetSeconds;
        } catch { /* ignore */ }
        setCurrentTime(targetSeconds);
        setResumeNote(`已从 ${formatPlaybackTime(targetSeconds)} 继续播放`);
      } else {
        setResumeNote("");
      }
    }
    video.playbackRate = speedRef.current;
    if (autoplayTriedRef.current !== srcKey) {
      if (!autoplayPendingRef.current) {
        autoplayTriedRef.current = srcKey;
        setAutoplayBlocked(false);
        setPlaying(false);
        setStatusText("已暂停");
        return;
      }
      autoplayTriedRef.current = srcKey;
      attemptPlay(video, gen);
    }
  };

  const handleVideoError = () => {
    if (closingRef.current) return;
    const gen = loadGenRef.current;
    if (hlsActiveRef.current) {
      degradeHlsRef.current(gen);
      return;
    }
    if (sourceModeRef.current === "original" && compatTriedRef.current !== gen) {
      const itemId = currentItemRef.current;
      if (itemId) void startCompatRef.current(gen, itemId);
      return;
    }
    if (sourceModeRef.current === "compat") {
      showFallback(gen, "兼容副本播放失败，文件可能已损坏或格式不受支持");
    }
  };

  const handleTimeUpdate = () => {
    const video = videoRef.current;
    if (!video || !mediaItemRef.current) return;
    const hls = hlsActiveRef.current;
    const baseSeconds = streamBaseRef.current;
    const nextTime = baseSeconds + (Number.isFinite(video.currentTime) ? video.currentTime : 0);
    setCurrentTime(nextTime);
    const mediaSeconds = Number.isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
    const durationSeconds = hls
      ? fullHlsDuration(baseSeconds, mediaSeconds, streamDurationMsRef.current)
      : mediaSeconds;
    if (durationSeconds > 0) {
      setDuration((previous) => (Math.abs(previous - durationSeconds) > 0.25 ? durationSeconds : previous));
    }
    const itemId = currentItemRef.current;
    if (!itemId || mediaItemRef.current !== itemId || video.paused || video.ended) return;
    const durationMs = knownPlaybackDurationMs(video, streamDurationMsRef.current, baseSeconds, hls);
    const positionMs = Math.round(nextTime * 1000);
    if (durationMs > 0 && positionMs < durationMs - 1000 && Math.abs(positionMs - lastPeriodicSaveMsRef.current) >= PROGRESS_SAVE_STEP_MS) {
      recordProgressRef.current(itemId, positionMs, durationMs, false, false);
    }
  };

  const handleSeeked = () => {
    const video = videoRef.current;
    if (!video || !mediaItemRef.current) return;
    const baseSeconds = streamBaseRef.current;
    const nextTime = baseSeconds + (Number.isFinite(video.currentTime) ? video.currentTime : 0);
    setCurrentTime(nextTime);
    const itemId = currentItemRef.current;
    if (!itemId || mediaItemRef.current !== itemId) return;
    const fallbackMs = Math.max(progressMapRef.current.get(itemId)?.durationMs ?? 0, streamDurationMsRef.current);
    const durationMs = knownPlaybackDurationMs(video, fallbackMs, baseSeconds, hlsActiveRef.current);
    if (durationMs > 0) {
      recordProgressRef.current(itemId, Math.round(nextTime * 1000), durationMs, false, false);
    }
  };

  const toggleAutoNext = () => {
    const next = !autoNextRef.current;
    autoNextRef.current = next;
    setAutoNext(next);
    watchRef.current?.updatePrefs({ autoNext: next });
    setWatchNotice(next ? "连播已开启" : "已停止连播");
  };

  // Plays one queue entry: an episode of the current work switches in place,
  // any other work goes through the parent's authenticated opener.
  const openQueueEntry = async (entry: WatchEntry): Promise<boolean> => {
    const currentEntry: WatchEntry = { workId: workIdRef.current, itemId: currentItemRef.current };
    if (sameWatchEntry(entry, currentEntry)) return true;
    if (entry.workId === workIdRef.current) {
      const known = episodesRef.current.find((episode) => episode.itemId === entry.itemId);
      if (known) {
        switchEpisode(known.itemId);
        return true;
      }
    }
    if (autoAdvanceTimerRef.current !== null) {
      window.clearTimeout(autoAdvanceTimerRef.current);
      autoAdvanceTimerRef.current = null;
    }
    const opener = onOpenQueuedEntryRef.current;
    if (!opener) return false;
    try {
      return await opener(entry);
    } catch {
      return false;
    }
  };

  // Auto-advance at episode end: picks the next queued entry after the current
  // one (or the queue head when the current item is not queued), skipping
  // unavailable entries in a single bounded pass. Never wraps or loops.
  const advanceToQueue = async () => {
    if (!openRef.current || closingRef.current || !autoNextRef.current) return;
    const entry: WatchEntry = { workId: workIdRef.current, itemId: currentItemRef.current };
    if (!entry.itemId) return;
    const queue = getWatchSnapshot(watchRef.current?.userId ?? null).queue;
    if (!queue.length) return;
    const candidates = queueCandidatesAfter(queue, entry);
    if (!candidates.length) {
      setWatchNotice("播放队列已播完，已停止连播");
      return;
    }
    const guardKey = `${entryKey(entry)}:${candidates.map(entryKey).join("|")}`;
    if (autoAdvanceKeyRef.current === guardKey) return;
    autoAdvanceKeyRef.current = guardKey;
    for (const candidate of candidates) {
      if (sameWatchEntry(candidate, entry)) continue;
      if (candidate.workId === workIdRef.current) {
        const known = episodesRef.current.find((episode) => episode.itemId === candidate.itemId);
        if (known) {
          switchEpisode(known.itemId);
          return;
        }
      }
      const opener = onOpenQueuedEntryRef.current;
      if (!opener) continue;
      let opened = false;
      try {
        opened = await opener(candidate);
      } catch {
        opened = false;
      }
      if (opened) return;
    }
    setWatchNotice("队列下一条暂不可用，已停止连播");
  };
  advanceToQueueRef.current = advanceToQueue;

  const openQueueEntryFromList = async (entry: WatchEntry) => {
    const opened = await openQueueEntry(entry);
    if (!opened) setWatchNotice("该条目暂不可用（可能已隐藏或无权限）");
  };

  const toggleCurrentWatchLater = () => {
    const entry: WatchEntry | null = currentItemRef.current
      ? { workId: workIdRef.current, itemId: currentItemRef.current }
      : null;
    if (!entry) return;
    const result = watchRef.current?.toggleWatchLater(entry);
    setWatchNotice(result
      ? result.added ? "已加入稍后观看（仅保存在本设备当前账号）" : "已移出稍后观看"
      : "当前账号未就绪，未保存到本设备");
  };

  const toggleCurrentQueue = () => {
    const entry: WatchEntry | null = currentItemRef.current
      ? { workId: workIdRef.current, itemId: currentItemRef.current }
      : null;
    if (!entry) return;
    const result = watchRef.current?.toggleQueue(entry);
    setWatchNotice(result
      ? result.added ? "已加入播放队列（仅保存在本设备当前账号）" : "已移出播放队列"
      : "当前账号未就绪，未保存到本设备");
  };

  const handleEnded = () => {
    const itemId = currentItemRef.current;
    if (!itemId || mediaItemRef.current !== itemId) return;
    setPlaying(false);
    playingRef.current = false;
    setResumeNote("");
    setEnded(true);
    setAutoplayBlocked(false);
    stopReasonRef.current = "ended";
    const video = videoRef.current;
    const fallbackMs = Math.max(progressMapRef.current.get(itemId)?.durationMs ?? 0, streamDurationMsRef.current);
    const durationMs = knownPlaybackDurationMs(video, fallbackMs, streamBaseRef.current, hlsActiveRef.current);
    if (durationMs > 0) {
      recordProgressRef.current(itemId, durationMs, durationMs, true, false);
    }
    if (timerModeRef.current === "episode") {
      setTimerMode("off");
      timerModeRef.current = "off";
      setTimerRemaining(0);
      timerRemainingRef.current = 0;
      setStatusText("定时结束：本集已播完");
    } else {
      setStatusText("本集已播完");
      if (autoNextRef.current) {
        if (autoAdvanceTimerRef.current !== null) {
          window.clearTimeout(autoAdvanceTimerRef.current);
        }
        autoAdvanceTimerRef.current = window.setTimeout(() => {
          autoAdvanceTimerRef.current = null;
          void advanceToQueueRef.current();
        }, 0);
      }
    }
  };

  const handlePause = () => {
    setPlaying(false);
    playingRef.current = false;
    if (closingRef.current || switchingRef.current || phaseRef.current === "error") return;
    if (stopReasonRef.current === "timer") {
      setStatusText("定时结束，已暂停播放");
      return;
    }
    const video = videoRef.current;
    if (video?.ended) return;
    setStatusText("已暂停");
    saveCurrentRef.current(false);
  };

  const handlePlaying = () => {
    autoplayPendingRef.current = true;
    setPlaying(true);
    playingRef.current = true;
    setAutoplayBlocked(false);
    setEnded(false);
    stopReasonRef.current = null;
    switchingRef.current = false;
    autoAdvanceKeyRef.current = "";
    setTimerMenuOpen(false);
    setStatusText(hlsActiveRef.current
      ? `正在播放（${streamLabelRef.current || "自适应播放"}）`
      : sourceModeRef.current === "compat" ? "正在播放兼容副本" : "正在播放");
    prefetchNextRef.current();
  };

  const cycleSpeed = () => {
    const next = nextPlaybackSpeed(speedRef.current);
    speedRef.current = next;
    setSpeed(next);
    const video = videoRef.current;
    if (video) video.playbackRate = next;
    watchRef.current?.updatePrefs({ speed: next });
  };

  const selectTimer = (mode: SleepTimerMode) => {
    setTimerMenuOpen(false);
    setTimerMode(mode);
    timerModeRef.current = mode;
    if (typeof mode === "number") {
      const ms = mode * 60_000;
      timerRemainingRef.current = ms;
      setTimerRemaining(ms);
    } else {
      timerRemainingRef.current = 0;
      setTimerRemaining(0);
    }
  };

  const retry = () => {
    if (workError) {
      setReloadNonce((value) => value + 1);
      return;
    }
    if (currentItemRef.current) {
      startLoad(currentItemRef.current, true);
    }
  };

  // Player tabs always open on the episode list for the current work.
  useEffect(() => {
    if (open) setPlayerTab("episodes");
  }, [open, workId]);

  // Reposition on episode and viewport changes, never on time updates or scroll.
  const episodeCountForScroll = work && work.workId === workId ? work.episodes.length : 0;
  useLayoutEffect(() => {
    if (!open || playerTab !== "episodes") return;
    const container = playerScrollRef.current;
    const playlist = playlistRef.current;
    if (!container || !playlist) return;
    const active = playlist.querySelector<HTMLElement>(".v2-player__ep.is-active");
    if (!active) return;
    const centerEpisode = () => {
      const viewport = container.getBoundingClientRect();
      const row = active.getBoundingClientRect();
      if (!viewport.height || !row.height) return;
      container.scrollTop += row.top - viewport.top + (row.height - viewport.height) / 2;
    };
    centerEpisode();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(centerEpisode);
    observer.observe(container);
    return () => observer.disconnect();
  }, [open, workId, currentItemId, playerTab, episodeCountForScroll, webFullscreen, isFullscreen]);

  // Same-document Back unmounts the player without calling leavePlayer.
  // Capture the clock before React detaches the video ref and HLS cleanup
  // clears its logical offset. Explicit closes have already flushed it.
  useLayoutEffect(() => () => {
    if (!closingRef.current) saveCurrentRef.current(true);
  }, []);

  // Only render/list episodes that belong to the current work prop; during a
  // work change this stays empty until the new work's episode list arrives.
  const activeWork = work && work.workId === workId ? work : null;
  const episodes = activeWork?.episodes ?? [];
  const currentIndex = episodeIndexById(episodes, currentItemId);
  const currentEpisode = currentIndex >= 0 ? episodes[currentIndex] : null;
  const previousEpisode = adjacentEpisode(episodes, currentItemId, -1);
  const nextEpisode = adjacentEpisode(episodes, currentItemId, 1);
  const progressForEpisode = (episode: V2VideoEpisode) => progressMapRef.current.get(episode.itemId) ?? episode.progress;
  const stageError = workError ?? (phase === "error" ? fallbackMessage : "");
  const loadingStage = workLoading || phase === "loading" || phase === "idle";
  const showCenterButton = phase === "ready" && !loadingStage && !stageError && (!playing || autoplayBlocked || ended);
  const timerLabel = timerButtonLabel(timerMode, timerRemaining);
  const seekMax = duration > 0 ? duration : 0;
  const seekValue = seekMax > 0 ? Math.min(Math.max(currentTime, 0), seekMax) : 0;

  const headerTitle = activeWork?.title ?? workTitle;
  const epTitle = currentEpisode
    ? /^第\s*\d+\s*集/.test(currentEpisode.fileName)
      ? currentEpisode.fileName
      : episodeDisplayTitle(currentEpisode.fileName, currentIndex)
    : "正在读取选集…";
  const watchWorkId = work?.workId ?? workId;
  const currentWatchEntry: WatchEntry | null = currentItemId ? { workId: watchWorkId, itemId: currentItemId } : null;
  const currentInLater = inWatchLater(watch.snapshot.watchLater, currentWatchEntry);
  const currentInQueue = inQueue(watch.snapshot.queue, currentWatchEntry);
  const queueEntries = watch.snapshot.queue;
  const queueNext = currentWatchEntry
    ? nextQueueEntry(queueEntries, currentWatchEntry)
    : (queueEntries[0] ?? null);

  return (
    <V2Dialog standalone open={open} onClose={handleClose} className="v2-player" ariaLabel={`视频播放器：${headerTitle}`}>
      <div
        id="player-layer-inner"
        ref={innerRef}
        tabIndex={-1}
        data-fullscreen={fullscreen || undefined}
        className={`v2-player__inner${webFullscreen ? " is-web-fullscreen" : ""}`}
        data-web-fullscreen={webFullscreen ? "true" : undefined}
      >
        {fullscreen && (
          <div className="v2-player__floating">
            <button type="button" id="player-exit-fullscreen" className="v2-player__btn" onClick={exitFullscreen}>
              <Minimize size={16} aria-hidden="true" />退出全屏
            </button>
            <button type="button" id="player-panel-toggle" className="v2-player__btn" aria-expanded={panelOpen}
              aria-controls="player-side" onClick={() => {
                if (panelOpen) closePanel();
                else {
                  setPlayerTab("episodes");
                  setPanelOpen(true);
                }
              }}>
              {panelOpen ? <X size={16} aria-hidden="true" /> : <ListVideo size={16} aria-hidden="true" />}
              {panelOpen ? "收起" : "选集"}
            </button>
          </div>
        )}
        <header className="v2-player__top" data-panel-open={panelOpen || undefined}>
          <button type="button" id="player-close" className="v2-player__back" onClick={handleClose}>
            <ArrowLeft size={16} aria-hidden="true" /> {returnLabel ? "返回" + returnLabel : "退出播放"}
          </button>
          <div className="v2-player__title">
            <b title={headerTitle}>{headerTitle}</b>
            <span id="player-ep-title" title={epTitle}>{epTitle}</span>
          </div>
          <div className="v2-player__top-meta">
            {onViewWork && (
              <button type="button" id="player-view-work" className="v2-player__back" onClick={() => {
                leavePlayer(false);
                onViewWork();
              }}>查看作品</button>
            )}
            {onToggleWorkFavorite && (
              <button
                type="button"
                id="player-favorite-btn"
                className={`v2-player__fav${workFavorited ? " is-fav" : ""}`}
                aria-pressed={workFavorited}
                aria-label={workFavorited ? "取消收藏作品" : "收藏作品"}
                disabled={favoritePending}
                onClick={onToggleWorkFavorite}
              >
                <Heart size={15} fill={workFavorited ? "currentColor" : "none"} aria-hidden="true" />
                <span>{workFavorited ? "已收藏" : "收藏"}</span>
              </button>
            )}
            <button
              type="button"
              id="player-watch-later-btn"
              className={`v2-player__fav${currentInLater ? " is-fav" : ""}`}
              aria-pressed={currentInLater}
              aria-label={currentInLater ? "移出稍后观看（仅本设备当前账号）" : "加入稍后观看（仅本设备当前账号）"}
              title="稍后观看（仅本设备当前账号）"
              disabled={!currentWatchEntry}
              onClick={toggleCurrentWatchLater}
            >
              {currentInLater
                ? <BookmarkCheck size={15} aria-hidden="true" />
                : <Bookmark size={15} aria-hidden="true" />}
              <span>{currentInLater ? "已稍后看" : "稍后看"}</span>
            </button>
            <span id="player-ep-meta">
              {currentIndex >= 0 ? `第 ${currentIndex + 1} / ${episodes.length} 集` : ""}
            </span>
            <span
              id="player-source-badge"
              data-source={sourceMode}
              data-strategy={hlsStream?.strategy || undefined}
              title={hlsStream?.label || undefined}
            >
              {sourceMode === "compat" ? "兼容副本" : "原画"}
            </span>
          </div>
        </header>

        <div className="v2-player__body">
          <div
            id="player-stage"
            ref={stageRef}
            inert={fullscreen && panelOpen}
            className="v2-player__stage"
            data-phase={phase}
            data-source={sourceMode}
            data-web-fullscreen={webFullscreen ? "true" : undefined}
            onPointerDown={handleStagePointerDown}
            onPointerMove={handleStagePointerMove}
            onPointerUp={(event) => finishStageGesture(event, false)}
            onPointerCancel={(event) => finishStageGesture(event, true)}
          >
            <video
              ref={videoRef}
              id="player-video"
              className={`v2-player__video${phase === "ready" ? " is-ready" : ""}`}
              style={brightness !== 1 ? { filter: `brightness(${brightness})` } : undefined}
              src={src || undefined}
              playsInline
              preload="metadata"
              onPointerDown={(event) => { touchVideoRef.current = event.pointerType === "touch"; }}
              onClick={() => {
                if (suppressClickRef.current) {
                  suppressClickRef.current = false;
                  return;
                }
                // Tapping the picture reveals controls without pausing playback.
                if (fullscreen && touchVideoRef.current && playing) return;
                togglePlay();
              }}
              onLoadedMetadata={handleLoadedMetadata}
              onDurationChange={() => {
                const video = videoRef.current;
                if (!video) return;
                if (hlsActiveRef.current) {
                  const baseSeconds = streamBaseRef.current;
                  const mediaSeconds = Number.isFinite(video.duration) && video.duration > 0 ? video.duration : 0;
                  const full = fullHlsDuration(baseSeconds, mediaSeconds, streamDurationMsRef.current);
                  if (full > 0) setDuration(full);
                } else if (Number.isFinite(video.duration) && video.duration > 0) {
                  setDuration(video.duration);
                }
              }}
              onTimeUpdate={handleTimeUpdate}
              onPlaying={handlePlaying}
              onPause={handlePause}
              onEnded={handleEnded}
              onSeeked={handleSeeked}
              onError={handleVideoError}
              onWaiting={() => {
                if (phaseRef.current === "ready") {
                  setStatusText(hlsActiveRef.current
                    ? "正在缓冲自适应播放…"
                    : sourceModeRef.current === "compat" ? "正在缓冲兼容副本…" : "正在缓冲…");
                }
              }}
            >
              {subtitleTrackUrl && (
                <track
                  key={subtitleTrackUrl}
                  kind="subtitles"
                  src={subtitleTrackUrl}
                  label={subtitles[subtitleIndex ?? 0]?.label ?? "字幕"}
                  srcLang={subtitles[subtitleIndex ?? 0]?.language || "zh"}
                  default
                />
              )}
            </video>

            {gestureHud && (
              <div id="player-gesture-hud" className="v2-player__gesture-hud" role="status" aria-live="polite">
                {gestureHud}
              </div>
            )}

            <div id="player-status" className="v2-player__status" aria-live="polite" data-phase={phase}>
              <span hidden={loadingStage || Boolean(stageError) || Boolean(resumeNote && playing) || statusText === "正在播放"} id="player-status-text">{statusText}</span>
              {resumeNote && !ended && <span hidden={!playing} id="player-resume-note">{resumeNote}</span>}
              {timerMode !== "off" && <span id="player-timer-badge">{timerLabel}</span>}
              {loop && <span id="player-loop-badge">循环播放</span>}
              {subtitleNotice && <span id="player-subtitle-notice">{subtitleNotice}</span>}
              {watchNotice && <span id="player-watch-notice">{watchNotice}</span>}
              {saveWarning && <span id="player-save-warning">{saveWarning}</span>}
            </div>

            {loadingStage && (
              <div id="player-loading" className="v2-player__loading" role="status">
                <LoaderCircle size={26} className="v2-spin" aria-hidden="true" />
                <span>{workLoading ? "正在读取选集…" : statusText}</span>
              </div>
            )}

            {stageError && !loadingStage && (
              <div id="player-fallback" className="v2-player__fallback" role="alert">
                <VideoOff size={30} aria-hidden="true" />
                <b>暂时无法播放</b>
                <p>{stageError}</p>
                <button type="button" id="player-retry" className="v2-button v2-button--primary v2-button--sm" onClick={retry}>
                  <RotateCcw size={14} aria-hidden="true" /> 重试
                </button>
              </div>
            )}

            {showCenterButton && (
              <button
                type="button"
                id="player-center-btn"
                className="v2-player__center"
                onClick={togglePlay}
                aria-label={ended ? "重播" : autoplayBlocked ? "点击播放" : "播放"}
              >
                {ended ? <RotateCcw size={26} aria-hidden="true" /> : <Play size={26} aria-hidden="true" />}
                <span>{ended ? "重播" : autoplayBlocked ? "点击播放" : "播放"}</span>
              </button>
            )}

            <div id="player-controls" className="v2-player__controls">
              <div className="v2-player__seek-row">
                <span id="player-time-cur">{formatPlaybackTime(currentTime)}</span>
                <div
                  id="player-seek-wrap"
                  className="v2-player__seek-wrap"
                  onMouseMove={handleSeekHoverMove}
                  onMouseLeave={() => setSeekHover(null)}
                >
                  <input
                    id="player-seek"
                    className="v2-player__seek"
                    type="range"
                    min={0}
                    max={seekMax}
                    step={0.1}
                    value={dragTime ?? seekValue}
                    disabled={(phase !== "ready" && !restartingRef.current) || seekMax <= 0}
                    aria-label="播放进度"
                    onPointerDown={(event) => {
                      if ((!hlsActiveRef.current && !restartingRef.current) || event.button !== 0) return;
                      hlsHandleRef.current?.cancelSeek?.();
                      event.currentTarget.setPointerCapture(event.pointerId);
                      setDragTime(seekValue);
                    }}
                    onChange={(event) => {
                      const target = Number(event.target.value);
                      if (dragTime === null) seekTo(target);
                      else setDragTime(target);
                    }}
                    onPointerUp={(event) => {
                      if (dragTime === null) return;
                      setDragTime(null);
                      seekTo(Number(event.currentTarget.value), true);
                    }}
                    onLostPointerCapture={() => {
                      // A cancelled drag resumes the previous committed lookup.
                      if (dragTime !== null) pendingLookupRef.current?.();
                      setDragTime(null);
                    }}
                  />
                  {seekHover && (src || hlsStream) && phase === "ready" && activeWork && currentEpisode && (
                    <div
                      id="player-seek-preview"
                      className="v2-player__seek-preview"
                      style={{ left: `${seekHover.x}px` }}
                      aria-hidden="true"
                    >
                      <video
                        ref={seekPreviewRef}
                        src={src || client.v2.videoStreamUrl(activeWork.workId, currentItemId, "original")}
                        muted
                        preload="metadata"
                        playsInline
                        onLoadedMetadata={(event) => {
                          const pending = event.currentTarget.dataset.pendingTime;
                          if (pending) {
                            try {
                              event.currentTarget.currentTime = Number(pending);
                            } catch { /* ignore */ }
                          }
                        }}
                      />
                      <span data-testid="seek-preview-time">{formatPlaybackTime(seekHover.time)}</span>
                    </div>
                  )}
                </div>
                <span id="player-time-dur">{formatPlaybackTime(duration)}</span>
              </div>
              <div className="v2-player__buttons">
                <button
                  type="button"
                  id="player-play-btn"
                  className="v2-player__btn v2-player__btn--primary"
                  disabled={phase !== "ready"}
                  onClick={togglePlay}
                  aria-label={playing ? "暂停" : ended ? "重播" : "播放"}
                >
                  {playing ? <Pause size={16} aria-hidden="true" /> : <Play size={16} aria-hidden="true" />}
                  <span>{playing ? "暂停" : ended ? "重播" : "播放"}</span>
                </button>
                <button
                  type="button"
                  id="player-prev-ep" aria-label="上一集"
                  className="v2-player__btn"
                  disabled={!previousEpisode}
                  onClick={() => previousEpisode && switchEpisode(previousEpisode.itemId)}
                >
                  <ChevronLeft size={16} aria-hidden="true" /> <span>上一集</span>
                </button>
                <button
                  type="button"
                  id="player-next-ep" aria-label="下一集"
                  className="v2-player__btn"
                  disabled={!nextEpisode}
                  onClick={() => nextEpisode && switchEpisode(nextEpisode.itemId)}
                >
                  <span>下一集</span> <ChevronRight size={16} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  id="player-speed-btn"
                  className="v2-player__btn"
                  onClick={cycleSpeed}
                  aria-label={`倍速 ${speed}x`}
                >
                  {speed}x
                </button>
                <button
                  type="button"
                  id="player-mute-btn"
                  className="v2-player__btn"
                  onClick={toggleMute}
                  aria-label={muted ? "取消静音" : "静音"}
                  aria-pressed={muted}
                >
                  {muted ? <VolumeX size={15} aria-hidden="true" /> : <Volume2 size={15} aria-hidden="true" />}
                </button>
                <button
                  type="button"
                  id="player-fullscreen-btn"
                  className={`v2-player__btn${isFullscreen ? " is-active" : ""}`}
                  onClick={fullscreen ? exitFullscreen : toggleFullscreen}
                  aria-pressed={fullscreen}
                  aria-label={fullscreen ? "退出全屏" : "全屏"}
                >
                  {fullscreen ? <Minimize size={15} aria-hidden="true" /> : <Maximize size={15} aria-hidden="true" />} <span>{fullscreen ? "退出全屏" : "全屏"}</span>
                </button>
                <div className="v2-player__more" ref={moreRef}>
                  <button type="button" id="player-more-btn" className="v2-player__btn"
                    aria-expanded={moreOpen} aria-controls="player-more-panel"
                    onClick={() => moreOpen ? closeMore() : setMoreOpen(true)}>
                    更多
                  </button>
                  <div id="player-more-panel" role="group" aria-label="更多播放控制" hidden={!moreOpen}>
                    <button
                      type="button"
                      id="player-skip-back"
                      className="v2-player__btn"
                      disabled={phase !== "ready"}
                      onClick={() => skip(-SEEK_STEP_SECONDS)}
                      aria-label={`快退 ${SEEK_STEP_SECONDS} 秒`}
                    >
                      <RotateCcw size={15} aria-hidden="true" /> {SEEK_STEP_SECONDS} 秒
                    </button>
                    <button
                      type="button"
                      id="player-skip-fwd"
                      className="v2-player__btn"
                      disabled={phase !== "ready"}
                      onClick={() => skip(SEEK_STEP_SECONDS)}
                      aria-label={`快进 ${SEEK_STEP_SECONDS} 秒`}
                    >
                      <RotateCw size={15} aria-hidden="true" /> {SEEK_STEP_SECONDS} 秒
                    </button>
                    <input
                      id="player-volume"
                      className="v2-player__volume"
                      type="range"
                      min={0}
                      max={1}
                      step={0.05}
                      value={volume}
                      aria-label="音量"
                      onChange={(event) => changeVolume(Number(event.target.value))}
                    />
                    <button
                      type="button"
                      id="player-loop-btn"
                      className={`v2-player__btn${loop ? " is-active" : ""}`}
                      onClick={toggleLoop}
                      aria-pressed={loop}
                      aria-label={loop ? "关闭循环播放" : "开启循环播放"}
                    >
                      <Repeat size={15} aria-hidden="true" /> 循环
                    </button>
                    <div className="v2-player__subtitles">
                      <button
                        type="button"
                        id="player-subtitle-btn"
                        className={`v2-player__btn${subtitleIndex !== null ? " is-active" : ""}`}
                        aria-haspopup="menu"
                        aria-expanded={subtitleMenuOpen}
                        onClick={() => { setTimerMenuOpen(false); setSubtitleMenuOpen((value) => !value); }}
                      >
                        <Subtitles size={15} aria-hidden="true" /> 字幕
                      </button>
                      {subtitleMenuOpen && (
                        <div id="player-subtitle-menu" className="v2-player__subtitles-menu" role="menu" aria-label="字幕">
                          <button
                            type="button"
                            id="player-subtitle-off"
                            role="menuitemradio"
                            aria-checked={subtitleIndex === null}
                            className={subtitleIndex === null ? "is-active" : ""}
                            onClick={() => { void selectSubtitle(null); }}
                          >
                            关闭字幕
                          </button>
                          {subtitles.map((sub, index) => (
                            <button
                              key={`${sub.url}-${index}`}
                              type="button"
                              id={`player-subtitle-option-${index}`}
                              role="menuitemradio"
                              aria-checked={subtitleIndex === index}
                              data-ext={sub.ext}
                              className={subtitleIndex === index ? "is-active" : ""}
                              onClick={() => { void selectSubtitle(index); }}
                            >
                              {sub.label || `字幕 ${index + 1}`}
                              {!subtitleExtPlayable(sub.ext) && <em>（不支持 ASS）</em>}
                            </button>
                          ))}
                          {subtitles.length === 0 && <p className="v2-player__menu-empty">暂无可选字幕</p>}
                        </div>
                      )}
                    </div>
                    <button
                      type="button"
                      id="player-web-fullscreen-btn"
                      className={`v2-player__btn${webFullscreen ? " is-active" : ""}`}
                      disabled={isFullscreen}
                      onClick={() => { closeMore(); setWebFullscreen(!webFullscreen); }}
                      aria-pressed={webFullscreen}
                      aria-label={webFullscreen ? "退出网页全屏" : "网页全屏"}
                    >
                      {webFullscreen ? <Minimize size={15} aria-hidden="true" /> : <Maximize size={15} aria-hidden="true" />} 网页全屏
                    </button>
                    <button
                      type="button"
                      id="player-pip-btn"
                      className={`v2-player__btn${pipActive ? " is-active" : ""}`}
                      onClick={togglePictureInPicture}
                      aria-pressed={pipActive}
                      aria-label={pipActive ? "退出画中画" : "画中画"}
                    >
                      <PictureInPicture2 size={15} aria-hidden="true" /> 画中画
                    </button>
                    <div className="v2-player__timer">
                      <button
                        type="button"
                        id="player-timer-btn"
                        className="v2-player__btn"
                        aria-haspopup="menu"
                        aria-expanded={timerMenuOpen}
                        onClick={() => { setSubtitleMenuOpen(false); setTimerMenuOpen((value) => !value); }}
                      >
                        <Timer size={15} aria-hidden="true" /> {timerLabel}
                      </button>
                      {timerMenuOpen && (
                        <div id="player-timer-menu" className="v2-player__timer-menu" role="menu" aria-label="定时关闭">
                          {TIMER_OPTIONS.map((option) => (
                            <button
                              key={String(option.value)}
                              type="button"
                              id={`player-timer-option-${option.value}`}
                              role="menuitemradio"
                              aria-checked={timerMode === option.value}
                              className={timerMode === option.value ? "is-active" : ""}
                              onClick={() => selectTimer(option.value)}
                            >
                              {option.label}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>

          {fullscreen && panelOpen && (
            <button type="button" className="v2-player__dismiss" aria-label="收起选集" tabIndex={-1} onClick={closePanel} />
          )}
          <aside id="player-side" hidden={fullscreen && !panelOpen} className="v2-player__side" aria-label="选集" data-player-tab={playerTab}>
            <div className="v2-player__tabs" role="tablist" aria-label="播放器侧栏"
              onKeyDown={(event) => {
                if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
                event.preventDefault();
                const tabs = Array.from(event.currentTarget.querySelectorAll("button"));
                const index = tabs.indexOf(event.target as HTMLButtonElement);
                const next = tabs[(index + (event.key === "ArrowLeft" ? -1 : 1) + tabs.length) % tabs.length];
                next.focus();
                next.click();
              }}
            >
              <button
                type="button"
                id="player-tab-episodes"
                role="tab"
                aria-selected={playerTab === "episodes"}
                tabIndex={playerTab === "episodes" ? 0 : -1}
                aria-controls="player-scroll"
                className={`v2-player__tab${playerTab === "episodes" ? " is-active" : ""}`}
                onClick={() => setPlayerTab("episodes")}
              >
                选集<span className="v2-player__tab-count">{episodes.length}</span>
              </button>
              <button
                type="button"
                id="player-tab-queue"
                role="tab"
                aria-selected={playerTab === "queue"}
                tabIndex={playerTab === "queue" ? 0 : -1}
                aria-controls="player-queue-panel"
                className={`v2-player__tab${playerTab === "queue" ? " is-active" : ""}`}
                onClick={() => setPlayerTab("queue")}
              >
                队列<span className="v2-player__tab-count">{queueEntries.length}</span>
              </button>
              <button
                type="button"
                id="player-tab-related"
                role="tab"
                aria-selected={playerTab === "related"}
                tabIndex={playerTab === "related" ? 0 : -1}
                aria-controls="player-scroll"
                className={`v2-player__tab${playerTab === "related" ? " is-active" : ""}`}
                onClick={() => setPlayerTab("related")}
              >
                相关推荐
              </button>
            </div>
            <section className="v2-player__queue" id="player-queue-panel" aria-label="播放队列">
              <div className="v2-player__queue-head">
                <b>
                  <ListVideo size={15} aria-hidden="true" /> 播放队列
                  <span id="player-queue-count" className="v2-player__queue-count">{queueEntries.length}</span>
                </b>
                <button
                  type="button"
                  id="player-autonext-btn"
                  className={`v2-player__queue-toggle${autoNext ? " is-active" : ""}`}
                  aria-pressed={autoNext}
                  title={autoNext ? "播完当前集后自动接下一条队列" : "已停止连播，播完当前集后不再自动切换"}
                  onClick={toggleAutoNext}
                >
                  {autoNext ? "连播开" : "连播关"}
                </button>
              </div>
              {queueEntries.length === 0 ? (
                <p className="v2-player__queue-empty">
                  暂无队列条目。在列表卡片或作品页点「加入队列」，播完后自动接下一条。
                </p>
              ) : (
                <ol id="player-queue-list" className="v2-player__queue-list">
                  {queueEntries.map((entry, index) => {
                    const detail = queueDetails.details.get(entryKey(entry));
                    const active = sameWatchEntry(entry, currentWatchEntry);
                    const isNext = sameWatchEntry(entry, queueNext);
                    const unavailable = detail?.status === "unavailable";
                    const title = detail?.status === "ready"
                      ? `${detail.workTitle || "未命名作品"}${(detail.episodeCount ?? 0) > 1 ? ` · 第 ${detail.episodeIndex} 集` : ""}`
                      : unavailable ? "暂不可用（可能已隐藏或无权限）" : "正在读取…";
                    const subtitle = detail?.status === "ready" && (detail.episodeCount ?? 0) > 1 ? detail.fileName ?? "" : "";
                    return (
                      <li
                        key={entryKey(entry)}
                        className={`v2-player__queue-item${active ? " is-active" : ""}${unavailable ? " is-unavailable" : ""}`}
                      >
                        <button
                          type="button"
                          id={`player-queue-item-${index}`}
                          className="v2-player__queue-main"
                          disabled={active || unavailable}
                          title={unavailable ? "该条目暂不可用，连播时会自动跳过" : active ? "正在播放这一条" : "播放这一条"}
                          onClick={() => { void openQueueEntryFromList(entry); }}
                        >
                          <span className="v2-player__queue-no">{String(index + 1).padStart(2, "0")}</span>
                          <span className="v2-player__queue-copy">
                            <b>{title}</b>
                            {subtitle && <em>{subtitle}</em>}
                          </span>
                          {active && <span className="v2-player__ep-now">当前</span>}
                          {!active && !unavailable && isNext && <span className="v2-player__queue-next">下一条</span>}
                        </button>
                        <button
                          type="button"
                          id={`player-queue-remove-${index}`}
                          className="v2-player__queue-remove"
                          aria-label="移出播放队列"
                          title="移出播放队列"
                          onClick={() => watch.removeFromQueue(entry)}
                        >
                          <X size={14} aria-hidden="true" />
                        </button>
                      </li>
                    );
                  })}
                </ol>
              )}
              <div className="v2-player__queue-foot">
                <span className="v2-player__queue-local">仅本设备 · 按账号保存 ID</span>
                {currentWatchEntry && !currentInQueue && (
                  <button
                    type="button"
                    id="player-queue-add-current"
                    className="v2-player__queue-link"
                    onClick={toggleCurrentQueue}
                  >
                    <ListPlus size={13} aria-hidden="true" /> 加入当前集
                  </button>
                )}
                {queueEntries.length > 0 && (
                  <button
                    type="button"
                    id="player-queue-clear"
                    className="v2-player__queue-link"
                    onClick={() => {
                      watch.clearQueue();
                      setWatchNotice("已清空播放队列");
                    }}
                  >
                    <Trash2 size={13} aria-hidden="true" /> 清空
                  </button>
                )}
              </div>
            </section>
            <div id="player-scroll" ref={playerScrollRef} className="v2-player__scroll">
              <RelatedMedia workId={workId} player emptyText="暂无相关内容" beforeLeave={() => leavePlayer(false)} />
              <div id="player-playlist" ref={playlistRef} className="v2-player__playlist">
                {episodes.map((episode, index) => {
                  const progress = progressForEpisode(episode);
                  const active = episode.itemId === currentItemId;
                  const percent = progress.saved ? progress.percent : 0;
                  return (
                    <button
                      key={episode.itemId}
                      type="button"
                      id={`playlist-item-${episode.itemId}`}
                      className={`v2-player__ep${active ? " is-active" : ""}`}
                      aria-current={active ? "true" : undefined}
                      data-item-id={episode.itemId}
                      data-progress={progress.saved ? String(progress.percent) : "0"}
                      onClick={() => {
                        switchEpisode(episode.itemId);
                        if (panelOpen) closePanel();
                      }}
                    >
                      <span className="v2-player__ep-no">{String(index + 1).padStart(2, "0")}</span>
                      <span className="v2-player__ep-copy">
                        <b>{episode.fileName}</b>
                        <em>
                          {progress.saved
                            ? progress.finished
                              ? "已看完"
                              : `看到 ${formatPlaybackTime(progress.positionMs / 1000)} · ${progress.percent}%`
                            : "未观看"}
                        </em>
                        <span className="v2-player__ep-bar" aria-hidden="true">
                          <span style={{ width: `${percent}%` }} />
                        </span>
                      </span>
                      {active && <span className="v2-player__ep-now">当前</span>}
                    </button>
                  );
                })}
              </div>
            </div>
            <p className="v2-player__hint">
              ← / → 快退或快进 {SEEK_STEP_SECONDS} 秒 · 空格 播放 / 暂停 · Esc 退出 · 触屏左右滑动快进、竖滑调亮度/音量、长按 2 倍速
            </p>
          </aside>
        </div>
      </div>
    </V2Dialog>
  );
}
