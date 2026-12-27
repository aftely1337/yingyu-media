import { usePublicAdmin } from "@/admin/usePublicAdmin";
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FormEvent,
  type KeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import {
  AlertCircle,
  ArrowRight,
  BookOpen,
  Columns3,
  Download,
  History,
  ExternalLink,
  FolderOpen,
  Heart,
  Info,
  Layers,
  LibraryBig,
  ListFilter,
  LoaderCircle,
  Newspaper,
  Play,
  RotateCcw,
  Search,
  User,
  X,
} from "lucide-react";
import { client } from "@/client";
import { ViewportImage } from "./ViewportImage";
import { WorkQuickPreview } from "./quickPreview";
import { useAuth } from "@/admin/AuthContext";
import { useIsolatedPreview } from "@/lib/isolatedPreview";
import type {
  V2CollectionSummary,
  V2FacetValue,
  V2LocalLibrary,
  V2SeriesSummary,
  V2SubjectSummary,
  V2VideoListItem,
  V2WorkSummary,
} from "@91/client";
import {
  fetchOnlineDetail,
  fetchOnlineSources,
  invalidateOnlineDetail,
  type OnlineDetail,
  type OnlineEpisode,
} from "@/data/onlineSources";
import { errorMessage, useAsyncData, useMediaQuery, usePageTitle } from "./hooks";
import {
  OnlineDownloadPanel,
  type OnlineDownloadPhase,
  type OnlineDownloadTarget,
} from "./OnlineDownloadPanel";
import { notifyUserDataChanged, useUserData } from "./userData";
import { useV2OverlayContext } from "./overlayContext";
import {
  EmptyState,
  MediaBadges,
  MediaIcon,
  PageError,
  PageLoading,
  Pagination,
  V2Dialog,
  WorkMetaLinks,
} from "./shared";
import { videoLink } from "./VideoPanels";
import { buildWorkProgressMap, type WorkProgressSummary } from "./workProgress";
import {
  MEDIA_TYPES,
  categoryLabel,
  collectionLink,
  formatBytes,
  mediaTypeLabel,
  primaryMediaType,
  seriesLink,
  subjectLink,
  subjectRoleLabel,
  workLink,
  workMediaSummary,
} from "./format";
import {
  EMPTY_FILTERS,
  SEARCH_FILTERS,
  VIDEO_SORTS,
  WORK_SORTS,
  applyVideoLibraryConditions,
  hasActiveLibraryFilters,
  libraryApiParams,
  parseLibraryParams,
  serializeLibraryParams,
  sortLabel,
  videoLibraryApiParams,
  videoLibraryConditionMap,
  type LibraryParams,
} from "./urlState";
import { VideoCard, effectiveMeta, useVideoMetaProbe } from "./VideoCard";
import { SearchAssistPanel, useSearchAssist, type SearchAssistController } from "./SearchAssistPanel";
import { clearConditionMemory, type SearchConditionMap } from "./searchAssist";
import {
  findV2Snapshot,
  getLastLibrarySearch,
  rememberLastLibrarySearch,
  saveV2Snapshot,
  scheduleFocusRestore,
  scheduleScrollRestore,
} from "./navigationMemory";

type SidebarMeta = {
  collections: V2CollectionSummary[];
  collectionsTotal: number;
  series: V2SeriesSummary[];
  seriesTotal: number;
  creators: V2SubjectSummary[];
  creatorsTotal: number;
  sources: V2SubjectSummary[];
  sourcesTotal: number;
  failed: boolean;
};

const EMPTY_META: SidebarMeta = {
  collections: [],
  collectionsTotal: 0,
  series: [],
  seriesTotal: 0,
  creators: [],
  creatorsTotal: 0,
  sources: [],
  sourcesTotal: 0,
  failed: false,
};

function onlineEpisodes(detail: OnlineDetail | null): OnlineEpisode[] {
  if (!detail) return [];
  const seen = new Set<string>();
  const episodes: OnlineEpisode[] = [];
  for (const group of detail.groups ?? []) {
    for (const episode of group.episodes ?? []) {
      if (!episode?.id || seen.has(episode.id)) continue;
      seen.add(episode.id);
      episodes.push(episode);
    }
  }
  return episodes;
}

function useSidebarMeta() {
  return useAsyncData<SidebarMeta>(async () => {
    const results = await Promise.allSettled([
      client.v2.collections({ pageSize: 100, sort: "member_count" }),
      client.v2.series({ pageSize: 100, sort: "work_count" }),
      client.v2.subjects({ pageSize: 100, type: "creator", sort: "work_count" }),
      client.v2.subjects({ pageSize: 100, type: "source_group", sort: "work_count" }),
    ]);
    const [collections, series, creators, sources] = results;
    const anyRejected = results.some((result) => result.status === "rejected");
    return {
      collections: collections.status === "fulfilled" ? collections.value.items : [],
      collectionsTotal: collections.status === "fulfilled" ? collections.value.total : 0,
      series: series.status === "fulfilled" ? series.value.items : [],
      seriesTotal: series.status === "fulfilled" ? series.value.total : 0,
      creators: creators.status === "fulfilled" ? creators.value.items : [],
      creatorsTotal: creators.status === "fulfilled" ? creators.value.total : 0,
      sources: sources.status === "fulfilled" ? sources.value.items : [],
      sourcesTotal: sources.status === "fulfilled" ? sources.value.total : 0,
      failed: anyRejected,
    };
  }, []);
}

function encodeSidebarIdPart(value: string): string {
  let out = "";
  for (const character of value) {
    if (/^[a-zA-Z0-9]$/.test(character)) {
      out += character;
    } else {
      out += `_${character.codePointAt(0)!.toString(16)}`;
    }
  }
  return out || "_";
}

export function sidebarButtonId(prefix: string, key: string, value: string): string {
  return `${prefix}-${key}-${encodeSidebarIdPart(value)}`;
}

