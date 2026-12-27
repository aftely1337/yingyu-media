import type { V2ItemSort, V2MediaType, V2VideoListParams, V2VideoListSort, V2WorkFilters, V2WorkSort } from "@91/client";
import { MEDIA_TYPES } from "./format";
import type { SearchConditionMap } from "./searchAssist";

export type LibraryLayout = "B" | "C";
export type LibraryScope = "all" | "local" | "favorites" | "history";
export type LibrarySort = V2WorkSort | V2VideoListSort;

export const SEARCH_FILTERS = [
  { key: "duration", label: "视频时长", options: { short: "不足 5 分钟", medium: "5–<30 分钟", long: "≥30 分钟", unknown: "时长未知" } },
  { key: "quality", label: "清晰度", options: { sd: "低于 720p", hd: "720p–<1080p", fullhd: "1080p–<4K", uhd: "4K 及以上", unknown: "清晰度未知" } },
  { key: "watched", label: "观看记录", options: { yes: "已看", no: "未看" } },
  { key: "favorite", label: "作品收藏", options: { yes: "已收藏", no: "未收藏" } },
  { key: "source", label: "文件来源", options: { local: "本地导入", download: "在线下载" } },
] as const;

type FilterKey = typeof SEARCH_FILTERS[number]["key"];
type FilterState = { [K in FilterKey]: NonNullable<V2WorkFilters[K]> | "" };

export const EMPTY_FILTERS: FilterState = { duration: "", quality: "", watched: "", favorite: "", source: "" };

function parseFilters(params: URLSearchParams): Partial<FilterState> {
  const filters: Partial<FilterState> = {};
  for (const { key, options } of SEARCH_FILTERS) {
    const value = params.get(key);
    if (value && Object.prototype.hasOwnProperty.call(options, value)) Object.assign(filters, { [key]: value });
  }
  return filters;
}

function searchOptions(state: LibraryParams): V2WorkFilters {
  const filters: V2WorkFilters = {};
  for (const { key } of SEARCH_FILTERS) {
    if (state[key]) Object.assign(filters, { [key]: state[key] });
  }
  if (state.tag) filters.tag = state.tag;
  if (state.sort === "random") filters.seed = state.seed || "0";
  return filters;
}

export type LibraryParams = Partial<FilterState> & {
  seed?: string;
  tag?: string;
  layout: LibraryLayout;
  scope: LibraryScope;
  q: string;
  mediaType: V2MediaType | "";
  treeCategory: string;
  category: string;
  subjectId: string;
  seriesId: string;
  collectionId: string;
  sort: LibrarySort;
  page: number;
  selected: string;
};

export const WORK_SORTS: { value: V2WorkSort; label: string }[] = [
  { value: "recommend", label: "推荐" },
  { value: "latest", label: "最新" },
  { value: "hot", label: "最热" },
  { value: "random", label: "随机" },
  { value: "title", label: "标题 A → Z" },
  { value: "-title", label: "标题 Z → A" },
  { value: "item_count", label: "文件数多 → 少" },
  { value: "-item_count", label: "文件数少 → 多" },
  { value: "item_bytes", label: "体积大 → 小" },
  { value: "-item_bytes", label: "体积小 → 大" },
  { value: "category", label: "类别 A → Z" },
  { value: "-category", label: "类别 Z → A" },
  { value: "id", label: "编号升序" },
  { value: "-id", label: "编号降序" },
];

export const VIDEO_SORTS: { value: V2VideoListSort; label: string }[] = [
  { value: "relevance", label: "相关度" },
  { value: "recommend", label: "推荐" },
  { value: "latest", label: "最新" },
  { value: "hot", label: "最热" },
  { value: "recent", label: "最近观看" },
  { value: "random", label: "随机" },
  { value: "title", label: "标题 A → Z" },
  { value: "-title", label: "标题 Z → A" },
  { value: "size", label: "体积大 → 小" },
  { value: "-size", label: "体积小 → 大" },
  { value: "duration", label: "时长长的 → 短" },
  { value: "-duration", label: "时长短 → 长" },
  { value: "id", label: "条目编号升序" },
  { value: "-id", label: "条目编号降序" },
];

export function sortLabel(sort: LibrarySort, videoMode = false): string {
  const options: { value: string; label: string }[] = videoMode ? VIDEO_SORTS : WORK_SORTS;
  return options.find((item) => item.value === sort)?.label ?? "";
}

export const ITEM_SORTS: { value: V2ItemSort; label: string }[] = [
  { value: "order", label: "入库顺序" },
  { value: "-order", label: "入库顺序倒序" },
  { value: "name", label: "文件名 A → Z" },
  { value: "-name", label: "文件名 Z → A" },
  { value: "size", label: "体积大 → 小" },
  { value: "-size", label: "体积小 → 大" },
  { value: "id", label: "编号升序" },
  { value: "-id", label: "编号降序" },
];

