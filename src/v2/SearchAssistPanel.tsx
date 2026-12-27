import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { RotateCcw, X } from "lucide-react";
import {
  SEARCH_ASSIST_CHANGED_EVENT,
  clearConditionMemory,
  clearRecentSearches,
  conditionsEqual,
  conditionsSummary,
  deriveKeywordSuggestions,
  loadConditionMemory,
  loadRecentSearches,
  normalizeConditions,
  normalizeSearchQuery,
  recordRecentSearch,
  removeRecentSearch,
  saveConditionMemory,
  searchAccountId,
  uniqueStrings,
  type KeywordSourceItem,
  type RecentSearchEntry,
  type SearchAssistScope,
  type SearchConditionMap,
} from "./searchAssist";

type UseSearchAssistOptions = {
  enabled?: boolean;
  userId: number | null | undefined;
  scope: SearchAssistScope;
  inputValue: string;
  currentConditions: Record<string, string | null | undefined>;
  visibleItems: KeywordSourceItem[];
  onApplyQuery: (query: string) => void;
  onRestoreConditions: (conditions: SearchConditionMap) => void;
  onResetConditions: () => void;
};

export function useSearchAssist({
  enabled = true,
  userId,
  scope,
  inputValue,
  currentConditions,
  visibleItems,
  onApplyQuery,
  onRestoreConditions,
  onResetConditions,
}: UseSearchAssistOptions) {
  const rootRef = useRef<HTMLFormElement | null>(null);
  const [recent, setRecent] = useState<RecentSearchEntry[]>(() => (enabled ? loadRecentSearches(userId) : []));
  const [saved, setSaved] = useState<SearchConditionMap | null>(() => (enabled ? loadConditionMemory(userId, scope) : null));
  const [open, setOpen] = useState(false);
  const [highlight, setHighlight] = useState(-1);
  const account = searchAccountId(userId);

  const normalizedKey = JSON.stringify(normalizeConditions(currentConditions));
  const normalizedCurrent = useMemo(
    () => JSON.parse(normalizedKey) as SearchConditionMap,
    [normalizedKey],
  );

  const close = useCallback(() => {
    setOpen(false);
    setHighlight(-1);
  }, []);

  // Account or page identity changes must discard the previous account's
  // in-memory list immediately; only this account's local storage is loaded.
  useEffect(() => {
    if (!enabled) {
      setRecent([]);
      setSaved(null);
      close();
      return;
    }
    setRecent(loadRecentSearches(userId));
    setSaved(loadConditionMemory(userId, scope));
    close();
  }, [enabled, userId, scope, close]);

  useEffect(() => {
    if (!enabled) return;
    const sync = () => {
      const nextRecent = loadRecentSearches(userId);
      setRecent((previous) => (JSON.stringify(previous) === JSON.stringify(nextRecent) ? previous : nextRecent));
      const nextSaved = loadConditionMemory(userId, scope);
      setSaved((previous) => (conditionsEqual(previous, nextSaved) ? previous : nextSaved));
    };
    const onStorage = (event: StorageEvent) => {
      if (!event.key || event.key.includes(account)) sync();
    };
    const onChanged = (event: Event) => {
      const detail = (event as CustomEvent<{ account?: string }>).detail;
      if (!detail || detail.account === account) sync();
    };
    window.addEventListener("storage", onStorage);
    window.addEventListener(SEARCH_ASSIST_CHANGED_EVENT, onChanged);
    return () => {
      window.removeEventListener("storage", onStorage);
      window.removeEventListener(SEARCH_ASSIST_CHANGED_EVENT, onChanged);
    };
  }, [enabled, userId, scope, account]);

  // Only active conditions are remembered; landing on a default URL never
  // erases the last meaningful snapshot, and memory never rewrites the URL.
  useEffect(() => {
    if (!enabled || Object.keys(normalizedCurrent).length === 0) return;
    const stored = saveConditionMemory(userId, scope, normalizedCurrent);
    setSaved((previous) => (conditionsEqual(previous, stored) ? previous : stored));
  }, [enabled, userId, scope, normalizedKey, normalizedCurrent]);

  useEffect(() => {
    if (!enabled || !open) return;
    const onPointerOutside = (event: Event) => {
      const root = rootRef.current;
      if (!root) return;
      if (event.target instanceof Node && root.contains(event.target)) return;
      close();
    };
    document.addEventListener("pointerdown", onPointerOutside);
    document.addEventListener("mousedown", onPointerOutside);
    document.addEventListener("touchstart", onPointerOutside);
    return () => {
      document.removeEventListener("pointerdown", onPointerOutside);
      document.removeEventListener("mousedown", onPointerOutside);
      document.removeEventListener("touchstart", onPointerOutside);
    };
  }, [enabled, open, close]);

  const keywordSuggestions = useMemo(
    () => (enabled ? deriveKeywordSuggestions(visibleItems, inputValue, 6) : []),
    [enabled, visibleItems, inputValue],
  );
  const recentQueries = useMemo(() => recent.map((entry) => entry.query), [recent]);
  const flatSuggestions = useMemo(
    () => uniqueStrings([...recentQueries, ...keywordSuggestions]),
    [recentQueries, keywordSuggestions],
  );
  const showRestore = Boolean(saved && !conditionsEqual(saved, normalizedCurrent));
  const activeConditionCount = Object.keys(normalizedCurrent).length;
  const hasContent = recent.length > 0 || keywordSuggestions.length > 0 || showRestore || activeConditionCount > 0;

  const applyQuery = useCallback((raw: string) => {
    if (!enabled) return;
    const query = normalizeSearchQuery(raw);
    if (!query) return;
    setRecent(recordRecentSearch(userId, query));
    onApplyQuery(query);
    close();
  }, [enabled, userId, onApplyQuery, close]);

  const recordSearch = useCallback((raw: string) => {
    if (!enabled) return;
    const query = normalizeSearchQuery(raw);
    if (!query) return;
    setRecent(recordRecentSearch(userId, query));
  }, [enabled, userId]);

  const removeRecent = useCallback((raw: string) => {
    if (!enabled) return;
    setRecent(removeRecentSearch(userId, raw));
    setHighlight(-1);
  }, [enabled, userId]);

  const clearRecent = useCallback(() => {
    if (!enabled) return;
    clearRecentSearches(userId);
    setRecent([]);
    setHighlight(-1);
  }, [enabled, userId]);

  const restoreSaved = useCallback(() => {
    if (!enabled || !saved) return;
    onRestoreConditions(saved);
    close();
  }, [enabled, saved, onRestoreConditions, close]);

  const resetConditions = useCallback(() => {
    if (!enabled) return;
    clearConditionMemory(userId, scope);
    setSaved(null);
    onResetConditions();
    close();
  }, [enabled, userId, scope, onResetConditions, close]);

  const openPanel = useCallback(() => {
    if (enabled) setOpen(true);
  }, [enabled]);

  const noteInputChange = useCallback(() => {
    if (!enabled) return;
    setOpen(true);
    setHighlight(-1);
  }, [enabled]);

  const onKeyDown = useCallback((event: KeyboardEvent<HTMLInputElement>) => {
    if (!enabled) return;
    if (event.key === "Escape") {
      if (open) {
        event.preventDefault();
        close();
      }
      return;
    }
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      if (!hasContent || flatSuggestions.length === 0) return;
      event.preventDefault();
      setOpen(true);
      setHighlight((previous) => {
        const delta = event.key === "ArrowDown" ? 1 : -1;
        if (previous < 0) return delta > 0 ? 0 : flatSuggestions.length - 1;
        return (previous + delta + flatSuggestions.length) % flatSuggestions.length;
      });
      return;
    }
    if (event.key === "Enter" && open && highlight >= 0 && flatSuggestions[highlight]) {
      event.preventDefault();
      applyQuery(flatSuggestions[highlight]);
    }
  }, [enabled, open, hasContent, flatSuggestions, highlight, applyQuery, close]);

  return {
    rootRef,
    enabled,
    open: open && hasContent,
    hasContent,
    recent,
    keywordSuggestions,
    flatSuggestions,
    savedConditions: saved,
    showRestore,
    activeConditionCount,
    highlight,
    setHighlight,
    openPanel,
    noteInputChange,
    close,
    applyQuery,
    recordSearch,
    removeRecent,
    clearRecent,
    restoreSaved,
    resetConditions,
    onKeyDown,
  };
}

