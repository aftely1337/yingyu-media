import type { V2VideoEpisode, V2VideoPlaybackManifest, V2VideoProgress } from "@91/client";

export const PLAYBACK_SPEEDS = [1, 1.25, 1.5, 2] as const;
export type PlaybackSpeed = (typeof PLAYBACK_SPEEDS)[number];
export const SEEK_STEP_SECONDS = 10;

export type SleepTimerMode = "off" | "episode" | 15 | 30 | 60;

export const TIMER_OPTIONS: { value: SleepTimerMode; label: string }[] = [
  { value: "off", label: "关闭" },
  { value: "episode", label: "本集结束" },
  { value: 15, label: "15 分钟" },
  { value: 30, label: "30 分钟" },
  { value: 60, label: "60 分钟" },
];

export function formatPlaybackTime(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "00:00";
  const total = Math.floor(seconds);
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  const mm = String(minutes).padStart(2, "0");
  const ss = String(secs).padStart(2, "0");
  return hours > 0 ? `${hours}:${mm}:${ss}` : `${mm}:${ss}`;
}

export function formatTimerRemaining(ms: number): string {
  const total = Math.max(0, Math.ceil(ms / 1000));
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
}

export function timerButtonLabel(mode: SleepTimerMode, remainingMs: number): string {
  if (mode === "off") return "定时";
  if (mode === "episode") return "定时 · 本集结束";
  return `定时 ${formatTimerRemaining(remainingMs)}`;
}

export function clampPlaybackTime(value: number, duration: number): number {
  if (!Number.isFinite(value) || value < 0) return 0;
  if (!Number.isFinite(duration) || duration <= 0) return value;
  return Math.min(value, duration);
}

export function progressPercent(positionMs: number, durationMs: number): number {
  if (!Number.isFinite(positionMs) || !Number.isFinite(durationMs) || durationMs <= 0 || positionMs <= 0) return 0;
  if (positionMs >= durationMs) return 100;
  return Math.min(100, Math.max(0, Math.round((positionMs * 100) / durationMs)));
}

// Finished episodes and positions at the very end restart from zero. Anything
// else resumes at the saved position, clamped to the known duration.
export function resumePositionMs(progress?: V2VideoProgress | null): number {
  if (!progress || !progress.saved || progress.finished || progress.durationMs <= 0) return 0;
  if (progress.positionMs <= 0) return 0;
  if (progress.positionMs >= progress.durationMs - 500) return 0;
  return Math.min(progress.positionMs, progress.durationMs);
}

export function resumePositionSeconds(progress?: V2VideoProgress | null): number {
  return resumePositionMs(progress) / 1000;
}

export function episodeIndexById(episodes: V2VideoEpisode[], itemId: string): number {
  return episodes.findIndex((episode) => episode.itemId === itemId);
}

export function adjacentEpisode(
  episodes: V2VideoEpisode[],
  itemId: string,
  direction: -1 | 1,
): V2VideoEpisode | null {
  const index = episodeIndexById(episodes, itemId);
  if (index < 0) return null;
  const next = episodes[index + direction];
  return next ?? null;
}

export function nextPlaybackSpeed(current: number): PlaybackSpeed {
  const index = PLAYBACK_SPEEDS.findIndex((speed) => speed === current);
  return PLAYBACK_SPEEDS[(index + 1) % PLAYBACK_SPEEDS.length];
}

export function episodeDisplayTitle(fileName: string, index: number): string {
  return `第 ${index + 1} 集 · ${fileName}`;
}

// Prefer an explicit deep-link item; otherwise resume the most recently
// watched unfinished episode, then the most recently watched finished one, and
// finally the first episode.
export function pickInitialEpisode(
  episodes: V2VideoEpisode[],
  preferredItemId = "",
): V2VideoEpisode | null {
  if (!episodes.length) return null;
  const preferred = preferredItemId.trim();
  if (preferred) {
    const found = episodes.find((episode) => episode.itemId === preferred);
    if (found) return found;
  }
  const byUpdated = [...episodes]
    .filter((episode) => episode.progress.saved && episode.progress.updatedAt)
    .sort((left, right) => right.progress.updatedAt.localeCompare(left.progress.updatedAt));
  const unfinished = byUpdated.find((episode) => !episode.progress.finished && resumePositionMs(episode.progress) > 0);
  if (unfinished) return unfinished;
  const saved = byUpdated.find((episode) => !episode.progress.finished);
  if (saved) return saved;
  return episodes[0];
}

export function playbackSource(
  manifest: V2VideoPlaybackManifest | null | undefined,
  id: string,
) {
  return manifest?.sources.find((source) => source.id === id) ?? null;
}

export function isAutoplayBlocked(error: unknown): boolean {
  const name = (error as { name?: string } | null)?.name ?? "";
  return name === "NotAllowedError";
}

export function playbackErrorMessage(error: unknown): string {
  const status = (error as { status?: number } | null)?.status;
  if (status === 404) return "视频暂不可用或已隐藏";
  if (status === 401) return "登录状态已失效，请重新登录";
  if (status === 425) return "正在准备兼容副本，请稍候";
  const message = error instanceof Error ? error.message.trim() : "";
  return message || "视频加载失败，请重试";
}

// HTML5 text tracks only consume WebVTT. Convert SRT timings and prepend the
// required header so users can pick SRT candidates as well as VTT ones.
export function srtToVtt(text: string): string {
  const normalized = text.replace(/^\uFEFF/, "").replace(/\r\n?/g, "\n").replace(/\n{3,}/g, "\n\n").trim();
  const body = normalized.replace(
    /(\d{1,2}:\d{2}:\d{2})([.,])(\d{3})\s*-->\s*(\d{1,2}:\d{2}:\d{2})([.,])(\d{3})/g,
    "$1.$3 --> $4.$6",
  );
  return `WEBVTT\n\n${body}\n`;
}

export function subtitleExtPlayable(ext: string): boolean {
  const normalized = ext.trim().toLowerCase().replace(/^\./, "");
  return normalized === "vtt" || normalized === "srt";
}