function SidebarContent({
  prefix,
  params,
  meta,
  facets,
  counts,
  localLibrary,
  onToggle,
  onClearAll,
  onOpenManage,
}: {
  prefix: string;
  params: LibraryParams;
  meta: SidebarMeta;
  facets: { treeCategories: V2FacetValue[]; categories: V2FacetValue[]; subjects: V2FacetValue[]; series: V2FacetValue[]; collections: V2FacetValue[] };
  counts?: { favorites: number | null; history: number | null };
  localLibrary?: V2LocalLibrary | null;
  onToggle: (patch: Partial<LibraryParams>, focusId: string) => void;
  onClearAll: (focusId: string) => void;
  onOpenManage: (triggerId: string) => void;
}) {
  const active = hasActiveLibraryFilters(params);
  const allActive = params.scope === "all" && !active;
  const treeValues = facets.treeCategories.length ? facets.treeCategories : [];
  const categoryValues = facets.categories.length ? facets.categories : [];
  const activeSubjectLabel =
    meta.creators.find((item) => item.subjectId === params.subjectId)?.displayName ??
    meta.sources.find((item) => item.subjectId === params.subjectId)?.displayName ??
    facets.subjects.find((item) => item.value === params.subjectId)?.label ??
    (params.subjectId ? "已选主体" : "");
  const activeSubjectIsSource = meta.sources.some((item) => item.subjectId === params.subjectId);
  const activeCollectionLabel =
    meta.collections.find((item) => item.collectionId === params.collectionId)?.title ??
    facets.collections.find((item) => item.value === params.collectionId)?.label ??
    (params.collectionId ? "已选合集" : "");
  const activeSeriesLabel =
    meta.series.find((item) => item.seriesId === params.seriesId)?.title ??
    facets.series.find((item) => item.value === params.seriesId)?.label ??
    (params.seriesId ? "已选系列" : "");

  const toggle = (patch: Partial<LibraryParams>, id: string) => onToggle(patch, id);

  return (
    <div className="v2-side-scroll">
      <div className="v2-side-block v2-combined" role="group" aria-label="组合筛选">
        <div className="v2-side-title">组合筛选</div>
        {SEARCH_FILTERS.map(({ key, label, options }) => (
          <label key={key} className="v2-sort-select">
            <span>{label}</span>
            <select
              id={`${prefix}-${key}`}
              value={params[key] ?? ""}
              onChange={(event) => toggle({ [key]: event.target.value }, `${prefix}-${key}`)}
            >
              <option value="">不限</option>
              {Object.entries(options).map(([value, text]) => <option key={value} value={value}>{text}</option>)}
            </select>
          </label>
        ))}
        <small>时长和清晰度匹配同一视频。已看按作品历史记录判断。</small>
      </div>
      <div className="v2-side-block">
        <div className="v2-side-title">浏览</div>
        <div className="v2-side-list">
          <button
            type="button"
            id={`${prefix}-scope-all`}
            className={`v2-side-link${allActive ? " is-active" : ""}`}
            aria-pressed={allActive}
            onClick={() => onClearAll(`${prefix}-scope-all`)}
          >
            <LibraryBig size={15} aria-hidden="true" />
            <span>全部作品</span>
          </button>
          <button
            type="button"
            id={`${prefix}-scope-local`}
            className={`v2-side-link${params.scope === "local" ? " is-active" : ""}`}
            aria-pressed={params.scope === "local"}
            onClick={() => toggle({ scope: params.scope === "local" ? "all" : "local" }, `${prefix}-scope-local`)}
          >
            <FolderOpen size={15} aria-hidden="true" />
            <span>本地库</span>
            <em id={`${prefix}-local-count`}>{localLibrary ? localLibrary.works : "…"}</em>
          </button>
          <button
            type="button"
            id={`${prefix}-scope-favorites`}
            className={`v2-side-link${params.scope === "favorites" ? " is-active" : ""}`}
            aria-pressed={params.scope === "favorites"}
            onClick={() => toggle({ scope: params.scope === "favorites" ? "all" : "favorites" }, `${prefix}-scope-favorites`)}
          >
            <Heart size={15} aria-hidden="true" />
            <span>我的收藏</span>
            <em id={`${prefix}-favorites-count`}>{counts?.favorites ?? "…"}</em>
          </button>
          <button
            type="button"
            id={`${prefix}-scope-history`}
            className={`v2-side-link${params.scope === "history" ? " is-active" : ""}`}
            aria-pressed={params.scope === "history"}
            onClick={() => toggle({ scope: params.scope === "history" ? "all" : "history" }, `${prefix}-scope-history`)}
          >
            <History size={15} aria-hidden="true" />
            <span>历史作品</span>
            <em id={`${prefix}-history-count`}>{counts?.history ?? "…"}</em>
          </button>
          <Link to="/library/collections" className="v2-side-link">
            <FolderOpen size={15} aria-hidden="true" />
            <span>合集目录</span>
            <em>{meta.collectionsTotal || "→"}</em>
          </Link>
          <Link to="/library/subjects" className="v2-side-link">
            <User size={15} aria-hidden="true" />
            <span>作者与来源</span>
            <em>{(meta.creatorsTotal + meta.sourcesTotal) || "→"}</em>
          </Link>
          <Link to="/library/series" className="v2-side-link">
            <Layers size={15} aria-hidden="true" />
            <span>系列目录</span>
            <em>{meta.seriesTotal || "→"}</em>
          </Link>
        </div>
      </div>

      <div className="v2-side-block">
        <div className="v2-side-title">分类</div>
        <div className="v2-side-list">
          {treeValues.length === 0 && <div className="v2-side-empty">暂无分类数据</div>}
          {treeValues.map((item) => {
            const isActive = params.treeCategory === item.value;
            const id = sidebarButtonId(prefix, "tree", item.value);
            return (
              <button
                key={item.value}
                type="button"
                id={id}
                className={`v2-side-link v2-side-link--sub${isActive ? " is-active" : ""}`}
                aria-pressed={isActive}
                onClick={() => toggle({ treeCategory: isActive ? "" : item.value }, id)}
              >
                <span>{item.value}</span>
                <em>{item.count}</em>
              </button>
            );
          })}
        </div>
      </div>

      <div className="v2-side-block">
        <div className="v2-side-title">作品类别</div>
        <div className="v2-side-list">
          {categoryValues.length === 0 && <div className="v2-side-empty">暂无类别数据</div>}
          {categoryValues.map((item) => {
            const isActive = params.category === item.value;
            const id = sidebarButtonId(prefix, "category", item.value);
            return (
              <button
                key={item.value}
                type="button"
                id={id}
                className={`v2-side-link v2-side-link--sub${isActive ? " is-active" : ""}`}
                aria-pressed={isActive}
                onClick={() => toggle({ category: isActive ? "" : item.value }, id)}
              >
                <span>{categoryLabel(item.value)}</span>
                <em>{item.count}</em>
              </button>
            );
          })}
        </div>
      </div>

      <div className="v2-side-block">
        <div className="v2-side-title">作者</div>
        <div className="v2-side-list v2-side-list--scroll">
          {params.subjectId && !meta.creators.some((item) => item.subjectId === params.subjectId) && !activeSubjectIsSource && (
            <button
              type="button"
              id={`${prefix}-subject-active`}
              className="v2-side-link v2-side-link--sub is-active"
              aria-pressed="true"
              onClick={() => toggle({ subjectId: "" }, `${prefix}-subject-active`)}
            >
              <span>{activeSubjectLabel}</span>
              <em>×</em>
            </button>
          )}
          {meta.creators.length === 0 && <div className="v2-side-empty">暂无作者数据</div>}
          {meta.creators.map((item) => {
            const isActive = params.subjectId === item.subjectId;
            const id = sidebarButtonId(prefix, "author", item.subjectId);
            return (
              <button
                key={item.subjectId}
                type="button"
                id={id}
                className={`v2-side-link v2-side-link--sub${isActive ? " is-active" : ""}`}
                aria-pressed={isActive}
                onClick={() => toggle({ subjectId: isActive ? "" : item.subjectId }, id)}
                title={item.displayName}
              >
                <span>{item.displayName}</span>
                <em>{item.workCount}</em>
              </button>
            );
          })}
        </div>
        {meta.creatorsTotal > meta.creators.length && (
          <Link to="/library/subjects?type=creator" className="v2-side-more">查看全部作者 →</Link>
        )}
      </div>

      <div className="v2-side-block">
        <div className="v2-side-title">来源</div>
        <div className="v2-side-list v2-side-list--scroll">
          {params.subjectId && activeSubjectIsSource && (
            <button
              type="button"
              id={`${prefix}-source-active`}
              className="v2-side-link v2-side-link--sub is-active"
              aria-pressed="true"
              onClick={() => toggle({ subjectId: "" }, `${prefix}-source-active`)}
            >
              <span>{activeSubjectLabel}</span>
              <em>×</em>
            </button>
          )}
          {meta.sources.length === 0 && <div className="v2-side-empty">暂无来源数据</div>}
          {meta.sources.map((item) => {
            const isActive = params.subjectId === item.subjectId;
            const id = sidebarButtonId(prefix, "source", item.subjectId);
            return (
              <button
                key={item.subjectId}
                type="button"
                id={id}
                className={`v2-side-link v2-side-link--sub${isActive ? " is-active" : ""}`}
                aria-pressed={isActive}
                onClick={() => toggle({ subjectId: isActive ? "" : item.subjectId }, id)}
                title={item.displayName}
              >
                <span>{item.displayName}</span>
                <em>{item.workCount}</em>
              </button>
            );
          })}
        </div>
        {meta.sourcesTotal > meta.sources.length && (
          <Link to="/library/subjects?type=source_group" className="v2-side-more">查看全部来源 →</Link>
        )}
      </div>

      <div className="v2-side-block">
        <div className="v2-side-title">系列</div>
        <div className="v2-side-list">
          {params.seriesId && !meta.series.some((item) => item.seriesId === params.seriesId) && (
            <button
              type="button"
              id={`${prefix}-series-active`}
              className="v2-side-link v2-side-link--sub is-active"
              aria-pressed="true"
              onClick={() => toggle({ seriesId: "" }, `${prefix}-series-active`)}
            >
              <span>{activeSeriesLabel}</span>
              <em>×</em>
            </button>
          )}
          {meta.series.length === 0 && <div className="v2-side-empty">暂无系列数据</div>}
          {meta.series.map((item) => {
            const isActive = params.seriesId === item.seriesId;
            const id = sidebarButtonId(prefix, "series", item.seriesId);
            return (
              <button
                key={item.seriesId}
                type="button"
                id={id}
                className={`v2-side-link v2-side-link--sub${isActive ? " is-active" : ""}`}
                aria-pressed={isActive}
                onClick={() => toggle({ seriesId: isActive ? "" : item.seriesId }, id)}
                title={item.title}
              >
                <span>{item.title}</span>
                <em>{item.workCount}</em>
              </button>
            );
          })}
        </div>
        {meta.seriesTotal > meta.series.length && (
          <Link to="/library/series" className="v2-side-more">查看全部系列 →</Link>
        )}
      </div>

      <div className="v2-side-block">
        <div className="v2-side-title">合集</div>
        <div className="v2-side-list v2-side-list--scroll">
          {params.collectionId && !meta.collections.some((item) => item.collectionId === params.collectionId) && (
            <button
              type="button"
              id={`${prefix}-collection-active`}
              className="v2-side-link v2-side-link--sub is-active"
              aria-pressed="true"
              onClick={() => toggle({ collectionId: "" }, `${prefix}-collection-active`)}
            >
              <span>{activeCollectionLabel}</span>
              <em>×</em>
            </button>
          )}
          {meta.collections.length === 0 && <div className="v2-side-empty">暂无合集数据</div>}
          {meta.collections.map((item) => {
            const isActive = params.collectionId === item.collectionId;
            const id = sidebarButtonId(prefix, "collection", item.collectionId);
            return (
              <button
                key={item.collectionId}
                type="button"
                id={id}
                className={`v2-side-link v2-side-link--sub${isActive ? " is-active" : ""}`}
                aria-pressed={isActive}
                onClick={() => toggle({ collectionId: isActive ? "" : item.collectionId }, id)}
                title={item.title}
              >
                <span>{item.title}</span>
                <em>{item.directItemCount === 0 ? `成员 ${item.memberCount}` : item.directItemCount}</em>
              </button>
            );
          })}
        </div>
        {meta.collectionsTotal > meta.collections.length && (
          <Link to="/library/collections" className="v2-side-more">查看全部合集 →</Link>
        )}
      </div>

      <div className="v2-side-manage" id={`${prefix}-manage-block`}>
        <div className="v2-side-manage__head">
          <FolderOpen size={15} aria-hidden="true" />
          <b>本地库管理</b>
        </div>
        <p id={`${prefix}-manage-summary`}>
          {localLibrary
            ? `${localLibrary.works} 部本地作品 · 已下载 ${localLibrary.downloadedCount} 部`
            : "正在读取本地库统计…"}
          {localLibrary ? <><br />占用 {formatBytes(localLibrary.bytes)}</> : null}
        </p>
        <button
          type="button"
          id={`${prefix}-manage-btn`}
          className="v2-button v2-button--outline v2-button--sm"
          onClick={() => onOpenManage(`${prefix}-manage-btn`)}
        >
          <Info size={14} aria-hidden="true" /> 打开管理
        </button>
      </div>

      {meta.failed && <div className="v2-side-warning">部分侧栏元数据读取失败，已保留可用筛选项。</div>}
    </div>
  );
}

function ActiveFilterChips({
  params,
  meta,
  facets,
  videoMode,
  onRemove,
  onClearAll,
}: {
  params: LibraryParams;
  meta: SidebarMeta;
  facets: { subjects: V2FacetValue[]; series: V2FacetValue[]; collections: V2FacetValue[] };
  videoMode: boolean;
  onRemove: (key: string, focusId: string) => void;
  onClearAll: (focusId: string) => void;
}) {
  const chips: { key: string; label: string; value: string }[] = [];
  for (const { key, label, options } of SEARCH_FILTERS) {
    const value = Object.entries(options).find(([id]) => id === params[key])?.[1];
    if (value) chips.push({ key, label, value });
  }
  if (params.sort !== (videoMode && params.q ? "relevance" : "title")) chips.push({ key: "sort", label: "排序", value: sortLabel(params.sort, videoMode) });
  if (params.scope === "local") chips.push({ key: "scope", label: "范围", value: videoMode ? "本地视频" : "本地库" });
  if (params.scope === "favorites") chips.push({ key: "scope", label: "范围", value: videoMode ? "收藏的视频" : "我的收藏" });
  if (params.scope === "history") chips.push({ key: "scope", label: "范围", value: videoMode ? "历史视频" : "历史作品" });
  if (params.tag) chips.push({ key: "tag", label: "标签", value: params.tag });
  if (params.q) chips.push({ key: "q", label: "搜索", value: params.q });
  if (params.mediaType) chips.push({ key: "mediaType", label: "类型", value: mediaTypeLabel(params.mediaType) });
  if (params.treeCategory) chips.push({ key: "treeCategory", label: "分类", value: params.treeCategory });
  if (params.category) chips.push({ key: "category", label: "类别", value: categoryLabel(params.category) });
  if (params.subjectId) {
    const creator = meta.creators.find((item) => item.subjectId === params.subjectId);
    const source = meta.sources.find((item) => item.subjectId === params.subjectId);
    const facet = facets.subjects.find((item) => item.value === params.subjectId);
    chips.push({
      key: "subjectId",
      label: creator ? "作者" : source ? "来源" : "主体",
      value: creator?.displayName ?? source?.displayName ?? facet?.label ?? "已选主体",
    });
  }
  if (params.seriesId) {
    const series = meta.series.find((item) => item.seriesId === params.seriesId);
    const facet = facets.series.find((item) => item.value === params.seriesId);
    chips.push({ key: "seriesId", label: "系列", value: series?.title ?? facet?.label ?? "已选系列" });
  }
  if (params.collectionId) {
    const collection = meta.collections.find((item) => item.collectionId === params.collectionId);
    const facet = facets.collections.find((item) => item.value === params.collectionId);
    chips.push({ key: "collectionId", label: "合集", value: collection?.title ?? facet?.label ?? "已选合集" });
  }
  if (!chips.length) return null;
  return (
    <div className="v2-active-filters" id="active-filters" aria-label="当前筛选">
      {chips.map((chip) => (
        <button
          key={chip.key}
          type="button"
          id={`active-chip-${chip.key}`}
          className="v2-active-chip"
          aria-label={`移除筛选：${chip.label} ${chip.value}`}
          onClick={() => onRemove(chip.key, `active-chip-${chip.key}`)}
        >
          <b>{chip.label}</b>
          <span>{chip.value}</span>
          <X size={12} aria-hidden="true" />
        </button>
      ))}
      <button
        type="button"
        id="clear-all-filters"
        className="v2-text-btn"
        onClick={() => onClearAll("results-heading")}
      >
        清除全部
      </button>
    </div>
  );
}

