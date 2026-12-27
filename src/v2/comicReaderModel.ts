import type { V2ComicChapter, V2ComicPage } from "@91/client";

export const COMIC_WINDOW_INITIAL = 12;
export const COMIC_WINDOW_CHUNK = 8;
export const COMIC_WINDOW_MAX = 20;
export const COMIC_PRELOAD_FACTOR = 1.5;

export function comicPercent(globalIndex: number, totalPages: number): number {
  if (!Number.isFinite(totalPages) || totalPages <= 0) return 0;
  if (!Number.isFinite(globalIndex) || globalIndex < 0) return 0;
  if (globalIndex >= totalPages - 1) return 100;
  return Math.floor(((globalIndex + 1) * 100) / totalPages);
}

export function clampGlobalIndex(value: number, totalPages: number): number {
  if (!Number.isFinite(totalPages) || totalPages <= 0) return 0;
  if (!Number.isFinite(value)) return 0;
  return Math.min(Math.max(0, Math.trunc(value)), totalPages - 1);
}

export function findChapterIndex(chapters: V2ComicChapter[], globalIndex: number): number {
  for (let index = 0; index < chapters.length; index += 1) {
    const chapter = chapters[index];
    if (globalIndex >= chapter.startPage && globalIndex < chapter.startPage + chapter.pageCount) {
      return index;
    }
  }
  return -1;
}

export function chapterForGlobal(chapters: V2ComicChapter[], globalIndex: number): V2ComicChapter | null {
  const index = findChapterIndex(chapters, globalIndex);
  return index >= 0 ? chapters[index] : null;
}

export function isChapterComplete(chapter: V2ComicChapter, globalIndex: number, finished: boolean): boolean {
  if (chapter.pageCount <= 0) return false;
  const lastPage = chapter.startPage + chapter.pageCount - 1;
  return globalIndex >= lastPage || (finished && globalIndex >= chapter.startPage);
}

// Initial window keeps the target near the top while still rendering a small
// amount of preceding context. It never requests the whole work.
export function windowForTarget(
  target: number,
  totalPages: number,
  size = COMIC_WINDOW_INITIAL,
): { offset: number; limit: number } {
  if (!Number.isFinite(totalPages) || totalPages <= 0) return { offset: 0, limit: 0 };
  const safeSize = Math.max(1, Math.min(Math.trunc(size), totalPages));
  const safeTarget = clampGlobalIndex(target, totalPages);
  const offset = Math.max(0, Math.min(safeTarget - 2, totalPages - safeSize));
  return { offset, limit: Math.min(safeSize, totalPages - offset) };
}

export function parsePageJump(raw: string, totalPages: number): number | null {
  if (!Number.isFinite(totalPages) || totalPages <= 0) return null;
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  const value = Number(trimmed);
  if (!Number.isFinite(value)) return null;
  return Math.min(Math.max(1, Math.trunc(value)), totalPages);
}

export function sortComicPages(pages: V2ComicPage[]): V2ComicPage[] {
  return [...pages].sort((left, right) => left.globalIndex - right.globalIndex);
}

export function formatReadingTime(iso: string): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function readerLink(workId: string, options: { fromStart?: boolean; chapterId?: string } = {}): string {
  const params = new URLSearchParams();
  params.set("read", "1");
  if (options.fromStart) params.set("from", "start");
  if (options.chapterId) params.set("chapter", options.chapterId);
  return `/library/works/${encodeURIComponent(workId)}?${params.toString()}`;
}
