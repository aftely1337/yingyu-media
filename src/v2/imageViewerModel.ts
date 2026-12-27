import type { V2ImageFavorite, V2ImageFavoriteListResult, V2WorkItem, V2WorkItemsResult } from "@91/client";

export const IMAGE_PAGE_SIZE = 100;
const MAX_SEQUENCE_PAGES = 50;

// Immersive viewer controls: zoom is limited to a small discrete ladder so
// buttons, wheel, pinch and double-click all land on recognizable steps.
export const IMAGE_ZOOM_LEVELS = [1, 1.5, 2, 3] as const;
export const IMAGE_MAX_ZOOM = IMAGE_ZOOM_LEVELS[IMAGE_ZOOM_LEVELS.length - 1];
export const AUTOPLAY_INTERVAL_MS = 3000;
// Continuous mode mounts only this many pages around the anchor page at once;
// more pages are appended or prepended as the reader scrolls near an edge.
export const CONTINUOUS_WINDOW_CHUNK = 12;

export function findImageIndex(items: Pick<V2WorkItem, "itemId">[], itemId: string): number {
  return items.findIndex((item) => item.itemId === itemId);
}

export function clampImageIndex(index: number, total: number): number {
  if (!Number.isFinite(total) || total <= 0) return 0;
  if (!Number.isFinite(index)) return 0;
  return Math.min(Math.max(0, Math.trunc(index)), total - 1);
}

export function stepImageIndex(index: number, delta: number, total: number): number {
  if (total <= 0) return 0;
  return clampImageIndex(clampImageIndex(index, total) + Math.trunc(delta), total);
}

export function swipeDelta(startX: number, startY: number, endX: number, endY: number, threshold = 48): -1 | 0 | 1 {
  const dx = endX - startX;
  const dy = endY - startY;
  if (Math.abs(dx) < threshold || Math.abs(dx) <= Math.abs(dy) * 1.2) return 0;
  return dx < 0 ? 1 : -1;
}

export function clampZoom(zoom: number): number {
  if (!Number.isFinite(zoom)) return IMAGE_ZOOM_LEVELS[0];
  return Math.min(Math.max(zoom, IMAGE_ZOOM_LEVELS[0]), IMAGE_MAX_ZOOM);
}

export function nextZoom(current: number, direction: 1 | -1): number {
  const safe = clampZoom(current);
  if (direction > 0) {
    const next = IMAGE_ZOOM_LEVELS.find((level) => level > safe + 0.001);
    return next ?? safe;
  }
  for (let index = IMAGE_ZOOM_LEVELS.length - 1; index >= 0; index -= 1) {
    if (IMAGE_ZOOM_LEVELS[index] < safe - 0.001) return IMAGE_ZOOM_LEVELS[index];
  }
  return IMAGE_ZOOM_LEVELS[0];
}

// Pan is bounded by how far the scaled content actually overflows on each
// axis, so the image can never be dragged away to reveal empty space.
export function clampPan(
  panX: number,
  panY: number,
  zoom: number,
  contentWidth: number,
  contentHeight: number,
): { x: number; y: number } {
  const safeZoom = clampZoom(zoom);
  if (safeZoom <= 1) return { x: 0, y: 0 };
  const maxX = Math.max(0, (Math.max(0, contentWidth) * (safeZoom - 1)) / 2);
  const maxY = Math.max(0, (Math.max(0, contentHeight) * (safeZoom - 1)) / 2);
  const x = Number.isFinite(panX) ? panX : 0;
  const y = Number.isFinite(panY) ? panY : 0;
  return {
    x: Math.min(Math.max(x, -maxX), maxX),
    y: Math.min(Math.max(y, -maxY), maxY),
  };
}

export function touchDistance(
  a: { clientX: number; clientY: number },
  b: { clientX: number; clientY: number },
): number {
  return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);
}

// Keep two pages of context above the target so scrolling up reveals earlier
// images immediately, then fill the rest of the window below it.
export function continuousWindow(
  target: number,
  total: number,
  chunk = CONTINUOUS_WINDOW_CHUNK,
): { start: number; end: number } {
  if (!Number.isFinite(total) || total <= 0) return { start: 0, end: 0 };
  const size = Math.max(1, Math.trunc(chunk) || 1);
  const current = clampImageIndex(target, total);
  const start = Math.max(0, current - 2);
  return { start, end: Math.min(total, start + size) };
}

export function preloadNeighborIndexes(index: number, total: number): number[] {
  if (total <= 0) return [];
  const current = clampImageIndex(index, total);
  const out: number[] = [];
  if (current > 0) out.push(current - 1);
  if (current < total - 1) out.push(current + 1);
  return out;
}

export function imageCounter(index: number, total: number): string {
  const safeTotal = Math.max(0, total);
  if (safeTotal === 0) return "00 / 00";
  const current = clampImageIndex(index, safeTotal) + 1;
  return `${String(current).padStart(2, "0")} / ${String(safeTotal).padStart(2, "0")}`;
}

type PageLoader<TResult extends { items: TItem[]; page: number; totalPages: number }, TItem> =
  (page: number, pageSize: number) => Promise<TResult>;

async function collectAllPages<TResult extends { items: TItem[]; page: number; totalPages: number }, TItem>(
  loadPage: PageLoader<TResult, TItem>,
  keyOf: (item: TItem) => string,
): Promise<TItem[]> {
  const seen = new Set<string>();
  const collected: TItem[] = [];
  let page = 1;
  while (page <= MAX_SEQUENCE_PAGES) {
    const result = await loadPage(page, IMAGE_PAGE_SIZE);
    for (const item of result.items) {
      const key = keyOf(item);
      if (seen.has(key)) continue;
      seen.add(key);
      collected.push(item);
    }
    if (result.items.length === 0 || result.totalPages <= 0 || page >= result.totalPages) break;
    page += 1;
  }
  return collected;
}

// Loads every image item of one work across API pages so the viewer can move
// past the detail page's 24-item window. Deduplication keeps repeated or
// concurrently changing pages from producing duplicate slides.
export function fetchAllImageItems(
  loadPage: (page: number, pageSize: number) => Promise<V2WorkItemsResult>,
): Promise<V2WorkItem[]> {
  return collectAllPages(loadPage, (item) => item.itemId);
}

export function fetchAllImageFavorites(
  loadPage: (page: number, pageSize: number) => Promise<V2ImageFavoriteListResult>,
): Promise<V2ImageFavorite[]> {
  return collectAllPages(loadPage, (item) => item.itemId);
}