const WORK_SORT_VALUES = new Set<string>(WORK_SORTS.map((item) => item.value));
const VIDEO_SORT_VALUES = new Set<string>(VIDEO_SORTS.map((item) => item.value));
const LIBRARY_SCOPE_VALUES = new Set<string>(["all", "local", "favorites", "history"]);
const ITEM_SORT_VALUES = new Set(ITEM_SORTS.map((item) => item.value));
const MEDIA_TYPE_VALUES = new Set<string>(MEDIA_TYPES);

function textParam(params: URLSearchParams, key: string, maxLength = 200): string {
  return (params.get(key) ?? "").trim().slice(0, maxLength);
}

function positivePage(params: URLSearchParams, key = "page"): number {
  const parsed = Number.parseInt(params.get(key) ?? "", 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

export function parseLibraryParams(params: URLSearchParams): LibraryParams {
  const media = textParam(params, "mediaType");
  const mediaType = MEDIA_TYPE_VALUES.has(media) ? (media as V2MediaType) : "";
  const rawSort = textParam(params, "sort");
  const sortValues = mediaType === "video" ? VIDEO_SORT_VALUES : WORK_SORT_VALUES;
  const q = textParam(params, "q");
  const defaultSort = mediaType === "video" && q ? "relevance" : "title";
  const validSort = sortValues.has(rawSort) && (rawSort !== "relevance" || q);
  const sort = (validSort ? rawSort : defaultSort) as LibrarySort;
  const scope = textParam(params, "scope");
  const seed = params.get("seed") ?? "";
  return {
    ...parseFilters(params),
    ...(sort === "random" ? { seed: /^\d{1,10}$/.test(seed) && Number(seed) <= 4294967295 ? seed : "0" } : {}),
    ...(textParam(params, "tag", 120) ? { tag: textParam(params, "tag", 120) } : {}),
    layout: params.get("layout") === "C" ? "C" : "B",
    scope: LIBRARY_SCOPE_VALUES.has(scope) ? (scope as LibraryScope) : "all",
    q,
    mediaType,
    treeCategory: textParam(params, "treeCategory"),
    category: textParam(params, "category"),
    subjectId: textParam(params, "subjectId", 120),
    seriesId: textParam(params, "seriesId", 120),
    collectionId: textParam(params, "collectionId", 120),
    sort,
    page: positivePage(params),
    selected: textParam(params, "selected", 120),
  };
}

// Local condition-memory helpers for the flat video library mode. Only
// non-default conditions are remembered; restoring validates through the
// normal URL parser so sort/filter values cannot bypass URL rules.
export function videoLibraryConditionMap(state: LibraryParams): SearchConditionMap {
  const out: Record<string, string> = {};
  const add = (key: string, value: string) => {
    const trimmed = value.trim();
    if (trimmed) out[key] = trimmed;
  };
  add("q", state.q);
  add("tag", state.tag ?? "");
  add("category", state.category);
  add("treeCategory", state.treeCategory);
  add("subjectId", state.subjectId);
  add("seriesId", state.seriesId);
  add("collectionId", state.collectionId);
  if (state.scope !== "all") add("scope", state.scope);
  for (const { key } of SEARCH_FILTERS) add(key, state[key] ?? "");
  if (state.sort !== "title" || state.q) add("sort", state.sort);
  if (state.sort === "random" && state.seed) add("seed", state.seed);
  return out;
}

export function applyVideoLibraryConditions(state: LibraryParams, saved: SearchConditionMap): LibraryParams {
  const query = new URLSearchParams();
  query.set("mediaType", "video");
  for (const key of [
    "q", "tag", "category", "treeCategory", "subjectId", "seriesId", "collectionId",
    "scope", "duration", "quality", "watched", "favorite", "source", "sort", "seed",
  ]) {
    const value = saved[key];
    if (typeof value === "string" && value.trim()) query.set(key, value.trim());
  }
  query.set("page", "1");
  const restored = parseLibraryParams(query);
  return { ...restored, layout: state.layout, mediaType: "video", selected: "" };
}

export function serializeLibraryParams(state: LibraryParams): URLSearchParams {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(searchOptions(state))) params.set(key, value);
  if (state.layout === "C") params.set("layout", "C");
  if (state.scope !== "all") params.set("scope", state.scope);
  if (state.q) params.set("q", state.q);
  if (state.mediaType) params.set("mediaType", state.mediaType);
  if (state.treeCategory) params.set("treeCategory", state.treeCategory);
  if (state.category) params.set("category", state.category);
  if (state.subjectId) params.set("subjectId", state.subjectId);
  if (state.seriesId) params.set("seriesId", state.seriesId);
  if (state.collectionId) params.set("collectionId", state.collectionId);
  if (state.sort !== "title" || (state.mediaType === "video" && state.q)) params.set("sort", state.sort);
  if (state.page > 1) params.set("page", String(state.page));
  if (state.selected) params.set("selected", state.selected);
  return params;
}

export type LibraryApiParams = V2WorkFilters & {
  page: number;
  pageSize: number;
  scope?: LibraryScope;
  q?: string;
  mediaType?: V2MediaType;
  treeCategory?: string;
  category?: string;
  subjectId?: string;
  seriesId?: string;
  collectionId?: string;
  sort?: V2WorkSort;
};

export const LIBRARY_PAGE_SIZE = 12;

export type VideoLibraryApiParams = V2VideoListParams & {
  page: number;
  pageSize: number;
};

export function libraryApiParams(state: LibraryParams): LibraryApiParams {
  const sort = WORK_SORT_VALUES.has(state.sort) ? (state.sort as V2WorkSort) : "title";
  return {
    ...searchOptions(state),
    page: state.page,
    pageSize: LIBRARY_PAGE_SIZE,
    ...(state.scope !== "all" ? { scope: state.scope } : {}),
    ...(state.q ? { q: state.q } : {}),
    ...(state.mediaType ? { mediaType: state.mediaType } : {}),
    ...(state.treeCategory ? { treeCategory: state.treeCategory } : {}),
    ...(state.category ? { category: state.category } : {}),
    ...(state.subjectId ? { subjectId: state.subjectId } : {}),
    ...(state.seriesId ? { seriesId: state.seriesId } : {}),
    ...(state.collectionId ? { collectionId: state.collectionId } : {}),
    ...(sort !== "title" ? { sort } : {}),
  };
}

// Video mode uses the existing flat per-video endpoint; every filter is sent
// to the server and pages/counts are item-level instead of work-level.
export function videoLibraryApiParams(state: LibraryParams): VideoLibraryApiParams {
  const sort = VIDEO_SORT_VALUES.has(state.sort) ? (state.sort as V2VideoListSort) : "title";
  return {
    ...searchOptions(state),
    page: state.page,
    pageSize: LIBRARY_PAGE_SIZE,
    mediaType: "video",
    ...(state.scope !== "all" ? { scope: state.scope } : {}),
    ...(state.q ? { q: state.q } : {}),
    ...(state.treeCategory ? { treeCategory: state.treeCategory } : {}),
    ...(state.category ? { category: state.category } : {}),
    ...(state.subjectId ? { subjectId: state.subjectId } : {}),
    ...(state.seriesId ? { seriesId: state.seriesId } : {}),
    ...(state.collectionId ? { collectionId: state.collectionId } : {}),
    ...(sort !== "title" || state.q ? { sort } : {}),
  };
}

export function hasActiveLibraryFilters(state: LibraryParams): boolean {
  return Boolean(
    SEARCH_FILTERS.some(({ key }) => state[key]) ||
    state.scope !== "all" || state.tag || state.q || state.mediaType || state.treeCategory || state.category ||
    state.subjectId || state.seriesId || state.collectionId,
  );
}

export function libraryReturnSearch(state: LibraryParams): string {
  const search = serializeLibraryParams(state).toString();
  return search ? `?${search}` : "";
}

export function parsePositiveInt(value: string | null, fallback = 1): number {
  const parsed = Number.parseInt(value ?? "", 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

export function parseItemSort(value: string | null): V2ItemSort {
  const sort = (value ?? "") as V2ItemSort;
  return ITEM_SORT_VALUES.has(sort) ? sort : "order";
}

export function parseMediaTypeParam(value: string | null): V2MediaType | "" {
  const media = (value ?? "").trim();
  return MEDIA_TYPE_VALUES.has(media) ? (media as V2MediaType) : "";
}

export function dedupeWorkIds(ids: string[]): string[] {
  return Array.from(new Set(ids));
}

export function paginationWindow(page: number, totalPages: number): (number | "ellipsis")[] {
  if (totalPages <= 7) return Array.from({ length: totalPages }, (_, index) => index + 1);
  const pages = new Set<number>([1, totalPages, page - 1, page, page + 1]);
  const sorted = Array.from(pages).filter((value) => value >= 1 && value <= totalPages).sort((a, b) => a - b);
  const out: (number | "ellipsis")[] = [];
  for (let i = 0; i < sorted.length; i += 1) {
    const value = sorted[i];
    if (i > 0 && value - sorted[i - 1] > 1) out.push("ellipsis");
    out.push(value);
  }
  return out;
}