export type SearchAssistController = ReturnType<typeof useSearchAssist>;

export function SearchAssistPanel({
  assist,
  idPrefix,
}: {
  assist: SearchAssistController;
  idPrefix: string;
}) {
  if (!assist.enabled || !assist.open) return null;
  const panelId = `${idPrefix}-panel`;
  const optionId = (index: number) => `${idPrefix}-option-${index}`;
  const recentSet = new Set(assist.recent.map((entry) => entry.query.toLowerCase()));
  const extraKeywords = assist.keywordSuggestions.filter((term) => !recentSet.has(term.toLowerCase()));
  return (
    <div className="v2-search-assist" id={panelId} role="region" aria-label="搜索辅助">
      {assist.recent.length > 0 && (
        <section className="v2-search-assist__section" aria-label="最近搜索">
          <div className="v2-search-assist__head">
            <span>最近搜索</span>
            <button type="button" className="v2-search-assist__link" onClick={assist.clearRecent}>
              清空最近搜索
            </button>
          </div>
          <ul className="v2-search-assist__list">
            {assist.recent.map((entry) => {
              const index = assist.flatSuggestions.findIndex((term) => term.toLowerCase() === entry.query.toLowerCase());
              const active = index >= 0 && assist.highlight === index;
              return (
                <li key={entry.query} className={`v2-search-assist__recent${active ? " is-active" : ""}`}>
                  <button
                    type="button"
                    id={index >= 0 ? optionId(index) : undefined}
                    className="v2-search-assist__recent-query"
                    aria-current={active ? "true" : undefined}
                    onClick={() => assist.applyQuery(entry.query)}
                    onMouseEnter={() => { if (index >= 0) assist.setHighlight(index); }}
                  >
                    {entry.query}
                  </button>
                  <button
                    type="button"
                    className="v2-search-assist__delete"
                    aria-label={`删除最近搜索：${entry.query}`}
                    onClick={() => assist.removeRecent(entry.query)}
                  >
                    <X size={13} aria-hidden="true" />
                  </button>
                </li>
              );
            })}
          </ul>
        </section>
      )}
      {extraKeywords.length > 0 && (
        <section className="v2-search-assist__section" aria-label="关键词建议">
          <div className="v2-search-assist__head">
            <span>关键词建议</span>
            <em>来自当前可见结果</em>
          </div>
          <div className="v2-search-assist__chips">
            {extraKeywords.map((term) => {
              const index = assist.flatSuggestions.findIndex((entry) => entry.toLowerCase() === term.toLowerCase());
              const active = index >= 0 && assist.highlight === index;
              return (
                <button
                  key={term}
                  type="button"
                  id={index >= 0 ? optionId(index) : undefined}
                  className={`v2-search-assist__chip${active ? " is-active" : ""}`}
                  onClick={() => assist.applyQuery(term)}
                  onMouseEnter={() => { if (index >= 0) assist.setHighlight(index); }}
                >
                  {term}
                </button>
              );
            })}
          </div>
        </section>
      )}
      {(assist.showRestore || assist.activeConditionCount > 0) && (
        <section className="v2-search-assist__section v2-search-assist__section--memory" aria-label="搜索条件">
          {assist.showRestore && assist.savedConditions && (
            <div className="v2-search-assist__memory">
              <span className="v2-search-assist__summary" title={conditionsSummary(assist.savedConditions)}>
                上次条件：{conditionsSummary(assist.savedConditions)}
              </span>
              <button type="button" className="v2-search-assist__link" onClick={assist.restoreSaved}>
                恢复上次条件
              </button>
            </div>
          )}
          <div className="v2-search-assist__actions">
            <span>{assist.activeConditionCount > 0 ? `当前 ${assist.activeConditionCount} 项条件` : "当前无筛选条件"}</span>
            <button type="button" className="v2-search-assist__reset" onClick={assist.resetConditions}>
              <RotateCcw size={13} aria-hidden="true" /> 一键重置
            </button>
          </div>
        </section>
      )}
    </div>
  );
}
