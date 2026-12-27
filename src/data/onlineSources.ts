import { APIResponseError } from "@91/client";
import type { RemoteUploadJob } from "@/data/videos";

export const ONLINE_SOURCES_CHANGED_EVENT = "online-sources-changed";

export function notifyOnlineSourcesChanged() {
  if (typeof window !== "undefined") {
    window.dispatchEvent(new Event(ONLINE_SOURCES_CHANGED_EVENT));
  }
}

export type OnlineSourceInfo = {
  id: string;
  name: string;
};

export type OnlineCategory = {
  id: string;
  name: string;
};

export type OnlineSearchFilterOption = {
  value: string;
  label: string;
};

export type OnlineSearchFilter =
  | {
      key: string;
      label: string;
      type: "select";
      options: OnlineSearchFilterOption[];
    }
  | {
      key: string;
      label: string;
      type: "toggle";
      value: string;
    }
  | {
      key: string;
      label: string;
      type: "multi";
      options: OnlineSearchFilterOption[];
    };

export type OnlineHome = {
  categories: OnlineCategory[];
  searchFilters?: OnlineSearchFilter[];
  authorLookup?: boolean;
  searchEnabled?: boolean;
};

export type OnlineAuthor = {
  id: string;
  name: string;
};

export type OnlineItem = {
  id: string;
  title: string;
  cover?: string;
  previewSrc?: string;
  durationSeconds?: number;
  badges?: ("chinese-subtitle" | "english-subtitle" | "uncensored-leak")[];
  remark?: string;
  author?: OnlineAuthor;
  downloadedCount?: number;
  downloadingCount?: number;
  /** Server-admitted local link for a downloaded episode; absent unless the file exists and is visible. */
  downloadedHref?: string;
};

export type OnlineSearchCatalog = {
  /** Initial traversal of the selected scope, not source freshness. */
  coverageComplete: boolean;
  /** Global across all seven boards, including boards outside the filter. */
  maintenanceNeeded: boolean;
  indexedItems: number;
  /** Board coverage and errors in the selected query scope. */
  boards: {
    id: string;
    name: string;
    indexedPages: number;
    totalPages: number;
    complete: boolean;
    checkedAt: number;
    reviewedAt: number;
    phase: "build" | "refresh" | "review" | "idle";
    nextPage: number;
    error: string;
  }[];
};

export type OnlineList = {
  page: number;
  pageCount: number;
  /** False when pageCount is only a lower bound, not a known total. */
  pageCountExact?: boolean;
  /** Whether a page follows the one that was served. */
  hasMore?: boolean;
  /** Present when the requested page is not ready; repeat it to continue. */
  searchProgress?: { scannedPages: number; totalPages?: number };
  /** Local results are ready even while catalog maintenance remains. */
  searchCatalog?: OnlineSearchCatalog;
  items: OnlineItem[];
};

export type OnlineEpisode = {
  id: string;
  name: string;
  download?: {
    state: "downloaded" | "downloading";
    videoHref?: string;
  };
};

export type OnlineLine = {
  name: string;
  episodes: OnlineEpisode[];
};

export type OnlineContentBlock =
  | {
      type: "paragraph" | "quote";
      runs: { text: string; postId?: string; url?: string }[];
    }
  | { type: "image"; url: string; alt?: string; postId?: string }
  | { type: "divider" }
  | { type: "video"; episodeId: string };

export type OnlineDetail = {
  id: string;
  title: string;
  cover?: string;
  description?: string;
  contentBlocks?: OnlineContentBlock[];
  originUrl?: string;
  author?: OnlineAuthor;
  groups: OnlineLine[];
  recommendations?: OnlineItem[];
  similar?: OnlineItem[];
};

export type OnlineDetailJob = {
  id: string;
  state: "queued" | "running" | "ready" | "failed" | "canceled";
  position: number;
  detail?: OnlineDetail;
  error?: string;
  expiresAt: number;
};

const DETAIL_CACHE_TTL_MS = 5 * 60 * 1000;
const DETAIL_CACHE_LIMIT = 20;
const detailCache = new Map<string, { detail: OnlineDetail; expiresAt: number }>();

export type OnlinePlay = {
  sourceId: string;
  sessionId: string;
  kind: "hls" | "file";
  url: string;
  expiresAt: number;
  title?: string;
};

export type OnlineDownloadInput = {
  id: string;
  itemId: string;
  title: string;
  tags: string[];
  originUrl?: string;
  author?: OnlineAuthor;
};

