// Local-only search assistance: recent searches, visible-result keyword
// suggestions and per-account condition memory. Nothing here talks to the
// network; every value is scoped to one account's localStorage key.

export type SearchConditionMap = Record<string, string>;
export type RecentSearchEntry = { query: string; at: number };
export type SearchAssistScope = "library-video" | "video-home";

export type KeywordSourceItem = {
  workTitle?: string | null;
  fileName?: string | null;
  subject?: { displayName?: string | null } | null;
  series?: { title?: string | null } | null;
};

export const RECENT_SEARCH_LIMIT = 8;
export const RECENT_SEARCH_MAX_LENGTH = 120;
export const SEARCH_ASSIST_CHANGED_EVENT = "v2:search-assist-changed";

const KEY_PREFIX = "91.v2.search";

const CONDITION_LABELS: Record<string, string> = {
  q: "关键词",
  tag: "标签",
  category: "类别",
  treeCategory: "分类",
  subjectId: "主体",
  seriesId: "系列",
  collectionId: "合集",
  scope: "范围",
  duration: "时长",
  quality: "清晰度",
  watched: "观看",
  favorite: "收藏",
  source: "来源",
  sort: "排序",
  seed: "随机种子",
  tab: "标签页",
};

export function searchAccountId(userId: number | null | undefined): string {
  return typeof userId === "number" && Number.isFinite(userId) && userId > 0 ? `user-${Math.trunc(userId)}` : "guest";
}

export function normalizeSearchQuery(raw: unknown): string {
  if (typeof raw !== "string") return "";
  return raw.replace(/\s+/g, " ").trim().slice(0, RECENT_SEARCH_MAX_LENGTH);
}

