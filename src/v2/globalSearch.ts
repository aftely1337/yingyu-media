import type { V2VideoListItem } from "@91/client";
import { videoLink } from "./VideoPanels";

export const GLOBAL_SEARCH_VIDEO_LIMIT = 5;

export type GlobalSearchVideoSuggestion = {
  itemId: string;
  workId: string;
  title: string;
  meta: string;
  to: string;
  state: { v2Return: true; v2PlayerFromList: true };
};

// The global suggestion panel only reads the authenticated, server-filtered
// video list page it already requested for the current query. It never scans
// the library client-side. Work-only hits belong to the works group.
export function globalSearchVideoSuggestions(
  items: V2VideoListItem[],
  query: string,
  limit = GLOBAL_SEARCH_VIDEO_LIMIT,
): GlobalSearchVideoSuggestion[] {
  const needle = query.trim().toLowerCase();
  if (!needle || limit <= 0) return [];
  const seen = new Set<string>();
  const out: GlobalSearchVideoSuggestion[] = [];
  for (const item of items) {
    if (!item.itemId || !item.workId || seen.has(item.itemId)) continue;
    const folderMatch = item.folder?.toLowerCase().includes(needle);
    if (!folderMatch && !item.fileName.toLowerCase().includes(needle)) continue;
    seen.add(item.itemId);
    const episode = item.episodeIndex > 0 ? `第 ${item.episodeIndex} 集` : "视频";
    const total = item.episodeCount > 1 ? ` · 共 ${item.episodeCount} 集` : "";
    out.push({
      itemId: item.itemId,
      workId: item.workId,
      title: `${item.workTitle} · ${episode}`,
      meta: `${folderMatch ? item.folder + " · " : ""}${item.fileName}${total}`,
      to: videoLink(item.workId, item.itemId),
      state: { v2Return: true, v2PlayerFromList: true },
    });
    if (out.length >= limit) break;
  }
  return out;
}

export function stepGlobalSearchIndex(current: number, total: number, delta: number): number {
  if (total <= 0) return -1;
  if (current < 0 || current >= total) return delta >= 0 ? 0 : total - 1;
  return (current + delta + total) % total;
}