/** Return the options a multi filter value holds. */
export function activeMultiFilterValues(value: string | undefined): string[] {
  if (!value) return [];
  return value
    .split(",")
    .map((part) => part.trim())
    .filter(Boolean);
}

/** Return the options a multi filter value names, in the order of the
 * options, so the same set of options always has the same spelling. */
export function readMultiFilterValue(
  value: string,
  options: OnlineSearchFilterOption[],
): string {
  const wanted = new Set(activeMultiFilterValues(value));
  return options
    .filter((option) => wanted.has(option.value))
    .map((option) => option.value)
    .join(",");
}

/** Return the value of a multi filter with one option added or removed. */
export function toggleMultiFilterValue(
  value: string | undefined,
  option: string,
  options: OnlineSearchFilterOption[],
): string {
  const current = activeMultiFilterValues(readMultiFilterValue(value ?? "", options));
  const next = current.includes(option)
    ? current.filter((item) => item !== option)
    : [...current, option];
  return readMultiFilterValue(next.join(","), options);
}

/** Return the filter that limits a search to a set of boards, and the board
 * a search that starts on a board reads. The choice of the reader wins, so
 * a search that already names its boards keeps them. */
export function boardScopeForSearch(
  filters: OnlineSearchFilter[],
  values: Record<string, string>,
  categoryId: string,
): { key: string; value: string } | null {
  if (!categoryId) return null;
  const filter = filters.find(
    (candidate) =>
      candidate.type === "multi" &&
      candidate.options.some((option) => option.value === categoryId),
  );
  if (!filter) return null;
  if (values[filter.key]) return null;
  return { key: filter.key, value: categoryId };
}

export function readOnlineSearchFilterValues(
  params: URLSearchParams,
  filters: OnlineSearchFilter[],
): Record<string, string> {
  const values: Record<string, string> = {};
  for (const filter of filters) {
    const value = params.get(`f.${filter.key}`);
    if (!value) continue;
    if (filter.type === "toggle") {
      if (value === filter.value) values[filter.key] = value;
      continue;
    }
    if (filter.type === "multi") {
      const chosen = readMultiFilterValue(value, filter.options);
      if (chosen) values[filter.key] = chosen;
      continue;
    }
    if (filter.options.some((option) => option.value === value)) {
      values[filter.key] = value;
    }
  }
  return values;
}

export function withOnlineSearchFilter(
  params: URLSearchParams,
  key: string,
  value: string | null,
): URLSearchParams {
  const next = new URLSearchParams(params);
  if (value) next.set(`f.${key}`, value);
  else next.delete(`f.${key}`);
  next.delete("page");
  return next;
}

export function clearOnlineSearchFilters(
  params: URLSearchParams,
): URLSearchParams {
  const next = new URLSearchParams(params);
  for (const key of Array.from(next.keys())) {
    if (key.startsWith("f.")) next.delete(key);
  }
  return next;
}

export function onlineSourceItemHref(sourceId: string, itemId: string, context?: URLSearchParams): string {
  const query = new URLSearchParams(context);
  query.set("source", sourceId);
  query.set("item", itemId);
  return `/sources?${query}`;
}

export function onlineAuthorHref(
  sourceId: string,
  author: OnlineAuthor,
): string {
  const query = new URLSearchParams({ source: sourceId, author: author.id });
  const name = author.name.trim();
  if (name) query.set("authorName", name);
  return `/sources?${query}`;
}

export function normalizeOnlineAuthorLookup(value: string): string | null {
  const input = value.trim();
  if (!input) return null;

  if (input.startsWith("//")) {
    try {
      const url = new URL(`https:${input}`);
      return url.pathname === "/" ? null : `//${url.host}${url.pathname}${url.search}`;
    } catch {
      return null;
    }
  }

  const protocol = input.match(/^([a-z][a-z\d+.-]*):\/\//i)?.[1];
  if (protocol) {
    if (protocol.toLowerCase() !== "http" && protocol.toLowerCase() !== "https") {
      return null;
    }
    try {
      const url = new URL(input);
      return url.pathname === "/" ? null : `${url.origin}${url.pathname}${url.search}`;
    } catch {
      return null;
    }
  }

  return input;
}

async function onlineGet<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await fetch(path, {
    credentials: "include",
    cache: "no-store",
    headers: { Accept: "application/json" },
    signal,
  });
  if (!response.ok) throw await onlineResponseError(response);
  return (await response.json()) as T;
}

