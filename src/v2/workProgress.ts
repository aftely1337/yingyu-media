import type { V2ContinueItem } from "@91/client";
import { readerLink } from "./comicReaderModel";
import { videoLink } from "./VideoPanels";
import { formatPlaybackTime } from "./videoPlayerModel";

export type WorkProgressSummary = {
  kind: "comic" | "video";
  percent: number;
  finished: boolean;
  label: string;
  shortLabel: string;
  detail: string;
  to: string;
  updatedAt: string;
};

export function continueItemProgress(item: V2ContinueItem): WorkProgressSummary | null {
  if (item.kind === "comic" && item.comic) {
    const progress = item.comic;
    const finished = progress.finished;
    return {
      kind: "comic",
      percent: progress.percent,
      finished,
      label: finished ? "重新阅读" : "继续阅读",
      shortLabel: finished ? "已读完" : `已读 ${progress.percent}%`,
      detail: `${progress.chapterTitle || "漫画"} · 第 ${progress.globalIndex + 1} / ${progress.totalPages} 页`,
      to: readerLink(item.workId, finished ? { fromStart: true } : {}),
      updatedAt: progress.updatedAt || item.updatedAt,
    };
  }
  if (item.kind === "video" && item.video) {
    const progress = item.video;
    const finished = progress.finished;
    return {
      kind: "video",
      percent: progress.percent,
      finished,
      label: finished ? "重新播放" : "继续观看",
      shortLabel: finished ? "已看完" : `已看 ${progress.percent}%`,
      detail: `第 ${progress.episodeIndex} / ${progress.episodeCount} 集 · ${formatPlaybackTime(progress.positionMs / 1000)} / ${formatPlaybackTime(progress.durationMs / 1000)}`,
      to: videoLink(item.workId, progress.itemId),
      updatedAt: progress.updatedAt || item.updatedAt,
    };
  }
  return null;
}

// Continue entries are ordered newest first, so the first entry for a work is
// the most recent activity across reading and watching.
export function buildWorkProgressMap(items: V2ContinueItem[]): Map<string, WorkProgressSummary> {
  const map = new Map<string, WorkProgressSummary>();
  for (const item of items) {
    if (map.has(item.workId)) continue;
    const progress = continueItemProgress(item);
    if (progress) map.set(item.workId, progress);
  }
  return map;
}