function LibraryToolbar({
  params,
  data,
  meta,
  facets,
  videoMode,
  isMobile,
  onSearch,
  onPatch,
  onRemoveChip,
  onClearAll,
  onOpenFilter,
  searchDraft,
  onSearchDraftChange,
  searchAssist,
}: {
  params: LibraryParams;
  data: { total: number; page: number; totalPages: number; items: unknown[]; facets: { mediaTypes: V2FacetValue[]; subjects: V2FacetValue[]; series: V2FacetValue[]; collections: V2FacetValue[] } };
  meta: SidebarMeta;
  facets: { mediaTypes: V2FacetValue[]; subjects: V2FacetValue[]; series: V2FacetValue[]; collections: V2FacetValue[] };
  videoMode: boolean;
  isMobile: boolean;
  onSearch: (value: string, focusId: string) => void;
  onPatch: (patch: Partial<LibraryParams>, focusId: string) => void;
  onRemoveChip: (key: string, focusId: string) => void;
  onClearAll: (focusId: string) => void;
  onOpenFilter: () => void;
  searchDraft: string;
  onSearchDraftChange: (value: string) => void;
  searchAssist?: SearchAssistController | null;
}) {
  const typeCounts = new Map(facets.mediaTypes.map((item) => [item.value, item.count]));
  const activeCount = [
    params.scope !== "all" ? params.scope : "",
    ...SEARCH_FILTERS.map(({ key }) => params[key]),
    params.tag, params.q, params.mediaType, params.treeCategory, params.category,
    params.subjectId, params.seriesId, params.collectionId,
  ].filter(Boolean).length;

  const submitSearch = (event: FormEvent) => {
    event.preventDefault();
    onSearch(searchDraft.trim(), "library-search-input");
  };

  return (
    <div className="v2-library-toolbar">
      <div className="v2-toolbar-row">
        <form className="v2-library-search" role="search" onSubmit={submitSearch} ref={searchAssist?.rootRef}>
          <Search size={16} className="v2-library-search__icon" aria-hidden="true" />
          <input
            id="library-search-input"
            type="search"
            value={searchDraft}
            onChange={(event) => {
              onSearchDraftChange(event.target.value);
              searchAssist?.noteInputChange();
            }}
            onFocus={() => searchAssist?.openPanel()}
            onKeyDown={searchAssist?.onKeyDown}
            placeholder={videoMode ? "搜索视频标题、文件名、目录、作者或系列…" : "搜索标题、文件名、作者或系列…"}
            aria-label={videoMode ? "搜索视频" : "搜索作品库"}
            autoComplete="off"
            spellCheck={false}
            enterKeyHint="search"
            inputMode="search"
            aria-autocomplete={searchAssist ? "list" : undefined}
            aria-expanded={searchAssist ? searchAssist.open : undefined}
            aria-controls={searchAssist ? "library-search-assist-panel" : undefined}
          />
          {searchDraft && (
            <button
              type="button"
              className="v2-library-search__clear"
              aria-label="清除作品库搜索"
              onClick={() => {
                onSearchDraftChange("");
                onSearch("", "library-search-input");
              }}
            >
              <X size={14} aria-hidden="true" />
            </button>
          )}
          {searchAssist && <SearchAssistPanel assist={searchAssist} idPrefix="library-search-assist" />}
        </form>
        <button
          type="button"
          id="open-filter-btn"
          className="v2-button v2-button--outline v2-filter-toggle"
          onClick={onOpenFilter}
          aria-label="打开筛选"
        >
          <ListFilter size={15} aria-hidden="true" />
          筛选
          {activeCount > 0 && <span className="v2-filter-badge">{activeCount}</span>}
        </button>
      </div>

      <div className="v2-toolbar-row v2-toolbar-row--second">
        <div className="v2-type-chips" role="group" aria-label="媒体类型">
          <button
            type="button"
            id="type-chip-all"
            className={`v2-type-chip${params.mediaType === "" ? " is-active" : ""}`}
            aria-pressed={params.mediaType === ""}
            onClick={() => onPatch({ mediaType: "" }, "type-chip-all")}
          >
            全部
          </button>
          {MEDIA_TYPES.map((mediaType) => {
            const count = typeCounts.get(mediaType);
            const isActive = params.mediaType === mediaType;
            return (
              <button
                key={mediaType}
                type="button"
                id={`type-chip-${mediaType}`}
                className={`v2-type-chip${isActive ? " is-active" : ""}`}
                aria-pressed={isActive}
                onClick={() => onPatch({ mediaType: isActive ? "" : mediaType }, `type-chip-${mediaType}`)}
              >
                {mediaTypeLabel(mediaType)}
                {count !== undefined && <span>{count}</span>}
              </button>
            );
          })}
        </div>
        <label className="v2-sort-select">
          <span>排序</span>
          <select
            id="library-sort"
            value={params.sort}
            onChange={(event) => onPatch({ sort: event.target.value as LibraryParams["sort"] }, "library-sort")}
            aria-label={videoMode ? "视频排序" : "作品排序"}
          >
            {(videoMode ? VIDEO_SORTS : WORK_SORTS).filter((option) => params.q || option.value !== "relevance").map((option) => (
              <option key={option.value} value={option.value}>{option.label}</option>
            ))}
          </select>
        </label>
        {params.sort === "random" && (
          <button type="button" className="v2-text-btn" onClick={() => onPatch({ sort: "random" }, "library-sort")}>换一批</button>
        )}
        {isMobile && (
          <span className="v2-toolbar-count">共 {data.total} {videoMode ? "条" : "部"}</span>
        )}
      </div>

      <ActiveFilterChips
        params={params}
        meta={meta}
        facets={facets}
        videoMode={videoMode}
        onRemove={onRemoveChip}
        onClearAll={onClearAll}
      />
    </div>
  );
}

function WorkCover({ workId, title, className }: { workId: string; title: string; className: string }) {
  const [state, setState] = useState<"loading" | "loaded" | "error">("loading");
  return (
    <ViewportImage
      className={`${className}${state === "loaded" ? " is-loaded" : ""}`}
      data-cover-state={state}
      src={client.v2.workCoverUrl(workId)}
      alt={`${title} 封面`}
      decoding="async"
      draggable={false}
      onLoad={() => setState("loaded")}
      onError={() => setState("error")}
    />
  );
}

function WorkFavoriteButton({
  id,
  workId,
  title,
  favorited,
  busy,
  ready,
  onToggle,
  className = "",
  showLabel = false,
}: {
  id: string;
  workId: string;
  title: string;
  favorited: boolean;
  busy: boolean;
  ready: boolean;
  onToggle: (workId: string, triggerId: string) => void;
  className?: string;
  showLabel?: boolean;
}) {
  const disabled = !ready || busy;
  return (
    <button
      type="button"
      id={id}
      className={`v2-work-fav-btn${favorited ? " is-fav" : ""}${className ? ` ${className}` : ""}`}
      aria-pressed={favorited}
      aria-label={favorited ? `取消收藏：${title}` : `收藏：${title}`}
      aria-busy={busy || undefined}
      disabled={disabled}
      onClick={(event) => {
        event.preventDefault();
        event.stopPropagation();
        if (!disabled) onToggle(workId, id);
      }}
    >
      <Heart size={15} fill={favorited ? "currentColor" : "none"} aria-hidden="true" />
      {showLabel && <span>{busy ? "更新中…" : favorited ? "已收藏" : "收藏"}</span>}
    </button>
  );
}

function progressNavState(kind: "comic" | "video") {
  return { v2Return: true, ...(kind === "comic" ? { v2ReaderFromList: true } : { v2PlayerFromList: true }) };
}

function WorkProgressOverlay({ progress }: { progress: WorkProgressSummary }) {
  return (
    <div className="v2-work-card__progress" data-kind={progress.kind}>
      <span className="v2-work-card__progress-text">
        {progress.shortLabel}
      </span>
      <span className="v2-progress-track" aria-hidden="true">
        <span style={{ width: `${Math.max(0, Math.min(100, progress.percent))}%` }} />
      </span>
    </div>
  );
}

function WorkCard({
  work,
  feature = false,
  index,
  progress,
  favorited,
  favoriteBusy,
  favoriteReady,
  onToggleFavorite,
  onOpen,
}: {
  work: V2WorkSummary;
  feature?: boolean;
  index: number;
  progress: WorkProgressSummary | null;
  favorited: boolean;
  favoriteBusy: boolean;
  favoriteReady: boolean;
  onToggleFavorite: (workId: string, triggerId: string) => void;
  onOpen: (id: string, focusId: string) => void;
}) {
  const primary = primaryMediaType(work);
  const singleVideo = work.itemCount === 1 && primary === "video";
  return (
    <article className={`v2-work-card${feature ? " v2-work-card--feature" : ""}`} id={`work-card-${work.workId}`}>
      <Link
        to={singleVideo ? videoLink(work.workId) : workLink(work.workId)}
        id={`work-open-${work.workId}`}
        className="v2-work-card__main"
        state={singleVideo ? progressNavState("video") : { v2Return: true }}
        onClick={(event) => onOpen(work.workId, event.currentTarget.id)}
      >
        <div className={`v2-work-card__visual v2-work-card__visual--${primary || "empty"}`}>
          <WorkCover workId={work.workId} title={work.title} className="v2-work-card__cover" />
          <div className="v2-work-card__visual-top">
            <span className="v2-work-card__type-icon" aria-hidden="true">
              {primary ? <MediaIcon mediaType={primary} size={feature ? 28 : 20} /> : <LibraryBig size={feature ? 28 : 20} />}
            </span>
            <span className="v2-work-card__index">{String(index).padStart(2, "0")}</span>
          </div>
          <div className="v2-work-card__visual-body">
            <span className="v2-work-card__type-label">
              {primary ? `${mediaTypeLabel(primary)}条目` : "暂无媒体"}
            </span>
            <span className="v2-work-card__visual-stats">
              {work.itemCount} 个文件 · {formatBytes(work.itemBytes)}
            </span>
          </div>
          <div className="v2-work-card__visual-badges">
            <MediaBadges work={work} />
          </div>
          {progress && <WorkProgressOverlay progress={progress} />}
        </div>
        <div className="v2-work-card__copy">
          <div className="v2-work-card__kicker">
            <span>{categoryLabel(work.category)}</span>
            {work.treeCategory && <span>{work.treeCategory}</span>}
          </div>
          <h3 className="v2-work-card__title">{work.title}</h3>
          <p className="v2-work-card__summary">
            {work.subject
              ? `${subjectRoleLabel(work.subject.subjectType)} · ${work.subject.displayName}`
              : "未关联作者 / 来源"}
            {work.series ? ` · ${work.series.title}` : ""}
          </p>
          <span className="v2-work-card__cta">
            {singleVideo ? "播放视频" : "查看作品"} <ArrowRight size={14} aria-hidden="true" />
          </span>
        </div>
      </Link>
      <div className="v2-work-card__foot">
        <WorkMetaLinks work={work} />
        <div className="v2-work-card__actions">
          {progress && (
            <Link
              to={progress.to}
              state={progressNavState(progress.kind)}
              id={`work-resume-${work.workId}`}
              className="v2-work-card__resume"
              aria-label={`${progress.label}：${work.title}，${progress.detail}，${progress.shortLabel}`}
            >
              {progress.kind === "comic" ? <BookOpen size={13} aria-hidden="true" /> : <Play size={13} aria-hidden="true" />}
              {progress.label}
            </Link>
          )}
          <WorkFavoriteButton
            id={`work-fav-${work.workId}`}
            workId={work.workId}
            title={work.title}
            favorited={favorited}
            busy={favoriteBusy}
            ready={favoriteReady}
            onToggle={onToggleFavorite}
            className="v2-work-card__fav"
          />
        </div>
      </div>
    </article>
  );
}