async function onlineResponseError(response: Response): Promise<APIResponseError> {
  let message = `HTTP ${response.status}`;
  try {
    const payload = (await response.json()) as { error?: unknown };
    if (typeof payload.error === "string" && payload.error.trim()) {
      message = payload.error.trim();
    }
  } catch {
    // Keep the HTTP status when the response is not JSON.
  }
  return new APIResponseError(response.status, message);
}

async function onlineJSON<T>(
  path: string,
  body: unknown,
  signal?: AbortSignal,
  send: (path: string, init: RequestInit) => Promise<Response> = fetch,
): Promise<T> {
  const response = await send(path, {
    method: "POST",
    credentials: "include",
    cache: "no-store",
    headers: {
      Accept: "application/json",
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
    signal,
  });
  if (!response.ok) throw await onlineResponseError(response);
  return (await response.json()) as T;
}

export async function fetchOnlineSources(
  signal?: AbortSignal,
): Promise<OnlineSourceInfo[]> {
  const payload = await onlineGet<{ sources?: OnlineSourceInfo[] }>(
    "/api/sources",
    signal,
  );
  return Array.isArray(payload.sources) ? payload.sources : [];
}

export async function fetchOnlineHome(
  sourceId: string,
  signal?: AbortSignal,
): Promise<OnlineHome> {
  const payload = await onlineGet<OnlineHome>(
    `/api/sources/${encodeURIComponent(sourceId)}/home`,
    signal,
  );
  return {
    categories: Array.isArray(payload.categories) ? payload.categories : [],
    searchEnabled: payload.searchEnabled !== false,
    ...(Array.isArray(payload.searchFilters)
      ? { searchFilters: payload.searchFilters }
      : {}),
    ...(typeof payload.authorLookup === "boolean"
      ? { authorLookup: payload.authorLookup }
      : {}),
  };
}

export function fetchOnlineCategory(
  sourceId: string,
  categoryId: string,
  page: number,
  signal?: AbortSignal,
): Promise<OnlineList> {
  const query = new URLSearchParams({
    id: categoryId,
    page: String(page),
  });
  return onlineGet<OnlineList>(
    `/api/sources/${encodeURIComponent(sourceId)}/category?${query}`,
    signal,
  );
}

export function fetchOnlineSearch(
  sourceId: string,
  keyword: string,
  page: number,
  filters: Readonly<Record<string, string>> = {},
  signal?: AbortSignal,
  refresh = false,
): Promise<OnlineList> {
  const query = new URLSearchParams({
    wd: keyword,
    page: String(page),
  });
  if (refresh) query.set("refresh", "1");
  for (const [key, value] of Object.entries(filters)) {
    if (value) query.set(`f.${key}`, value);
  }
  return onlineGet<OnlineList>(
    `/api/sources/${encodeURIComponent(sourceId)}/search?${query}`,
    signal,
  );
}

export function fetchOnlineAuthor(
  sourceId: string,
  authorId: string,
  page: number,
  signal?: AbortSignal,
): Promise<OnlineList> {
  const query = new URLSearchParams({
    id: authorId,
    page: String(page),
  });
  return onlineGet<OnlineList>(
    `/api/sources/${encodeURIComponent(sourceId)}/author?${query}`,
    signal,
  );
}

export function fetchOnlineDetail(
  sourceId: string,
  id: string,
  signal?: AbortSignal,
  onProgress?: (job: OnlineDetailJob) => void,
): Promise<OnlineDetail> {
  if (signal?.aborted) {
    return Promise.reject(new DOMException("The operation was aborted", "AbortError"));
  }
  // NJAV jobs reattach on the server; always read fresh download markers there.
  if (sourceId === "njavtv") return fetchNjavDetailJob(id, signal, onProgress);
  const cacheKey = JSON.stringify([sourceId, id]);
  const cached = detailCache.get(cacheKey);
  if (cached) {
    detailCache.delete(cacheKey);
    if (cached.expiresAt > Date.now()) {
      detailCache.set(cacheKey, cached);
      return Promise.resolve(cached.detail);
    }
  }
  const query = new URLSearchParams({ id });
  return onlineGet<OnlineDetail>(
    `/api/sources/${encodeURIComponent(sourceId)}/detail?${query}`,
    signal,
  ).then((detail) => {
    if (signal?.aborted) {
      throw new DOMException("The operation was aborted", "AbortError");
    }
    detailCache.set(cacheKey, {
      detail,
      expiresAt: Date.now() + DETAIL_CACHE_TTL_MS,
    });
    if (detailCache.size > DETAIL_CACHE_LIMIT) {
      const oldestKey = detailCache.keys().next().value;
      if (oldestKey !== undefined) detailCache.delete(oldestKey);
    }
    return detail;
  });
}

function waitForDetailPoll(signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const abort = () => {
      clearTimeout(timer);
      signal?.removeEventListener("abort", abort);
      reject(new DOMException("The operation was aborted", "AbortError"));
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener("abort", abort);
      resolve();
    }, 2000);
    signal?.addEventListener("abort", abort, { once: true });
    if (signal?.aborted) abort();
  });
}