function storageOrNull(): Storage | null {
  if (typeof window === "undefined") return null;
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

function readJSON<T>(key: string): T | null {
  const storage = storageOrNull();
  if (!storage) return null;
  try {
    const raw = storage.getItem(key);
    if (!raw) return null;
    return JSON.parse(raw) as T;
  } catch {
    return null;
  }
}

function writeJSON(key: string, value: unknown): void {
  const storage = storageOrNull();
  if (!storage) return;
  try {
    storage.setItem(key, JSON.stringify(value));
  } catch {
    /* Storage can be full or blocked; local assistance is best-effort. */
  }
}

function removeKey(key: string): void {
  const storage = storageOrNull();
  if (!storage) return;
  try {
    storage.removeItem(key);
  } catch {
    /* ignore blocked storage */
  }
}

function emitChange(account: string, scope: SearchAssistScope): void {
  if (typeof window === "undefined" || typeof window.dispatchEvent !== "function") return;
  try {
    window.dispatchEvent(new CustomEvent(SEARCH_ASSIST_CHANGED_EVENT, { detail: { account, scope } }));
  } catch {
    /* CustomEvent may be unavailable in minimal DOM shims. */
  }
}

export function recentSearchStorageKey(userId: number | null | undefined): string {
  return `${KEY_PREFIX}.recent.${searchAccountId(userId)}`;
}

export function conditionStorageKey(userId: number | null | undefined, scope: SearchAssistScope): string {
  return `${KEY_PREFIX}.conditions.${searchAccountId(userId)}.${scope}`;
}

export function loadRecentSearches(userId: number | null | undefined): RecentSearchEntry[] {
  const parsed = readJSON<unknown>(recentSearchStorageKey(userId));
  if (!Array.isArray(parsed)) return [];
  const seen = new Set<string>();
  const out: RecentSearchEntry[] = [];
  for (const entry of parsed) {
    if (!entry || typeof entry !== "object") continue;
    const candidate = entry as { query?: unknown; at?: unknown };
    const query = normalizeSearchQuery(candidate.query);
    if (!query) continue;
    const lower = query.toLowerCase();
    if (seen.has(lower)) continue;
    seen.add(lower);
    out.push({ query, at: typeof candidate.at === "number" && Number.isFinite(candidate.at) ? candidate.at : 0 });
    if (out.length >= RECENT_SEARCH_LIMIT) break;
  }
  return out;
}

// Empty or whitespace-only submissions are never stored.
export function recordRecentSearch(
  userId: number | null | undefined,
  rawQuery: string,
  now = Date.now(),
): RecentSearchEntry[] {
  const current = loadRecentSearches(userId);
  const query = normalizeSearchQuery(rawQuery);
  if (!query) return current;
  const lower = query.toLowerCase();
  const next = [{ query, at: now }, ...current.filter((entry) => entry.query.toLowerCase() !== lower)]
    .slice(0, RECENT_SEARCH_LIMIT);
  writeJSON(recentSearchStorageKey(userId), next);
  emitChange(searchAccountId(userId), "library-video");
  return next;
}

export function removeRecentSearch(userId: number | null | undefined, rawQuery: string): RecentSearchEntry[] {
  const target = normalizeSearchQuery(rawQuery).toLowerCase();
  const next = loadRecentSearches(userId).filter((entry) => entry.query.toLowerCase() !== target);
  writeJSON(recentSearchStorageKey(userId), next);
  emitChange(searchAccountId(userId), "library-video");
  return next;
}

export function clearRecentSearches(userId: number | null | undefined): void {
  removeKey(recentSearchStorageKey(userId));
  emitChange(searchAccountId(userId), "library-video");
}

export function normalizeConditions(input: Record<string, string | null | undefined>): SearchConditionMap {
  const out: SearchConditionMap = {};
  for (const [key, raw] of Object.entries(input)) {
    if (!/^[a-zA-Z][a-zA-Z0-9]{0,30}$/.test(key)) continue;
    const value = normalizeSearchQuery(raw);
    if (value) out[key] = value;
  }
  return out;
}

export function conditionsEqual(left: SearchConditionMap | null, right: SearchConditionMap | null): boolean {
  const a = left ?? {};
  const b = right ?? {};
  const aKeys = Object.keys(a);
  const bKeys = Object.keys(b);
  if (aKeys.length !== bKeys.length) return false;
  return aKeys.every((key) => a[key] === b[key]);
}

export function conditionsSummary(conditions: SearchConditionMap | null): string {
  if (!conditions) return "";
  return Object.entries(conditions)
    .map(([key, value]) => `${CONDITION_LABELS[key] ?? key}「${value}」`)
    .join(" · ");
}

export function loadConditionMemory(
  userId: number | null | undefined,
  scope: SearchAssistScope,
): SearchConditionMap | null {
  const parsed = readJSON<unknown>(conditionStorageKey(userId, scope));
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return null;
  const normalized = normalizeConditions(parsed as Record<string, string | null | undefined>);
  return Object.keys(normalized).length > 0 ? normalized : null;
}

// Non-empty conditions replace the saved snapshot. An empty snapshot does not
// erase memory; explicit reset uses clearConditionMemory so a default landing
// page can still offer "恢复上次条件".
export function saveConditionMemory(
  userId: number | null | undefined,
  scope: SearchAssistScope,
  input: Record<string, string | null | undefined>,
): SearchConditionMap | null {
  const normalized = normalizeConditions(input);
  if (Object.keys(normalized).length === 0) return null;
  writeJSON(conditionStorageKey(userId, scope), normalized);
  emitChange(searchAccountId(userId), scope);
  return normalized;
}

export function clearConditionMemory(userId: number | null | undefined, scope: SearchAssistScope): void {
  removeKey(conditionStorageKey(userId, scope));
  emitChange(searchAccountId(userId), scope);
}

function fileStem(fileName: string): string {
  const base = fileName.split(/[\\/]/).pop() ?? "";
  const dot = base.lastIndexOf(".");
  return dot > 0 ? base.slice(0, dot) : base;
}

// Keywords are derived only from items already visible in the current result
// set (or the caller's own recent searches). No network or global index.
export function deriveKeywordSuggestions(
  items: KeywordSourceItem[],
  rawQuery: string,
  limit = 6,
): string[] {
  const query = normalizeSearchQuery(rawQuery);
  if (!query) return [];
  const lowerQuery = query.toLowerCase();
  const seen = new Set<string>();
  const out: string[] = [];
  const add = (candidate: string | null | undefined, requireMatch = true) => {
    const term = normalizeSearchQuery(candidate);
    if (!term || term.length > 80) return;
    const lower = term.toLowerCase();
    if (lower === lowerQuery) return;
    if (requireMatch && !lower.includes(lowerQuery)) return;
    if (seen.has(lower)) return;
    seen.add(lower);
    out.push(term);
  };
  for (const item of items) {
    if (out.length >= limit) break;
    const title = item.workTitle ?? "";
    const file = item.fileName ?? "";
    add(title);
    add(item.series?.title);
    add(item.subject?.displayName);
    add(file);
    if (file) add(fileStem(file));
  }
  return out.slice(0, limit);
}

export function filterRecentSearches(
  recent: RecentSearchEntry[],
  rawQuery: string,
  limit = 6,
): string[] {
  const query = normalizeSearchQuery(rawQuery).toLowerCase();
  const out: string[] = [];
  for (const entry of recent) {
    if (!query || entry.query.toLowerCase().includes(query)) out.push(entry.query);
    if (out.length >= limit) break;
  }
  return out;
}

export function uniqueStrings(values: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const value of values) {
    const lower = value.toLowerCase();
    if (seen.has(lower)) continue;
    seen.add(lower);
    out.push(value);
  }
  return out;
}