function QuickRow({
  work,
  selected,
  flash,
  isMobile,
  progress,
  favorited,
  favoriteBusy,
  favoriteReady,
  onToggleFavorite,
  onSelect,
  onOpen,
  onKeyNavigate,
}: {
  work: V2WorkSummary;
  selected: boolean;
  flash?: boolean;
  isMobile: boolean;
  progress: WorkProgressSummary | null;
  favorited: boolean;
  favoriteBusy: boolean;
  favoriteReady: boolean;
  onToggleFavorite: (workId: string, triggerId: string) => void;
  onSelect: (work: V2WorkSummary) => void;
  onOpen: (work: V2WorkSummary) => void;
  onKeyNavigate: (event: KeyboardEvent<HTMLButtonElement>, work: V2WorkSummary) => void;
}) {
  const primary = primaryMediaType(work);
  const singleVideo = work.itemCount === 1 && primary === "video";
  return (
    <div className={`v2-quick-row-wrap${selected ? " is-selected" : ""}${progress ? " v2-quick-row-wrap--progress" : ""}`} role="presentation">
      <button
        type="button"
        id={`quick-row-${work.workId}`}
        className={`v2-quick-row${selected ? " is-selected" : ""}${flash ? " is-located" : ""}`}
        role="option"
        aria-selected={selected}
        onClick={() => singleVideo ? onOpen(work) : onSelect(work)}
        onDoubleClick={() => onOpen(work)}
        onKeyDown={(event) => onKeyNavigate(event, work)}
        title={singleVideo ? "播放视频" : isMobile ? undefined : "单击预览；双击或按「打开作品」进入详情"}
      >
        <span className={`v2-quick-row__type v2-quick-row__type--${primary || "empty"}`} aria-hidden="true">
          {primary ? <MediaIcon mediaType={primary} size={18} /> : <LibraryBig size={18} />}
        </span>
        <span className="v2-quick-row__body">
          <span className="v2-quick-row__title-row">
            <span className="v2-quick-row__title">{work.title}</span>
            {favorited && (
              <Heart size={12} className="v2-quick-row__fav-mark" fill="currentColor" aria-label="已收藏" />
            )}
          </span>
          <span className="v2-quick-row__sub">
            {categoryLabel(work.category)}
            {work.subject ? ` · ${work.subject.displayName}` : ""}
            {work.series ? ` · ${work.series.title}` : ""}
          </span>
          <span className="v2-quick-row__meta">
            {workMediaSummary(work)} · {formatBytes(work.itemBytes)}
          </span>
          {progress && (
            <span className="v2-quick-row__progress" data-kind={progress.kind}>
              <span className="v2-progress-track" aria-hidden="true">
                <span style={{ width: `${Math.max(0, Math.min(100, progress.percent))}%` }} />
              </span>
              <em>{progress.shortLabel}</em>
            </span>
          )}
        </span>
        <ArrowRight size={15} className="v2-quick-row__chevron" aria-hidden="true" />
      </button>
      <span className="v2-quick-row__actions">
        {progress && (
          <Link
            to={progress.to}
            state={progressNavState(progress.kind)}
            id={`quick-resume-${work.workId}`}
            className="v2-quick-row__action v2-quick-row__resume"
            aria-label={`${progress.label}：${work.title}，${progress.detail}，${progress.shortLabel}`}
            title={progress.label}
          >
            {progress.kind === "comic" ? <BookOpen size={15} aria-hidden="true" /> : <Play size={15} aria-hidden="true" />}
          </Link>
        )}
        <WorkFavoriteButton
          id={`quick-fav-${work.workId}`}
          workId={work.workId}
          title={work.title}
          favorited={favorited}
          busy={favoriteBusy}
          ready={favoriteReady}
          onToggle={onToggleFavorite}
          className="v2-quick-row__action"
        />
      </span>
    </div>
  );
}

function Inspector({
  work,
  idPrefix,
  returnFocusId,
  hideHeading = false,
  progress,
  favorited,
  favoriteReady,
  favoriteBusy,
  favoriteError,
  downloadAvailable,
  downloadBusy,
  downloadError,
  previewActive = true,
  onToggleFavorite,
  onDownload,
}: {
  work: V2WorkSummary | null;
  idPrefix: string;
  returnFocusId?: string;
  hideHeading?: boolean;
  previewActive?: boolean;
  progress: WorkProgressSummary | null;
  favorited: boolean;
  favoriteReady: boolean;
  favoriteBusy: boolean;
  favoriteError: string | null;
  downloadAvailable?: boolean;
  downloadBusy?: boolean;
  downloadError?: string | null;
  onToggleFavorite: (workId: string, triggerId: string) => void;
  onDownload?: () => void;
}) {
  if (!work) {
    return (
      <div className="v2-inspector-empty">
        <Columns3 size={28} aria-hidden="true" />
        <h3>选择一部作品</h3>
        <p>从中间列表选择作品，这里会显示封面、阅读与播放进度以及快捷操作。</p>
      </div>
    );
  }
  const primary = primaryMediaType(work);
  const favoriteDisabled = !favoriteReady || favoriteBusy;
  return (
    <div className="v2-inspector-card" id={`${idPrefix}-card`} data-work-id={work.workId}>
      <div className={`v2-inspector-hero v2-inspector-hero--${primary || "empty"}`}>
        <WorkCover workId={work.workId} title={work.title} className="v2-inspector-cover" />
        <WorkQuickPreview
          workId={work.workId}
          hasVideo={work.mediaTypes.some((entry) => entry.mediaType === "video" && entry.itemCount > 0)}
          active={previewActive}
          className="v2-inspector-preview"
        />
        <span className="v2-inspector-hero__icon" aria-hidden="true">
          {primary ? <MediaIcon mediaType={primary} size={26} /> : <LibraryBig size={26} />}
        </span>
        <div>
          <div className="v2-inspector-hero__eyebrow">
            {categoryLabel(work.category)}{work.treeCategory ? ` · ${work.treeCategory}` : ""}
          </div>
          <div className="v2-inspector-hero__types"><MediaBadges work={work} /></div>
        </div>
      </div>
      <div className="v2-inspector-body">
        {!hideHeading && (
          <div className="v2-inspector-heading">
            <div>
              <h2>{work.title}</h2>
            </div>
          </div>
        )}
        <div className="v2-inspector-links">
          {work.subject && (
            <Link
              to={subjectLink(work.subject.subjectId)}
              className="v2-meta-link"
              id={`${idPrefix}-subject-link`}
              data-return-focus={returnFocusId}
            >
              <User size={13} aria-hidden="true" /> {subjectRoleLabel(work.subject.subjectType)} · {work.subject.displayName}
            </Link>
          )}
          {work.series && (
            <Link
              to={seriesLink(work.series.seriesId)}
              className="v2-meta-link"
              id={`${idPrefix}-series-link`}
              data-return-focus={returnFocusId}
            >
              <Layers size={13} aria-hidden="true" /> {work.series.title}
            </Link>
          )}
          {work.collections.map((collection) => (
            <Link
              key={collection.collectionId}
              to={collectionLink(collection.collectionId)}
              className="v2-meta-link"
              id={`${idPrefix}-collection-${collection.collectionId}`}
              data-return-focus={returnFocusId}
            >
              <FolderOpen size={13} aria-hidden="true" /> {collection.title}
            </Link>
          ))}
        </div>
        <div className="v2-inspector-stats">
          <div><b>{work.itemCount}</b><span>文件数</span></div>
          <div><b>{formatBytes(work.itemBytes)}</b><span>总体积</span></div>
          <div><b>{work.collections.length}</b><span>所属合集</span></div>
        </div>
        {progress && (
          <div className="v2-inspector-progress" id={`${idPrefix}-progress`} data-kind={progress.kind}>
            <div className="v2-inspector-progress__top">
              <span>
                {progress.kind === "comic" ? <BookOpen size={13} aria-hidden="true" /> : <Play size={13} aria-hidden="true" />}
                {progress.label}
              </span>
              <b>{progress.shortLabel}</b>
            </div>
            <span className="v2-progress-track" aria-hidden="true">
              <span style={{ width: `${Math.max(0, Math.min(100, progress.percent))}%` }} />
            </span>
            <p>{progress.detail}</p>
          </div>
        )}
        <div className="v2-inspector-media">
          <div className="v2-inspector-label">媒体构成</div>
          {work.mediaTypes.length ? (
            <ul>
              {work.mediaTypes.map((entry) => (
                <li key={entry.mediaType}>
                  <span><MediaIcon mediaType={entry.mediaType} size={14} /> {mediaTypeLabel(entry.mediaType)}</span>
                  <em>{entry.itemCount} 个 · {formatBytes(entry.itemBytes)}</em>
                </li>
              ))}
            </ul>
          ) : (
            <p className="v2-meta-muted">无媒体文件</p>
          )}
        </div>
        <div className="v2-inspector-actions">
          {progress && (
            <Link
              to={progress.to}
              id={`${idPrefix}-resume-btn`}
              className="v2-button v2-button--primary"
              data-return-focus={returnFocusId}
              state={progressNavState(progress.kind)}
            >
              {progress.kind === "comic" ? <BookOpen size={15} aria-hidden="true" /> : <Play size={15} aria-hidden="true" />}
              {progress.label}
            </Link>
          )}
          <Link
            to={workLink(work.workId)}
            id={`${idPrefix}-open-btn`}
            className={`v2-button ${progress ? "v2-button--outline" : "v2-button--primary"}`}
            data-return-focus={returnFocusId}
            state={{ v2Return: true }}
          >
            <ExternalLink size={15} aria-hidden="true" /> 打开作品
          </Link>
          <button
            type="button"
            id={`${idPrefix}-fav-btn`}
            className={`v2-button v2-button--outline v2-inspector-fav${favorited ? " is-fav" : ""}`}
            aria-pressed={favorited}
            aria-busy={favoriteBusy}
            aria-disabled={favoriteDisabled}
            disabled={favoriteDisabled}
            aria-label={favorited ? `取消收藏：${work.title}` : `收藏：${work.title}`}
            onClick={() => { if (!favoriteDisabled) onToggleFavorite(work.workId, `${idPrefix}-fav-btn`); }}
          >
            <Heart size={15} fill={favorited ? "currentColor" : "none"} aria-hidden="true" />
            {favoriteBusy ? "更新中…" : favorited ? "已收藏" : "收藏"}
          </button>
          {downloadAvailable && onDownload && (
            <button
              type="button"
              id={`${idPrefix}-download-btn`}
              className="v2-button v2-button--outline v2-inspector-download"
              aria-busy={Boolean(downloadBusy)}
              aria-disabled={Boolean(downloadBusy)}
              aria-label={`下载到本地：${work.title}`}
              onClick={() => { if (!downloadBusy) onDownload(); }}
            >
              {downloadBusy ? (
                <LoaderCircle size={15} className="v2-spin" aria-hidden="true" />
              ) : (
                <Download size={15} aria-hidden="true" />
              )}
              {downloadBusy ? "读取来源…" : "下载到本地"}
            </button>
          )}
        </div>
        {favoriteError && <p className="v2-inline-error" id={`${idPrefix}-fav-error`} role="alert">{favoriteError}</p>}
        {downloadError && (
          <p className="v2-inline-error" id={`${idPrefix}-download-error`} role="alert">
            <AlertCircle size={14} aria-hidden="true" /> {downloadError}
          </p>
        )}
      </div>
    </div>
  );
}