async function fetchNjavDetailJob(
  id: string,
  signal?: AbortSignal,
  onProgress?: (job: OnlineDetailJob) => void,
): Promise<OnlineDetail> {
  let job = await onlineJSON<OnlineDetailJob>("/api/sources/njavtv/detail-jobs", { id }, signal);
  while (true) {
    if (signal?.aborted) throw new DOMException("The operation was aborted", "AbortError");
    onProgress?.(job);
    if (signal?.aborted) throw new DOMException("The operation was aborted", "AbortError");
    if (job.state === "ready") {
      if (!job.detail) throw new Error("详情任务未返回详情");
      return job.detail;
    }
    if (job.state === "failed" || job.state === "canceled") {
      throw new Error(job.error || (job.state === "canceled" ? "详情任务已取消" : "详情加载失败"));
    }
    await waitForDetailPoll(signal);
    job = await onlineGet<OnlineDetailJob>(
      `/api/sources/njavtv/detail-jobs/${encodeURIComponent(job.id)}`,
      signal,
    );
  }
}

export async function cancelOnlineDetailJob(
  jobId: string,
  signal?: AbortSignal,
): Promise<OnlineDetailJob> {
  const response = await fetch(`/api/sources/njavtv/detail-jobs/${encodeURIComponent(jobId)}`, {
    method: "DELETE",
    credentials: "include",
    cache: "no-store",
    headers: { Accept: "application/json" },
    signal,
  });
  if (!response.ok) throw await onlineResponseError(response);
  return (await response.json()) as OnlineDetailJob;
}

export function invalidateOnlineDetail(sourceId: string, id: string): void {
  detailCache.delete(JSON.stringify([sourceId, id]));
}

export function markOnlineItemDownloading(
  items: OnlineItem[],
  requestSourceId: string,
  currentSourceId: string,
  itemId: string,
): OnlineItem[] {
  if (requestSourceId !== currentSourceId) return items;
  return items.map((item) =>
    item.id === itemId
      ? { ...item, downloadingCount: (item.downloadingCount ?? 0) + 1 }
      : item,
  );
}

export function fetchOnlinePlay(
  sourceId: string,
  id: string,
  signal?: AbortSignal,
): Promise<OnlinePlay> {
  const query = new URLSearchParams({ id });
  return onlineGet<OnlinePlay>(
    `/api/sources/${encodeURIComponent(sourceId)}/play?${query}`,
    signal,
  );
}

export function fetchOnlineEpisodePlay(
  sourceId: string,
  detail: OnlineDetail,
  episodeId: string,
): Promise<OnlinePlay | null> {
  const isEpisode = detail.groups.some((group) =>
    group.episodes.some((episode) => episode.id === episodeId),
  );
  if (!isEpisode) return Promise.resolve(null);
  return fetchOnlinePlay(sourceId, episodeId);
}

export function downloadOnlineVideo(
  sourceId: string,
  input: OnlineDownloadInput,
  send: (path: string, init: RequestInit) => Promise<Response> = fetch,
): Promise<RemoteUploadJob> {
  return onlineJSON<RemoteUploadJob>(
    `/api/sources/${encodeURIComponent(sourceId)}/download`,
    {
      id: input.id,
      itemId: input.itemId,
      title: input.title.trim(),
      tags: input.tags,
      ...(input.originUrl !== undefined
        ? { originUrl: input.originUrl }
        : {}),
      ...(input.author ? { author: input.author } : {}),
    },
    undefined,
    send,
  ).then((job) => {
    invalidateOnlineDetail(sourceId, input.itemId);
    return job;
  });
}