export default function V2LibraryPage() {
  const { openLocalLibraryManage } = useV2OverlayContext();
  const { userId } = useAuth();
  const scope = usePublicAdmin();
  const isAdmin = Boolean(scope);
  const isolatedState = useIsolatedPreview();
  const showLegacyOnline = !isolatedState.isolated;
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const params = useMemo(() => parseLibraryParams(searchParams), [searchParams]);
  const [searchDraft, setSearchDraft] = useState(params.q);
  useEffect(() => {
    setSearchDraft(params.q);
  }, [params.q]);
  const isMobile = useMediaQuery("(max-width: 900px)");
  const pageRef = useRef<HTMLDivElement>(null);
  const [filterOpen, setFilterOpen] = useState(false);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [flashWorkId, setFlashWorkId] = useState("");
  const [downloadDialog, setDownloadDialog] = useState<{
    workId: string;
    focusId: string;
    scrollY: number;
    target: OnlineDownloadTarget;
  } | null>(null);
  const [downloadPhase, setDownloadPhase] = useState<OnlineDownloadPhase>("confirm");
  const [downloadResolving, setDownloadResolving] = useState("");
  const [downloadError, setDownloadError] = useState<string | null>(null);
  const downloadOpRef = useRef(0);
  const sheetWorkIdRef = useRef<string>("");
  const sheetScrollYRef = useRef<number | null>(null);
  const sheetSwipeRef = useRef<{ y: number; t: number; id: number } | null>(null);
  const locateMarkerRef = useRef("");
  const leavingRef = useRef(false);
  const pendingScrollRef = useRef<number | null>(null);
  const pendingFocusRef = useRef<string | null>(null);
  const restoredMarkerRef = useRef("");
  const focusStateRef = useRef("");
  const meta = useSidebarMeta();
  const localLibraryQuery = useAsyncData(() => client.v2.localLibrary(), []);
  const localLibrary = localLibraryQuery.data;
  const { summary } = useUserData();

  const videoMode = params.mediaType === "video";
  const workParams = libraryApiParams(params);
  const videoParams = videoMode ? videoLibraryApiParams(params) : null;
  const queryParams = videoMode ? videoParams : workParams;
  const queryParamsKey = JSON.stringify(queryParams);
  // Only check the same scoped list's unknown bucket after an empty range search.
  const countUnknownDuration = async (total: number) => {
    if (total || !params.duration || params.duration === "unknown") return 0;
    const unknown = { duration: "unknown" as const, page: 1, pageSize: 1 };
    try {
      const result = videoParams
        ? await client.v2.videos({ ...videoParams, ...unknown })
        : await client.v2.works({ ...workParams, ...unknown });
      return result.total;
    } catch {
      // The original empty result remains usable if the extra lookup fails.
      return null;
    }
  };
  const worksQuery = useAsyncData(
    async () => {
      if (videoMode && videoParams) {
        const result = await client.v2.videos(videoParams);
        return {
          key: queryParamsKey,
          result: {
            mode: "video" as const,
            key: queryParamsKey,
            items: [] as V2WorkSummary[],
            videos: result.items ?? [],
            unknownDuration: await countUnknownDuration(result.total),
            total: result.total,
            page: result.page,
            pageSize: result.pageSize,
            totalPages: result.totalPages,
            totalBytes: result.totalBytes ?? 0,
            facets: {
              categories: result.facets?.categories ?? [],
              treeCategories: result.facets?.treeCategories ?? [],
              mediaTypes: [{ value: "video", count: result.total }],
              subjects: [] as V2FacetValue[],
              series: [] as V2FacetValue[],
              collections: [] as V2FacetValue[],
            },
          },
        };
      }
      const result = await client.v2.works(workParams);
      return {
        key: queryParamsKey,
        result: {
          mode: "work" as const,
          key: queryParamsKey,
          items: result.items ?? [],
          videos: [] as V2VideoListItem[],
          unknownDuration: await countUnknownDuration(result.total),
          total: result.total,
          page: result.page,
          pageSize: result.pageSize,
          totalPages: result.totalPages,
          totalBytes: 0,
          facets: {
            categories: result.facets?.categories ?? [],
            treeCategories: result.facets?.treeCategories ?? [],
            mediaTypes: result.facets?.mediaTypes ?? [],
            subjects: result.facets?.subjects ?? [],
            series: result.facets?.series ?? [],
            collections: result.facets?.collections ?? [],
          },
        },
      };
    },
    [queryParamsKey, videoMode],
  );
  const works = { ...worksQuery, data: worksQuery.data?.result ?? null };
  const dataKey = worksQuery.data?.key ?? "";
  // Enrich visible works with the account's favorites and latest progress.
  // Continue entries are ordered newest first; fetching every page keeps older
  // works accurate instead of treating anything past page one as unstarted.
  const continueQuery = useAsyncData(async () => {
    const first = await client.v2.continueList({ page: 1, pageSize: 100 });
    const totalPages = Math.max(1, first.totalPages);
    if (totalPages === 1) return first.items;
    const rest = await Promise.all(
      Array.from({ length: totalPages - 1 }, (_, index) =>
        client.v2.continueList({ page: index + 2, pageSize: 100 }),
      ),
    );
    return [...first.items, ...rest.flatMap((page) => page.items)];
  }, ["continue-unified"], !videoMode);
  const continueEntries = continueQuery.data ?? [];
  const continueByWork = useMemo(() => buildWorkProgressMap(continueEntries), [continueEntries]);

  const favoritesQuery = useAsyncData(async () => {
    const first = await client.v2.favorites({ type: "work", page: 1, pageSize: 100 });
    const totalPages = Math.max(1, first.totalPages);
    const items = [...first.items];
    if (totalPages > 1) {
      const rest = await Promise.all(
        Array.from({ length: totalPages - 1 }, (_, index) =>
          client.v2.favorites({ type: "work", page: index + 2, pageSize: 100 }),
        ),
      );
      for (const page of rest) items.push(...page.items);
    }
    return new Set(items.filter((item) => item.targetType === "work").map((item) => item.workId));
  }, ["library-work-favorites"], !videoMode);
  const favoriteIds = favoritesQuery.data ?? null;
  const favoritesReady = favoriteIds !== null;
  const [favoriteOverrides, setFavoriteOverrides] = useState<Record<string, boolean>>({});
  const [favoritePending, setFavoritePending] = useState<Record<string, boolean>>({});
  const [favoriteError, setFavoriteError] = useState<{ workId: string; message: string } | null>(null);
  const favoriteOpsRef = useRef<Record<string, number>>({});

  const data = works.data;
  const dataCurrent = Boolean(data) && dataKey === queryParamsKey;
  const items = data?.items ?? [];
  const videoItems = data?.videos ?? [];
  const [videoCoverErrors, setVideoCoverErrors] = useState<Record<string, boolean>>({});
  const videoMetaMap = useVideoMetaProbe(videoMode ? videoItems : undefined);
  const selectedWork = useMemo(() => {
    if (!data || videoMode || params.layout !== "C") return null;
    return data.items.find((item) => item.workId === params.selected) ?? data.items[0] ?? null;
  }, [data, videoMode, params.layout, params.selected]);
  const sheetWork = useMemo(() => {
    if (!data || videoMode || !sheetWorkIdRef.current) return null;
    return data.items.find((item) => item.workId === sheetWorkIdRef.current) ?? null;
  }, [data, videoMode, sheetOpen]);

  const selectedWorkId = selectedWork?.workId ?? "";
  const workDetailQuery = useAsyncData(
    () => client.v2.work(selectedWorkId),
    [selectedWorkId],
    Boolean(isAdmin && !videoMode && selectedWorkId && params.layout === "C"),
  );
  const selectedOnlineOrigins = workDetailQuery.data?.workId === selectedWorkId
    ? workDetailQuery.data.onlineOrigins ?? []
    : [];
  const inspectorFavorited = selectedWork ? Boolean(
    selectedWork.workId in favoriteOverrides
      ? favoriteOverrides[selectedWork.workId]
      : favoriteIds?.has(selectedWork.workId),
  ) : false;
  const inspectorFavoriteBusy = selectedWork ? Boolean(favoritePending[selectedWork.workId]) : false;
  const inspectorProgress = selectedWork ? continueByWork.get(selectedWork.workId) ?? null : null;
  const sheetProgress = sheetWork ? continueByWork.get(sheetWork.workId) ?? null : null;
  const sheetFavorited = sheetWork ? Boolean(
    sheetWork.workId in favoriteOverrides
      ? favoriteOverrides[sheetWork.workId]
      : favoriteIds?.has(sheetWork.workId),
  ) : false;
  const sheetFavoriteBusy = sheetWork ? Boolean(favoritePending[sheetWork.workId]) : false;
  const isWorkFavorited = (workId: string) => Boolean(
    workId in favoriteOverrides ? favoriteOverrides[workId] : favoriteIds?.has(workId),
  );
  const isFavoriteBusy = (workId: string) => Boolean(favoritePending[workId]);

  useLayoutEffect(() => {
    setDownloadDialog(null);
    setDownloadResolving("");
    setDownloadError(null);
    return () => { downloadOpRef.current += 1; };
  }, [scope]);

  useEffect(() => {
    downloadOpRef.current += 1;
    setDownloadResolving("");
    setDownloadError(null);
  }, [selectedWorkId]);

  const toggleWorkFavorite = async (workId: string, triggerId: string) => {
    if (!favoritesReady || favoritePending[workId]) return;
    const current = workId in favoriteOverrides ? favoriteOverrides[workId] : Boolean(favoriteIds?.has(workId));
    const next = !current;
    const op = (favoriteOpsRef.current[workId] ?? 0) + 1;
    favoriteOpsRef.current[workId] = op;
    setFavoritePending((previous) => ({ ...previous, [workId]: true }));
    setFavoriteOverrides((previous) => ({ ...previous, [workId]: next }));
    setFavoriteError(null);
    try {
      if (next) await client.v2.setWorkFavorite(workId);
      else await client.v2.deleteWorkFavorite(workId);
      notifyUserDataChanged();
      if (params.favorite || params.scope === "favorites") worksQuery.reload();
    } catch (error) {
      if (favoriteOpsRef.current[workId] === op) {
        setFavoriteOverrides((previous) => ({ ...previous, [workId]: current }));
        setFavoriteError({ workId, message: errorMessage(error) });
      }
    } finally {
      if (favoriteOpsRef.current[workId] === op) {
        setFavoritePending((previous) => {
          const copy = { ...previous };
          delete copy[workId];
          return copy;
        });
        window.requestAnimationFrame(() => {
          const button = document.getElementById(triggerId);
          if (button instanceof HTMLElement && !button.hasAttribute("disabled")) {
            button.focus({ preventScroll: true });
          }
        });
      }
    }
  };

  const closeLibraryDownload = useCallback(() => {
    if (!downloadDialog || downloadPhase === "progress") return;
    const { scrollY, focusId } = downloadDialog;
    setDownloadDialog(null);
    setDownloadPhase("confirm");
    scheduleScrollRestore(scrollY, focusId, "results-heading");
  }, [downloadDialog, downloadPhase]);

  const refreshLibraryDownload = useCallback(() => {
    localLibraryQuery.reload();
  }, [localLibraryQuery.reload]);

  const openLibraryDownload = async (work: V2WorkSummary) => {
    if (isolatedState.isolated || !isAdmin || downloadResolving) return;
    const detail = workDetailQuery.data;
    const origins = detail && detail.workId === work.workId ? detail.onlineOrigins ?? [] : [];
    if (!origins.length) {
      setDownloadError("该作品没有已启用的在线来源。");
      return;
    }
    const origin = origins[0];
    const op = ++downloadOpRef.current;
    const scrollY = sheetOpen && sheetScrollYRef.current !== null ? sheetScrollYRef.current : window.scrollY;
    const focusId = `quick-row-${work.workId}`;
    setDownloadError(null);
    setDownloadResolving(work.workId);
    if (sheetOpen) {
      setSheetOpen(false);
      sheetScrollYRef.current = null;
    }
    invalidateOnlineDetail(origin.sourceId, origin.itemId);
    try {
      const [sources, payload] = await Promise.all([
        fetchOnlineSources(),
        fetchOnlineDetail(origin.sourceId, origin.itemId),
      ]);
      if (downloadOpRef.current !== op) return;
      const source = sources.find((entry) => entry.id === origin.sourceId);
      if (!source) throw new Error("在线源已停用或不可用。");
      const episodes = onlineEpisodes(payload);
      const episode = episodes.find((entry) => entry.id === origin.episodeId)
        ?? (origin.episodeId ? null : episodes[0] ?? null);
      if (!episode) throw new Error("在线来源分集已失效，请打开在线详情重新选择。");
      setDownloadDialog({
        workId: work.workId,
        focusId,
        scrollY,
        target: {
          sourceId: source.id,
          sourceName: source.name,
          itemId: payload.id || origin.itemId,
          itemTitle: work.title,
          episodeId: episode.id,
          episodeName: episode.name,
          title: work.title,
          cover: payload.cover,
          originUrl: origin.originUrl || payload.originUrl,
          author: origin.author ?? payload.author,
        },
      });
      setDownloadPhase("confirm");
    } catch (error) {
      if (downloadOpRef.current !== op) return;
      setDownloadError(errorMessage(error));
      scheduleScrollRestore(scrollY, focusId, "results-heading");
    } finally {
      if (downloadOpRef.current === op) setDownloadResolving("");
    }
  };

  const heading = videoMode
    ? params.q
      ? `搜索视频「${params.q}」`
      : params.scope === "local"
        ? "本地视频"
        : params.scope === "favorites"
          ? "收藏的视频"
          : params.scope === "history"
            ? "历史视频"
            : params.collectionId
              ? (meta.data?.collections.find((item) => item.collectionId === params.collectionId)?.title ?? "合集视频")
              : params.subjectId
                ? (meta.data?.creators.find((item) => item.subjectId === params.subjectId)?.displayName ??
                  meta.data?.sources.find((item) => item.subjectId === params.subjectId)?.displayName ?? "主体视频")
                : params.seriesId
                  ? (meta.data?.series.find((item) => item.seriesId === params.seriesId)?.title ?? "系列视频")
                  : "全部视频"
    : params.q
      ? `搜索「${params.q}」`
      : params.scope === "local"
        ? "本地库"
        : params.scope === "favorites"
        ? "我的收藏"
        : params.scope === "history"
          ? "历史作品"
          : params.collectionId
            ? (meta.data?.collections.find((item) => item.collectionId === params.collectionId)?.title ?? "合集作品")
            : params.subjectId
              ? (meta.data?.creators.find((item) => item.subjectId === params.subjectId)?.displayName ??
                meta.data?.sources.find((item) => item.subjectId === params.subjectId)?.displayName ?? "主体作品")
              : params.seriesId
                ? (meta.data?.series.find((item) => item.seriesId === params.seriesId)?.title ?? "系列作品")
                : "作品库";
  const pageTitle = videoMode
    ? params.q
      ? `搜索视频「${params.q}」`
      : params.scope === "local"
        ? "本地视频"
        : params.scope === "favorites"
          ? "收藏的视频"
          : params.scope === "history"
            ? "历史视频"
            : "全部视频"
    : params.q
      ? `搜索「${params.q}」`
      : params.scope === "local"
        ? "本地库"
        : params.scope === "favorites"
        ? "我的收藏"
        : params.scope === "history"
        ? "历史作品"
        : "作品库";
  usePageTitle(pageTitle);
  const scopeEyebrow = videoMode
    ? params.scope === "local"
      ? "LIBRARY · 本地视频"
      : params.scope === "favorites"
        ? "LIBRARY · 收藏的视频"
        : params.scope === "history"
          ? "LIBRARY · 历史视频"
          : "LIBRARY · 全部视频"
    : params.scope === "local"
      ? "LIBRARY · 本地库"
      : params.scope === "favorites"
      ? "LIBRARY · 我的收藏"
      : params.scope === "history"
        ? "LIBRARY · 历史作品"
        : "LIBRARY · 作品库";
  const scopeDescription = videoMode
    ? "按关键词、时长、清晰度、观看记录、收藏与来源筛选可见视频文件；每个结果是一个可直接播放的单片，计数、排序与分页都按视频条目计算。"
    : params.scope === "local"
    ? "本地库中的可见作品；从在线源下载完成的作品也会出现在这里。"
    : params.scope === "favorites"
    ? "当前账号收藏的作品与图片，可按类型、分类、作者、来源、系列与合集继续筛选。"
    : params.scope === "history"
      ? "当前账号浏览、阅读或播放过的作品；清空历史记录不会影响收藏与续播进度。"
      : "浏览资源库中的作品，按类型、分类、作者、来源、系列与合集筛选，可切换杂志或快速预览布局。";

  const updateParams = useCallback((
    next: LibraryParams,
    options: { focusId?: string | null; scrollTop?: boolean; replaceState?: boolean; explicitTitle?: boolean } = {},
  ) => {
    if (options.focusId) pendingFocusRef.current = options.focusId;
    if (options.scrollTop) pendingScrollRef.current = 0;
    const search = serializeLibraryParams(next);
    if (options.explicitTitle) search.set("sort", "title");
    setSearchParams(search, {
      replace: true,
      state: options.replaceState ? location.state : null,
    });
  }, [location.state, setSearchParams]);

  const patchParams = useCallback((
    patch: Partial<LibraryParams>,
    options: { focusId?: string | null; scrollTop?: boolean } = {},
  ) => {
    const next: LibraryParams = { ...params, ...patch };
    if (next.mediaType === "video" && next.q && !patch.sort && next.sort === "title" && !searchParams.has("sort")) {
      next.sort = "relevance";
    }
    if (next.sort === "relevance" && (!next.q || next.mediaType !== "video")) next.sort = "title";
    if (patch.sort === "random") next.seed = String(crypto.getRandomValues(new Uint32Array(1))[0]);
    const filterKeys: (keyof LibraryParams)[] = [...SEARCH_FILTERS.map(({ key }) => key), "scope", "tag", "q", "mediaType", "treeCategory", "category", "subjectId", "seriesId", "collectionId", "sort"];
    const isFilterChange = filterKeys.some((key) => key in patch);
    const isPageChange = "page" in patch;
    if (isFilterChange && !("page" in patch)) next.page = 1;
    if ((isFilterChange || isPageChange) && !("selected" in patch)) next.selected = "";
    const explicitTitle = next.mediaType === "video" && next.sort === "title" &&
      (patch.sort === "title" || searchParams.get("sort") === "title");
    updateParams(next, { ...options, explicitTitle });
  }, [params, searchParams, updateParams]);

  const videoConditions = useMemo(() => videoLibraryConditionMap(params), [params]);
  const videoVisibleItems = useMemo(() => (videoMode ? videoItems : []), [videoMode, videoItems]);
  const applyAssistQuery = useCallback((query: string) => {
    setSearchDraft(query);
    patchParams({ q: query, page: 1 }, { focusId: "library-search-input", scrollTop: true });
  }, [patchParams]);
  const restoreAssistConditions = useCallback((saved: SearchConditionMap) => {
    const restored = applyVideoLibraryConditions(params, saved);
    setSearchDraft(restored.q);
    updateParams(restored, { focusId: "library-search-input", scrollTop: true });
  }, [params, updateParams]);
  const resetAssistConditions = useCallback(() => {
    setSearchDraft("");
    updateParams({
      ...params,
      ...EMPTY_FILTERS,
      seed: "0",
      tag: "",
      scope: "all",
      q: "",
      mediaType: "video",
      treeCategory: "",
      category: "",
      subjectId: "",
      seriesId: "",
      collectionId: "",
      sort: "title",
      page: 1,
      selected: "",
    }, { focusId: "results-heading", scrollTop: true });
  }, [params, updateParams]);
  const searchAssist = useSearchAssist({
    enabled: videoMode,
    userId: userId ?? null,
    scope: "library-video",
    inputValue: searchDraft,
    currentConditions: videoConditions,
    visibleItems: videoVisibleItems,
    onApplyQuery: applyAssistQuery,
    onRestoreConditions: restoreAssistConditions,
    onResetConditions: resetAssistConditions,
  });

  useEffect(() => {
    rememberLastLibrarySearch(location.search);
  }, [location.search]);

  // Keep a current scroll snapshot so back/forward from header links can restore too.
  useEffect(() => {
    let frame = 0;
    const onScroll = () => {
      if (frame) return;
      frame = window.requestAnimationFrame(() => {
        frame = 0;
        if (leavingRef.current) return;
        const marker = `${location.key}:${location.search}`;
        const existing = findV2Snapshot(location.key, "/library", location.search);
        if (existing && restoredMarkerRef.current !== marker) return;
        saveV2Snapshot({
          key: location.key,
          path: "/library",
          search: location.search,
          scrollY: window.scrollY,
          focusId: existing?.focusId ?? null,
        });
      });
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      if (frame) window.cancelAnimationFrame(frame);
      window.removeEventListener("scroll", onScroll);
    };
  }, [location.key, location.search]);

  // Restore filter/page/scroll/focus when returning from a detail route. Wait
  // for the continue strip so its height is settled before restoring scroll.
  useEffect(() => {
    if (!data || (!videoMode && continueQuery.loading)) return;
    const marker = `${location.key}:${location.search}`;
    if (restoredMarkerRef.current === marker) return;
    const snapshot = findV2Snapshot(location.key, "/library", location.search);
    if (!snapshot) return;
    restoredMarkerRef.current = marker;
    scheduleScrollRestore(snapshot.scrollY, snapshot.focusId, "results-heading");
  }, [data, videoMode, continueQuery.loading, location.key, location.search]);

  // Locate a managed download in the local quick list: scroll the row into
  // view, focus it and briefly highlight it after navigation.
  useEffect(() => {
    if (!dataCurrent || !data || !location.state || typeof location.state !== "object" || !("locateWorkId" in location.state)) return;
    const workId = (location.state as { locateWorkId?: string }).locateWorkId;
    if (!workId) return;
    const marker = `${location.key}:${location.search}:locate`;
    if (locateMarkerRef.current === marker) return;
    locateMarkerRef.current = marker;
    setFlashWorkId(workId);
    const focus = () => {
      const element = document.getElementById(`quick-row-${workId}`);
      if (!element) return;
      element.scrollIntoView({ block: "center", behavior: "auto" });
      element.focus({ preventScroll: true });
    };
    window.requestAnimationFrame(() => {
      focus();
      window.requestAnimationFrame(focus);
    });
    const timer = window.setTimeout(() => setFlashWorkId(""), 1800);
    return () => window.clearTimeout(timer);
  }, [data, dataCurrent, location.key, location.search, location.state]);

  // Apply scroll/focus after filter, pagination or layout updates.
  useEffect(() => {
    if (!data) return;
    if (pendingScrollRef.current !== null) {
      const y = pendingScrollRef.current;
      pendingScrollRef.current = null;
      const focusId = pendingFocusRef.current;
      pendingFocusRef.current = null;
      scheduleScrollRestore(y, focusId, "results-heading");
      return;
    }
    if (pendingFocusRef.current) {
      const focusId = pendingFocusRef.current;
      pendingFocusRef.current = null;
      scheduleFocusRestore(focusId, "results-heading");
    }
  }, [data, params.layout, params.page, params.scope, params.q, params.mediaType, params.treeCategory, params.category, params.subjectId, params.seriesId, params.collectionId, params.sort, params.selected]);

  // Clamp out-of-range pages to the last available page.
  useEffect(() => {
    if (!data) return;
    const maxPage = Math.max(1, data.totalPages);
    if (params.page > maxPage && (data.total > 0 || params.page > 1)) {
      patchParams({ page: maxPage, selected: "" }, { scrollTop: true });
    }
  }, [data, params.page, patchParams]);

  // Quick preview always has a valid selection; keep it in the URL.
  useEffect(() => {
    if (videoMode || params.layout !== "C" || !data || !dataCurrent) return;
    const firstId = data.items[0]?.workId ?? "";
    if (!firstId) {
      if (params.selected) patchParams({ selected: "" });
      return;
    }
    if (!data.items.some((item) => item.workId === params.selected)) {
      patchParams({ selected: firstId });
    }
  }, [data, dataCurrent, videoMode, params.layout, params.selected, patchParams]);

  // Focus the heading after a global header search lands on the library.
  useEffect(() => {
    if (!data) return;
    if (!location.state || typeof location.state !== "object" || !("focusResults" in location.state)) return;
    const marker = `${location.key}:${location.search}`;
    if (focusStateRef.current === marker) return;
    focusStateRef.current = marker;
    scheduleFocusRestore("results-heading", "v2-main");
  }, [data, location.key, location.search, location.state]);

  // Close mobile-only overlays when the viewport grows past the 900px breakpoint.
  useEffect(() => {
    if (isMobile) return;
    setFilterOpen(false);
    setSheetOpen(false);
  }, [isMobile]);

  // Close the sheet if its work disappears after filtering/pagination.
  useEffect(() => {
    if (sheetOpen && data && !sheetWork) {
      setSheetOpen(false);
    }
  }, [data, sheetOpen, sheetWork]);

  const saveSnapshotForLink = useCallback((anchor: HTMLAnchorElement, fallbackFocusId?: string) => {
    const href = anchor.getAttribute("href") ?? "";
    if (!href.startsWith("/library/")) return;
    const current = location.pathname + location.search;
    if (href === current) return;
    leavingRef.current = true;
    saveV2Snapshot({
      key: location.key,
      path: location.pathname,
      search: location.search,
      scrollY: sheetOpen && sheetScrollYRef.current !== null ? sheetScrollYRef.current : window.scrollY,
      focusId: anchor.dataset.returnFocus || anchor.id || fallbackFocusId || null,
    });
  }, [location.key, location.pathname, location.search, sheetOpen]);

  const handleLinkCapture = (event: ReactMouseEvent<HTMLElement>, fallbackFocusId?: string) => {
    const target = event.target;
    if (typeof Element === "undefined" || !(target instanceof Element)) return;
    const anchor = target.closest("a");
    if (!(anchor instanceof HTMLAnchorElement)) return;
    saveSnapshotForLink(anchor, fallbackFocusId);
  };

  const openWorkFromRow = (work: V2WorkSummary) => {
    leavingRef.current = true;
    saveV2Snapshot({
      key: location.key,
      path: location.pathname,
      search: location.search,
      scrollY: window.scrollY,
      focusId: `quick-row-${work.workId}`,
    });
    if (work.itemCount === 1 && primaryMediaType(work) === "video") {
      navigate(videoLink(work.workId), { state: progressNavState("video") });
    } else {
      navigate(workLink(work.workId), { state: { v2Return: true } });
    }
  };

  const handleCardOpen = (_id: string, _focusId: string) => {
    // Snapshot is saved by the container capture handler before navigation.
  };

  const selectWork = (work: V2WorkSummary) => {
    if (params.layout === "C") {
      patchParams({ selected: work.workId }, { focusId: `quick-row-${work.workId}` });
      if (isMobile) {
        sheetWorkIdRef.current = work.workId;
        sheetScrollYRef.current = window.scrollY;
        setSheetOpen(true);
      }
    }
  };

  const closeSheet = useCallback(() => {
    const workId = sheetWorkIdRef.current;
    setSheetOpen(false);
    sheetScrollYRef.current = null;
    scheduleFocusRestore(workId ? `quick-row-${workId}` : null, "results-heading");
  }, []);

  const closeFilter = useCallback((restoreFocus = true) => {
    setFilterOpen(false);
    if (restoreFocus) scheduleFocusRestore("open-filter-btn", "results-heading");
  }, []);

  const handleFilterPatch = (patch: Partial<LibraryParams>, focusId: string) => {
    const fromDrawer = filterOpen;
    if (fromDrawer && SEARCH_FILTERS.some(({ key }) => key in patch)) {
      patchParams(patch);
      return;
    }
    if (fromDrawer) {
      setFilterOpen(false);
      pendingFocusRef.current = "open-filter-btn";
      patchParams(patch, { scrollTop: true });
      return;
    }
    patchParams(patch, { focusId, scrollTop: true });
  };

  const handleClearAll = (focusId: string) => {
    const fromDrawer = filterOpen;
    if (fromDrawer) setFilterOpen(false);
    if (videoMode) clearConditionMemory(userId ?? null, "library-video");
    searchAssist.close();
    setSearchDraft("");
    patchParams({
      ...EMPTY_FILTERS, seed: "0", tag: "",
      scope: "all", q: "", mediaType: videoMode ? "video" : "", treeCategory: "", category: "",
      subjectId: "", seriesId: "", collectionId: "", sort: "title",
      page: 1, selected: "",
    }, { focusId: fromDrawer ? "open-filter-btn" : focusId, scrollTop: true });
  };

  const handleOpenManage = (triggerId: string) => {
    const fromDrawer = filterOpen;
    if (filterOpen) setFilterOpen(false);
    if (sheetOpen) setSheetOpen(false);
    openLocalLibraryManage?.(fromDrawer ? "open-filter-btn" : triggerId);
  };

  const handleSheetGrabDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    sheetSwipeRef.current = { y: event.clientY, t: Date.now(), id: event.pointerId };
    try { event.currentTarget.setPointerCapture(event.pointerId); } catch { /* pointer capture is best-effort */ }
  };

  const handleSheetGrabUp = (event: ReactPointerEvent<HTMLDivElement>) => {
    const start = sheetSwipeRef.current;
    sheetSwipeRef.current = null;
    if (!start || start.id !== event.pointerId) return;
    const dy = event.clientY - start.y;
    const dt = Date.now() - start.t;
    if (dy > 64 && dt < 800) closeSheet();
  };

  const handleSheetGrabCancel = () => {
    sheetSwipeRef.current = null;
  };

  const handleRemoveChip = (key: string, focusId: string) => {
    const patch: Partial<LibraryParams> = {};
    if (SEARCH_FILTERS.some((filter) => filter.key === key)) Object.assign(patch, { [key]: "" });
    else if (key === "sort") patch.sort = videoMode && params.q ? "relevance" : "title";
    else if (key === "scope") patch.scope = "all";
    else if (key === "tag") patch.tag = "";
    else if (key === "q") patch.q = "";
    else if (key === "mediaType") patch.mediaType = "";
    else if (key === "treeCategory") patch.treeCategory = "";
    else if (key === "category") patch.category = "";
    else if (key === "subjectId") patch.subjectId = "";
    else if (key === "seriesId") patch.seriesId = "";
    else if (key === "collectionId") patch.collectionId = "";
    patchParams(patch, { focusId, scrollTop: true });
  };

  const handleSearch = (value: string, focusId: string) => {
    const query = value.trim();
    searchAssist.recordSearch(query);
    searchAssist.close();
    setSearchDraft(query);
    patchParams({ q: query, page: 1 }, { focusId, scrollTop: true });
  };

  const switchLayout = (layout: "B" | "C") => {
    if (videoMode || layout === params.layout) return;
    if (sheetOpen) setSheetOpen(false);
    const y = window.scrollY;
    pendingScrollRef.current = y;
    updateParams({ ...params, layout }, { focusId: `layout-${layout}` });
  };

  const goToPage = (page: number) => {
    if (!data) return;
    const maxPage = Math.max(1, data.totalPages);
    const target = Math.min(Math.max(1, page), maxPage);
    if (target === params.page) return;
    patchParams({ page: target, selected: "" }, { scrollTop: true, focusId: "results-heading" });
  };

  const handleQuickKey = (event: KeyboardEvent<HTMLButtonElement>, work: V2WorkSummary) => {
    if (!data || !["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    const index = data.items.findIndex((item) => item.workId === work.workId);
    if (index < 0) return;
    let nextIndex = index;
    if (event.key === "ArrowDown") nextIndex = Math.min(data.items.length - 1, index + 1);
    else if (event.key === "ArrowUp") nextIndex = Math.max(0, index - 1);
    else if (event.key === "Home") nextIndex = 0;
    else if (event.key === "End") nextIndex = data.items.length - 1;
    const nextWork = data.items[nextIndex];
    if (!nextWork) return;
    patchParams({ selected: nextWork.workId }, { focusId: `quick-row-${nextWork.workId}` });
  };

  const facetData = data?.facets ?? {
    categories: [], treeCategories: [], mediaTypes: [], subjects: [], series: [], collections: [],
  };
  const sidebarMeta = meta.data ?? EMPTY_META;
  const totalPages = data?.totalPages ?? 0;
  const currentPage = data?.page ?? params.page;
  const resultCountText = data
    ? `共 ${data.total} ${videoMode ? "条视频" : "部作品"} · 第 ${currentPage} / ${Math.max(1, totalPages)} 页`
    : "正在读取…";
  const emptyTitle = videoMode
    ? hasActiveLibraryFilters({ ...params, scope: "all" }) ? "没有找到匹配的视频" : "暂无可见视频"
    : hasActiveLibraryFilters({ ...params, scope: "all" }) ? "没有找到匹配的作品" : params.scope === "local" && !params.q
      ? "本地库暂无可展示作品"
      : params.scope === "favorites" && !params.q
      ? "还没有收藏的作品"
      : params.scope === "history" && !params.q
        ? "还没有历史作品"
        : "没有找到匹配的作品";
  const emptyDescription = videoMode
    ? "试试更换关键词或放宽筛选条件。"
    : hasActiveLibraryFilters({ ...params, scope: "all" }) ? "试试移除部分条件，或查看时长和清晰度未知的视频。" : params.scope === "favorites" && !params.q
      ? "在作品详情收藏作品或图片后，会出现在这里。"
      : params.scope === "history" && !params.q
        ? "浏览作品、图片、漫画或视频后，会出现在这里。"
        : "试试更换关键词，或放宽类型、分类、作者、来源、系列与合集筛选。";

  const unknownDuration = dataCurrent ? data?.unknownDuration : 0;
  const durationHint = unknownDuration
    ? `有 ${unknownDuration} ${videoMode ? "条视频" : "部作品"}符合其他条件，因时长未知未计入结果。`
    : "";
  const emptyResults = (
    <EmptyState
      title={durationHint ? "部分视频时长未知" : emptyTitle}
      description={unknownDuration === null ? "暂时无法核对时长未知的视频，请清除时长筛选后查看。" : durationHint || emptyDescription}
      action={params.duration ? (
        <button type="button" className="v2-button v2-button--primary" onClick={() => handleRemoveChip("duration", "results-heading")}>
          清除时长筛选
        </button>
      ) : (
        <button type="button" className="v2-button v2-button--primary" onClick={() => handleClearAll("results-heading")}>
          清除全部筛选
        </button>
      )}
    />
  );

  const sidebarCounts = {
    favorites: summary ? summary.favorites.total : null,
    history: summary ? summary.history.total : null,
  };

  const sidebar = (
    <SidebarContent
      prefix="side"
      params={params}
      meta={sidebarMeta}
      facets={facetData}
      counts={sidebarCounts}
      localLibrary={localLibrary}
      onToggle={handleFilterPatch}
      onClearAll={handleClearAll}
      onOpenManage={handleOpenManage}
    />
  );

  const toolbar = data ? (
    <LibraryToolbar
      params={params}
      data={data}
      meta={sidebarMeta}
      facets={facetData}
      videoMode={videoMode}
      isMobile={isMobile}
      onSearch={handleSearch}
      onPatch={handleFilterPatch}
      onRemoveChip={handleRemoveChip}
      onClearAll={handleClearAll}
      onOpenFilter={() => setFilterOpen(true)}
      searchDraft={searchDraft}
      onSearchDraftChange={setSearchDraft}
      searchAssist={videoMode ? searchAssist : null}
    />
  ) : null;

  const pagination = data ? (
    <Pagination page={currentPage} totalPages={totalPages} total={data.total} onChange={goToPage} idPrefix="library-page" />
  ) : null;

  const effectiveLayout = videoMode ? "B" : params.layout;
  return (
    <div
      className={`v2-library-page v2-layout-${effectiveLayout}`}
      ref={pageRef}
      data-scope={params.scope}
      data-result-kind={videoMode ? "video" : "work"}
      onClickCapture={(event) => handleLinkCapture(event)}
    >
      <div className="v2-container v2-library-head">
        <div className="v2-library-head__copy">
          <div className="v2-eyebrow">{scopeEyebrow}</div>
          <h1 id="results-heading" tabIndex={-1}>{heading}</h1>
          <p>{scopeDescription}</p>
          <div className="v2-library-head__stats" aria-live="polite">
            <span id="library-total">{data ? `共 ${data.total} ${videoMode ? "条视频" : "部作品"}` : "正在读取…"}</span>
            <span id="library-page-summary">{data ? `第 ${currentPage} / ${Math.max(1, totalPages)} 页 · 本页 ${videoMode ? videoItems.length : items.length} ${videoMode ? "条" : "部"}` : ""}</span>
            {params.scope === "local" && <span id="library-scope-local">本地范围 · {localLibrary ? `${localLibrary.works} 部作品 · ${localLibrary.downloadedCount} 部在线副本` : "正在读取…"}</span>}
            {params.scope === "favorites" && <span id="library-scope-favorites">收藏范围 · {summary?.favorites.total ?? "…"} 项收藏</span>}
            {params.scope === "history" && <span id="library-scope-history">历史范围 · {summary?.history.total ?? "…"} 条历史</span>}
            {params.mediaType && <span>类型：{mediaTypeLabel(params.mediaType)}</span>}
          </div>
        </div>
        <div className="v2-library-head__actions">
          <Link to="/library/favorites" id="library-head-favorites-link" state={{ v2Return: true }} className="v2-button v2-button--outline">
            <Heart size={15} aria-hidden="true" /> 我的收藏
            <em id="library-head-favorites-count" className="v2-head-count">{summary ? summary.favorites.total : "…"}</em>
          </Link>
          <Link to="/library/history" id="library-head-history-link" state={{ v2Return: true }} className="v2-button v2-button--outline">
            <History size={15} aria-hidden="true" /> 历史记录
            <em id="library-head-history-count" className="v2-head-count">{summary ? summary.history.total : "…"}</em>
          </Link>
          {!videoMode && <div className="v2-view-toggle" role="group" aria-label="作品库布局">
            <button
              type="button"
              id="layout-B"
              className={params.layout === "B" ? "is-active" : ""}
              aria-pressed={params.layout === "B"}
              onClick={() => switchLayout("B")}
            >
              <Newspaper size={15} aria-hidden="true" />
              <span>杂志</span>
            </button>
            <button
              type="button"
              id="layout-C"
              className={params.layout === "C" ? "is-active" : ""}
              aria-pressed={params.layout === "C"}
              onClick={() => switchLayout("C")}
            >
              <Columns3 size={15} aria-hidden="true" />
              <span>快速预览</span>
            </button>
          </div>}
        </div>
      </div>

      <div className="v2-container">
        {Boolean(favoritesQuery.error) && !favoriteIds && (
          <div className="v2-inline-error v2-library-state-error" id="library-favorites-error" role="alert">
            <span>收藏状态读取失败：{errorMessage(favoritesQuery.error)}</span>
            <button type="button" className="v2-text-btn" onClick={favoritesQuery.reload}>重试</button>
          </div>
        )}
        {Boolean(continueQuery.error) && !continueQuery.data && (
          <div className="v2-inline-error v2-library-state-error" id="library-progress-error" role="alert">
            <span>阅读与播放进度读取失败：{errorMessage(continueQuery.error)}</span>
            <button type="button" className="v2-text-btn" onClick={continueQuery.reload}>重试</button>
          </div>
        )}
        {favoriteError && favoriteError.workId !== selectedWork?.workId && favoriteError.workId !== sheetWork?.workId && (
          <div className="v2-inline-error v2-library-state-error" id="library-favorite-error" role="alert">
            收藏更新失败：{favoriteError.message}
          </div>
        )}
        {works.error && !data ? (
          <>
            <PageError message={errorMessage(works.error)} onRetry={works.reload} />
            {hasActiveLibraryFilters(params) && (
              <button type="button" className="v2-text-btn" onClick={() => handleClearAll("results-heading")}>清除全部筛选</button>
            )}
          </>
        ) : !data ? (
          <PageLoading />
        ) : (
          <div className={`v2-library-shell v2-library-shell--${effectiveLayout}`}>
            <aside className="v2-sidebar" aria-label="分类与筛选">
              {sidebar}
            </aside>

            {!videoMode && params.layout === "C" ? (
              <>
                <section className="v2-quick-list-col" aria-label="作品快速列表">
                  {toolbar}
                  <div className="v2-quick-list-head">
                    <span id="quick-count">{resultCountText}</span>
                    <span className="v2-quick-hint">↑↓ 预览 · 双击打开</span>
                  </div>
                  {items.length === 0 ? (
                    emptyResults
                  ) : (
                    <div className="v2-quick-rows" role="listbox" aria-label="作品列表">
                      {items.map((work) => (
                        <QuickRow
                          key={work.workId}
                          work={work}
                          selected={selectedWork?.workId === work.workId}
                          flash={flashWorkId === work.workId}
                          isMobile={isMobile}
                          progress={continueByWork.get(work.workId) ?? null}
                          favorited={isWorkFavorited(work.workId)}
                          favoriteBusy={isFavoriteBusy(work.workId)}
                          favoriteReady={favoritesReady}
                          onToggleFavorite={(workId, triggerId) => { void toggleWorkFavorite(workId, triggerId); }}
                          onSelect={selectWork}
                          onOpen={openWorkFromRow}
                          onKeyNavigate={handleQuickKey}
                        />
                      ))}
                    </div>
                  )}
                  {pagination}
                </section>

                <aside className="v2-quick-inspector" id="quick-inspector" aria-label="快速预览" aria-live="polite">
                  <Inspector
                    work={selectedWork}
                    idPrefix="insp"
                    returnFocusId={selectedWork ? `quick-row-${selectedWork.workId}` : undefined}
                    progress={inspectorProgress}
                    favorited={inspectorFavorited}
                    favoriteReady={favoritesReady}
                    favoriteBusy={inspectorFavoriteBusy}
                    favoriteError={favoriteError?.workId === selectedWork?.workId ? favoriteError?.message ?? null : null}
                    downloadAvailable={showLegacyOnline && isAdmin && selectedOnlineOrigins.length > 0}
                    downloadBusy={downloadResolving === selectedWork?.workId}
                    downloadError={downloadError}
                    previewActive={!isMobile}
                    onToggleFavorite={(workId, triggerId) => { void toggleWorkFavorite(workId, triggerId); }}
                    onDownload={() => { if (selectedWork) void openLibraryDownload(selectedWork); }}
                  />
                </aside>
              </>
            ) : (
              <div className="v2-library-main">
                {toolbar}
                {videoMode ? (
                  videoItems.length === 0 ? (
                    emptyResults
                  ) : (
                    <div className="v2-library-video-results" id="library-results" data-result-kind="video">
                      <div
                        className="v2-vhome-grid"
                        id="library-video-grid"
                        data-total={data.total}
                        data-page={currentPage}
                        data-total-pages={totalPages}
                      >
                        {videoItems.map((item, index) => (
                          <VideoCard
                            key={item.itemId}
                            item={item}
                            query={params.q}
                            index={index}
                            meta={effectiveMeta(item, videoMetaMap)}
                            coverFailed={Boolean(videoCoverErrors[item.itemId])}
                            previewEnabled={false}
                            previewing={false}
                            onCoverError={(itemId) => setVideoCoverErrors((previous) => (previous[itemId] ? previous : { ...previous, [itemId]: true }))}
                          />
                        ))}
                      </div>
                    </div>
                  )
                ) : items.length === 0 ? (
                  emptyResults
                ) : (
                  <div className="v2-magazine-results" id="library-results">
                    <WorkCard
                      work={items[0]}
                      feature
                      index={1}
                      progress={continueByWork.get(items[0].workId) ?? null}
                      favorited={isWorkFavorited(items[0].workId)}
                      favoriteBusy={isFavoriteBusy(items[0].workId)}
                      favoriteReady={favoritesReady}
                      onToggleFavorite={(workId, triggerId) => { void toggleWorkFavorite(workId, triggerId); }}
                      onOpen={handleCardOpen}
                    />
                    {items.length > 1 && (
                      <div className="v2-mag-grid">
                        {items.slice(1).map((work, index) => (
                          <WorkCard
                            key={work.workId}
                            work={work}
                            index={index + 2}
                            progress={continueByWork.get(work.workId) ?? null}
                            favorited={isWorkFavorited(work.workId)}
                            favoriteBusy={isFavoriteBusy(work.workId)}
                            favoriteReady={favoritesReady}
                            onToggleFavorite={(workId, triggerId) => { void toggleWorkFavorite(workId, triggerId); }}
                            onOpen={handleCardOpen}
                          />
                        ))}
                      </div>
                    )}
                  </div>
                )}
                {pagination}
              </div>
            )}
          </div>
        )}
        {works.error ? (
          data ? <div className="v2-inline-error" role="alert">刷新失败：{errorMessage(works.error)}</div> : null
        ) : null}
      </div>

      <V2Dialog
        open={filterOpen}
        onClose={() => closeFilter(true)}
        className="v2-drawer v2-filter-drawer"
        labelledBy="filter-drawer-title"
      >
        <div className="v2-drawer__head">
          <div>
            <div className="v2-eyebrow">FILTER · 筛选</div>
            <h2 id="filter-drawer-title">{videoMode ? "筛选视频" : "筛选作品"}</h2>
            <p className="v2-drawer__sub">{durationHint || (data ? `当前匹配 ${data.total} ${videoMode ? "条视频" : "部作品"}` : "正在读取…")}</p>
          </div>
          <button
            type="button"
            id="filter-close"
            className="v2-icon-btn"
            aria-label="关闭筛选"
            data-autofocus
            onClick={() => closeFilter(true)}
          >
            <X size={19} aria-hidden="true" />
          </button>
        </div>
        <div className="v2-filter-drawer__body">
          <SidebarContent
            prefix="drawer"
            params={params}
            meta={sidebarMeta}
            facets={facetData}
            counts={sidebarCounts}
            localLibrary={localLibrary}
            onToggle={handleFilterPatch}
            onClearAll={handleClearAll}
            onOpenManage={handleOpenManage}
          />
        </div>
        <div className="v2-filter-drawer__foot">
          <button
            type="button"
            id="drawer-clear-all"
            className="v2-button v2-button--outline"
            onClick={() => handleClearAll("open-filter-btn")}
          >
            <RotateCcw size={14} aria-hidden="true" /> 清除全部
          </button>
          <button
            type="button"
            id="drawer-view-results"
            className="v2-button v2-button--primary"
            onClick={() => closeFilter(true)}
          >
            查看结果
          </button>
        </div>
      </V2Dialog>

      <V2Dialog
        open={sheetOpen}
        onClose={closeSheet}
        className="v2-quick-sheet"
        ariaLabel={sheetWork ? `快速预览：${sheetWork.title}` : "快速预览"}
      >
        <div
          className="v2-quick-sheet__inner"
          onClickCapture={(event) => handleLinkCapture(event, sheetWorkIdRef.current ? `quick-row-${sheetWorkIdRef.current}` : undefined)}
        >
          <div
            className="v2-sheet-grab"
            id="quick-sheet-grab"
            aria-hidden="true"
            onPointerDown={handleSheetGrabDown}
            onPointerUp={handleSheetGrabUp}
            onPointerCancel={handleSheetGrabCancel}
          ><span /></div>
          <div className="v2-sheet-head">
            <div>
              <div className="v2-eyebrow">QUICK PREVIEW</div>
              <h2>{sheetWork?.title ?? "快速预览"}</h2>
            </div>
            <button
              type="button"
              id="quick-sheet-close"
              className="v2-icon-btn"
              aria-label="关闭快速预览"
              data-autofocus
              onClick={closeSheet}
            >
              <X size={19} aria-hidden="true" />
            </button>
          </div>
          <div className="v2-sheet-body">
            <Inspector
              work={sheetWork}
              idPrefix="sheet"
              returnFocusId={sheetWorkIdRef.current ? `quick-row-${sheetWorkIdRef.current}` : undefined}
              hideHeading
              progress={sheetProgress}
              favorited={sheetFavorited}
              favoriteReady={favoritesReady}
              favoriteBusy={sheetFavoriteBusy}
              favoriteError={favoriteError?.workId === sheetWork?.workId ? favoriteError?.message ?? null : null}
              downloadAvailable={
                showLegacyOnline && isAdmin && Boolean(sheetWork) && workDetailQuery.data?.workId === sheetWork?.workId
                && (workDetailQuery.data?.onlineOrigins?.length ?? 0) > 0
              }
              downloadBusy={downloadResolving === sheetWork?.workId}
              downloadError={downloadError}
              previewActive={sheetOpen}
              onToggleFavorite={(workId, triggerId) => { void toggleWorkFavorite(workId, triggerId); }}
              onDownload={() => { if (sheetWork) void openLibraryDownload(sheetWork); }}
            />
          </div>
        </div>
      </V2Dialog>

      <V2Dialog
        open={Boolean(downloadDialog)}
        onClose={closeLibraryDownload}
        className="v2-drawer v2-online-dialog v2-online-download-dialog v2-library-download-dialog"
        labelledBy="online-download-title"
      >
        {scope && downloadDialog && (
          <OnlineDownloadPanel
            api={scope.admin}
            target={downloadDialog.target}
            localLibrary={localLibrary}
            onClose={closeLibraryDownload}
            onRefresh={refreshLibraryDownload}
            onPhaseChange={setDownloadPhase}
          />
        )}
      </V2Dialog>
    </div>
  );
}

export function libraryBackTarget(locationState: unknown): string {
  if (locationState && typeof locationState === "object" && "v2Return" in locationState) {
    return "back";
  }
  const search = getLastLibrarySearch();
  return `/library${search}`;
}
