import { useCallback, useEffect, useMemo, useState } from "react";
import { useLocation } from "react-router";
import { IngestPanel } from "./mediaLibrary/IngestPanel";
import {
  ExternalLink,
  EyeOff,
  LibraryBig,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  UserPen,
} from "lucide-react";
import * as api from "./api";
import { useAuth } from "./AuthContext";
import { useAdminRouteActive } from "./AdminRouteCache";
import { useAdminFloatingActionSpace } from "./useAdminFloatingActionSpace";
import { useAdminResource } from "./useAdminResource";
import { AdminPagination } from "./AdminPagination";
import { WorkEditModal } from "./mediaLibrary/WorkEditModal";
import { CollectionEditModal } from "./mediaLibrary/CollectionEditModal";
import { SubjectEditModal } from "./mediaLibrary/SubjectEditModal";
import { QualityPanel } from "./mediaLibrary/QualityPanel";
import { ScanAnomaliesPanel } from "./mediaLibrary/ScanAnomaliesPanel";
import {
  formatBytes,
  formatTime,
  mediaTypeLabel,
  workManualFieldLabel,
} from "./mediaLibrary/helpers";

type Tab = "ingest" | "works" | "collections" | "subjects" | "scans" | "quality" | "hidden";

type WorkFilters = {
  q: string;
  category: string;
  treeCategory: string;
  edited: string;
  sort: string;
  page: number;
};

type CollectionFilters = {
  q: string;
  kind: string;
  edited: string;
  sort: string;
  page: number;
};

type SubjectFilters = {
  q: string;
  type: string;
  topLevelTag: string;
  edited: string;
  sort: string;
  page: number;
};

const WORK_PAGE_SIZE = 15;
const COLLECTION_PAGE_SIZE = 15;
const SUBJECT_PAGE_SIZE = 15;

const EMPTY_WORKS: api.AdminV2WorkListResult = {
  items: [], total: 0, page: 1, pageSize: WORK_PAGE_SIZE, totalPages: 1,
  facets: { categories: [], treeCategories: [], subjects: [] },
};
const EMPTY_COLLECTIONS: api.AdminV2CollectionListResult = {
  items: [], total: 0, page: 1, pageSize: COLLECTION_PAGE_SIZE, totalPages: 1,
  facets: { kinds: [], categories: [], treeCategories: [] },
};
const EMPTY_SUBJECTS: api.AdminV2SubjectListResult = {
  items: [], total: 0, page: 1, pageSize: SUBJECT_PAGE_SIZE, totalPages: 1,
};
const EMPTY_HIDDEN: api.AdminV2HiddenList = { items: [], total: 0 };

const DEFAULT_WORK_FILTERS: WorkFilters = {
  q: "", category: "", treeCategory: "", edited: "all", sort: "title", page: 1,
};
const DEFAULT_COLLECTION_FILTERS: CollectionFilters = {
  q: "", kind: "", edited: "all", sort: "title", page: 1,
};
const DEFAULT_SUBJECT_FILTERS: SubjectFilters = {
  q: "", type: "", topLevelTag: "", edited: "all", sort: "title", page: 1,
};

type SubjectEditor = { mode: "create" } | { mode: "edit"; id: string } | null;

export function MediaLibraryPage() {
  const floatingActionPageRef = useAdminFloatingActionSpace<HTMLDivElement>();
  const routeActive = useAdminRouteActive();
  const { invalidateSession, userId } = useAuth();
  const location = useLocation();
  const [tab, setTab] = useState<Tab>("works");
  useEffect(() => {
    const target = new URLSearchParams(location.search).get("tab");
    if (target === "ingest" || target === "scans" || target === "hidden" ||
        target === "works" || target === "subjects" || target === "collections") setTab(target);
  }, [location.key, location.search]);

  const [workFilters, setWorkFilters] = useState<WorkFilters>(DEFAULT_WORK_FILTERS);
  const [workQueryInput, setWorkQueryInput] = useState("");
  const [collectionFilters, setCollectionFilters] = useState<CollectionFilters>(DEFAULT_COLLECTION_FILTERS);
  const [collectionQueryInput, setCollectionQueryInput] = useState("");
  const [subjectFilters, setSubjectFilters] = useState<SubjectFilters>(DEFAULT_SUBJECT_FILTERS);
  const [subjectQueryInput, setSubjectQueryInput] = useState("");
  const [subjectTagInput, setSubjectTagInput] = useState("");

  const [editWorkId, setEditWorkId] = useState<string | null>(null);
  const [editCollectionId, setEditCollectionId] = useState<string | null>(null);
  const [subjectEditor, setSubjectEditor] = useState<SubjectEditor>(null);
  const [hideWorkId, setHideWorkId] = useState("");
  const [hideItemId, setHideItemId] = useState("");
  const [hideReason, setHideReason] = useState("");
  const [hideBusy, setHideBusy] = useState(false);
  const [hideError, setHideError] = useState<string | null>(null);

  const overview = useAdminResource<api.AdminV2Overview | null>(
    (signal) => api.getV2Overview(signal),
    {
      queryKey: "admin-v2-overview",
      active: routeActive,
      intervalMs: null,
      initialData: null,
      onUnauthorized: invalidateSession,
    }
  );
  const { invalidate: invalidateOverview } = overview;
  const refreshOverview = useCallback(() => {
    void invalidateOverview();
  }, [invalidateOverview]);

  const workKey = useMemo(() => JSON.stringify(workFilters), [workFilters]);
  const works = useAdminResource<api.AdminV2WorkListResult>(
    (signal) => api.listV2Works({
      q: workFilters.q || undefined,
      category: workFilters.category || undefined,
      treeCategory: workFilters.treeCategory || undefined,
      edited: workFilters.edited === "all" ? undefined : workFilters.edited,
      sort: workFilters.sort,
      page: workFilters.page,
      pageSize: WORK_PAGE_SIZE,
    }, signal),
    {
      queryKey: `admin-v2-works:${workKey}`,
      active: routeActive && tab === "works",
      intervalMs: null,
      initialData: EMPTY_WORKS,
      onUnauthorized: invalidateSession,
    }
  );

  const collectionKey = useMemo(() => JSON.stringify(collectionFilters), [collectionFilters]);
  const collections = useAdminResource<api.AdminV2CollectionListResult>(
    (signal) => api.listV2Collections({
      q: collectionFilters.q || undefined,
      kind: collectionFilters.kind || undefined,
      edited: collectionFilters.edited === "all" ? undefined : collectionFilters.edited,
      sort: collectionFilters.sort,
      page: collectionFilters.page,
      pageSize: COLLECTION_PAGE_SIZE,
    }, signal),
    {
      queryKey: `admin-v2-collections:${collectionKey}`,
      active: routeActive && tab === "collections",
      intervalMs: null,
      initialData: EMPTY_COLLECTIONS,
      onUnauthorized: invalidateSession,
    }
  );

  const subjectKey = useMemo(() => JSON.stringify(subjectFilters), [subjectFilters]);
  const subjects = useAdminResource<api.AdminV2SubjectListResult>(
    (signal) => api.listV2Subjects({
      q: subjectFilters.q || undefined,
      type: subjectFilters.type || undefined,
      topLevelTag: subjectFilters.topLevelTag || undefined,
      edited: subjectFilters.edited === "all" ? undefined : subjectFilters.edited,
      sort: subjectFilters.sort,
      page: subjectFilters.page,
      pageSize: SUBJECT_PAGE_SIZE,
    }, signal),
    {
      queryKey: `admin-v2-subjects:${subjectKey}`,
      active: routeActive && tab === "subjects",
      intervalMs: null,
      initialData: EMPTY_SUBJECTS,
      onUnauthorized: invalidateSession,
    }
  );

  const hidden = useAdminResource<api.AdminV2HiddenList>(
    (signal) => api.listV2Hidden(signal),
    {
      queryKey: "admin-v2-hidden",
      active: routeActive && tab === "hidden",
      intervalMs: null,
      initialData: EMPTY_HIDDEN,
      onUnauthorized: invalidateSession,
    }
  );

  const { invalidate: invalidateWorks } = works;
  const { invalidate: invalidateCollections } = collections;
  const { invalidate: invalidateSubjects } = subjects;
  const { invalidate: invalidateHidden } = hidden;

  const refreshAfterVisibilityChange = useCallback(() => {
    void invalidateHidden();
    void invalidateWorks();
    refreshOverview();
  }, [invalidateHidden, invalidateWorks, refreshOverview]);

  const hideOneWork = async (workId: string) => {
    if (!workId || hideBusy) return;
    setHideBusy(true);
    setHideError(null);
    try {
      await api.hideV2Work(workId, "管理员隐藏");
      refreshAfterVisibilityChange();
    } catch (error) {
      setHideError(error instanceof Error ? error.message : "隐藏失败");
    } finally {
      setHideBusy(false);
    }
  };

  const submitHideForm = async () => {
    const workId = hideWorkId.trim();
    if (!workId || hideBusy) return;
    setHideBusy(true);
    setHideError(null);
    try {
      if (hideItemId.trim()) {
        await api.hideV2WorkItem(workId, hideItemId.trim(), hideReason.trim());
      } else {
        await api.hideV2Work(workId, hideReason.trim());
      }
      setHideWorkId("");
      setHideItemId("");
      setHideReason("");
      refreshAfterVisibilityChange();
    } catch (error) {
      setHideError(error instanceof Error ? error.message : "隐藏失败");
    } finally {
      setHideBusy(false);
    }
  };

  const restoreHidden = async (entry: api.AdminV2HiddenEntry) => {
    if (hideBusy) return;
    setHideBusy(true);
    setHideError(null);
    try {
      if (entry.itemId) await api.restoreV2WorkItem(entry.workId, entry.itemId);
      else await api.restoreV2Work(entry.workId);
      refreshAfterVisibilityChange();
    } catch (error) {
      setHideError(error instanceof Error ? error.message : "恢复失败");
    } finally {
      setHideBusy(false);
    }
  };

  const handleWorkChanged = useCallback(() => {
    void invalidateWorks();
    refreshOverview();
  }, [invalidateWorks, refreshOverview]);

  const handleCollectionChanged = useCallback(() => {
    void invalidateCollections();
    void invalidateWorks();
    refreshOverview();
  }, [invalidateCollections, invalidateWorks, refreshOverview]);

  const handleSubjectChanged = useCallback(() => {
    void invalidateSubjects();
    void invalidateWorks();
    refreshOverview();
  }, [invalidateSubjects, invalidateWorks, refreshOverview]);

  function applyWorkFilters(patch: Partial<WorkFilters>) {
    setWorkFilters((current) => ({ ...current, ...patch, page: patch.page ?? 1 }));
  }

  function applyCollectionFilters(patch: Partial<CollectionFilters>) {
    setCollectionFilters((current) => ({ ...current, ...patch, page: patch.page ?? 1 }));
  }

  function applySubjectFilters(patch: Partial<SubjectFilters>) {
    setSubjectFilters((current) => ({ ...current, ...patch, page: patch.page ?? 1 }));
  }

  const overviewData = overview.data;
  const manualOverrideTotal = overviewData
    ? overviewData.workOverrides + overviewData.collectionOverrides + overviewData.subjectOverrides + overviewData.collectionMemberOverrides
    : null;

  return (
    <div
      ref={floatingActionPageRef}
      className="admin-page admin-page--with-floating-actions admin-media-page"
      aria-busy={overview.loading || undefined}
    >
      <div className="admin-media-overview" aria-label="媒体库概览">
        <div className="admin-media-overview__title">
          <LibraryBig size={18} aria-hidden="true" />
          <span>媒体库</span>
          {overviewData && <small>数据结构版本 {overviewData.schemaVersion}</small>}
        </div>
        <div className="admin-media-overview__metrics">
          <OverviewMetric label="作品" value={overviewData?.works} />
          <OverviewMetric label="条目" value={overviewData?.items} />
          <OverviewMetric label="合集" value={overviewData?.collections} />
          <OverviewMetric label="作者" value={overviewData?.subjects} />
          <OverviewMetric label="系列" value={overviewData?.series} />
          <OverviewMetric label="人工修改" value={manualOverrideTotal} />
          <OverviewMetric
            label="待处理异常"
            value={overviewData?.openAnomalies}
            tone={overviewData && overviewData.openAnomalies > 0 ? "warn" : undefined}
          />
        </div>
        <button
          type="button"
          className="admin-btn admin-btn--small"
          onClick={() => void invalidateOverview()}
          disabled={overview.refreshing}
          title="刷新概览"
        >
          <RefreshCw size={14} aria-hidden="true" /> 刷新
        </button>
      </div>

      <div className="admin-media-tabs" role="tablist" aria-label="媒体库管理分组">
        <button
          type="button"
          role="tab"
          aria-selected={tab === "works"}
          className={`admin-tags-filter-tab ${tab === "works" ? "is-active" : ""}`}
          onClick={() => setTab("works")}
        >
          <span className="admin-tags-filter-tab__text">作品</span>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "collections"}
          className={`admin-tags-filter-tab ${tab === "collections" ? "is-active" : ""}`}
          onClick={() => setTab("collections")}
        >
          <span className="admin-tags-filter-tab__text">合集</span>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "subjects"}
          className={`admin-tags-filter-tab ${tab === "subjects" ? "is-active" : ""}`}
          onClick={() => setTab("subjects")}
        >
          <span className="admin-tags-filter-tab__text">作者</span>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "ingest"}
          className={`admin-tags-filter-tab ${tab === "ingest" ? "is-active" : ""}`}
          onClick={() => setTab("ingest")}
        >
          <span className="admin-tags-filter-tab__text">目录入库</span>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "scans"}
          className={`admin-tags-filter-tab ${tab === "scans" ? "is-active" : ""}`}
          onClick={() => setTab("scans")}
        >
          <span className="admin-tags-filter-tab__text">
            扫描与异常
            {overviewData && overviewData.openAnomalies > 0 ? ` (${overviewData.openAnomalies})` : ""}
          </span>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "quality"}
          className={`admin-tags-filter-tab ${tab === "quality" ? "is-active" : ""}`}
          onClick={() => setTab("quality")}
        >资源质量</button>
        <button
          type="button"
          role="tab"
          id="admin-media-hidden-tab"
          aria-selected={tab === "hidden"}
          className={`admin-tags-filter-tab ${tab === "hidden" ? "is-active" : ""}`}
          onClick={() => setTab("hidden")}
        >
          <span className="admin-tags-filter-tab__text">视频隐藏</span>
        </button>
      </div>

      {tab === "ingest" && <IngestPanel onImported={handleWorkChanged} />}

      {tab === "works" && (
        <>
          <div className="admin-media-toolbar" role="search" aria-label="作品筛选">
            <div className="admin-media-inline-search admin-media-inline-search--grow">
              <Search size={14} aria-hidden="true" />
              <input
                className="admin-input"
                placeholder="搜索作品标题"
                value={workQueryInput}
                onChange={(event) => setWorkQueryInput(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter") applyWorkFilters({ q: workQueryInput.trim() });
                }}
              />
              <button type="button" className="admin-btn" onClick={() => applyWorkFilters({ q: workQueryInput.trim() })}>搜索</button>
            </div>
            <label className="admin-media-filter">
              <span>分类</span>
              <select className="admin-input" value={workFilters.category} onChange={(event) => applyWorkFilters({ category: event.target.value })}>
                <option value="">全部分类</option>
                {works.data.facets.categories.map((facet) => (
                  <option key={facet.value} value={facet.value}>{facet.label || facet.value}（{facet.count}）</option>
                ))}
              </select>
            </label>
            <label className="admin-media-filter">
              <span>目录分类</span>
              <select className="admin-input" value={workFilters.treeCategory} onChange={(event) => applyWorkFilters({ treeCategory: event.target.value })}>
                <option value="">全部目录</option>
                {works.data.facets.treeCategories.map((facet) => (
                  <option key={facet.value} value={facet.value}>{facet.label || facet.value}（{facet.count}）</option>
                ))}
              </select>
            </label>
            <label className="admin-media-filter">
              <span>人工修改</span>
              <select className="admin-input" value={workFilters.edited} onChange={(event) => applyWorkFilters({ edited: event.target.value })}>
                <option value="all">全部</option>
                <option value="edited">已人工修改</option>
                <option value="unedited">未人工修改</option>
              </select>
            </label>
            <label className="admin-media-filter">
              <span>排序</span>
              <select className="admin-input" value={workFilters.sort} onChange={(event) => applyWorkFilters({ sort: event.target.value })}>
                <option value="title">标题 A→Z</option>
                <option value="-title">标题 Z→A</option>
                <option value="-item_count">条目最多</option>
                <option value="item_count">条目最少</option>
                <option value="category">按分类</option>
                <option value="-category">按分类（倒序）</option>
                <option value="id">按 ID</option>
                <option value="-id">按 ID（倒序）</option>
                <option value="updated">最近修改</option>
              </select>
            </label>
            <button
              type="button"
              className="admin-btn"
              onClick={() => {
                setWorkQueryInput("");
                setWorkFilters(DEFAULT_WORK_FILTERS);
              }}
            >
              重置
            </button>
          </div>

          {works.error && (
            <div className="admin-detail-error" role="alert">
              作品加载失败：{works.error}
              <button type="button" className="admin-btn" onClick={() => void invalidateWorks()}>重试</button>
            </div>
          )}
          {works.loading && !works.ready && <div className="admin-media-state">正在加载作品列表...</div>}
          {works.ready && (
            <>
              <div className="admin-table-wrap">
                <table className="admin-table admin-media-table admin-media-works-table">
                  <thead>
                    <tr>
                      <th>作品</th>
                      <th>分类</th>
                      <th>条目</th>
                      <th>作者</th>
                      <th>系列</th>
                      <th>合集</th>
                      <th>操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    {works.data.items.length === 0 ? (
                      <tr className="admin-empty-row">
                        <td className="admin-empty-cell" colSpan={7}>没有符合条件的作品</td>
                      </tr>
                    ) : (
                      works.data.items.map((work) => (
                        <tr key={work.workId}>
                          <td data-label="作品" className="admin-media-table__title-cell">
                            <strong>{work.title}</strong>
                            <span className="admin-media-mono">{work.workId}</span>
                            {work.manualFields.length > 0 && (
                              <span className="admin-media-badges">
                                {work.manualFields.map((field) => (
                                  <span key={field} className="admin-media-badge is-manual">{workManualFieldLabel(field)}</span>
                                ))}
                              </span>
                            )}
                          </td>
                          <td data-label="分类">
                            <span>{work.category || "—"}</span>
                            {work.treeCategory && <small className="admin-media-subtle">{work.treeCategory}</small>}
                          </td>
                          <td data-label="条目">
                            <span>{work.itemCount} 个</span>
                            <small className="admin-media-subtle">{formatBytes(work.itemBytes)}</small>
                            {work.mediaTypes && work.mediaTypes.length > 0 && (
                              <small className="admin-media-subtle">
                                {work.mediaTypes.map((entry) => `${mediaTypeLabel(entry.mediaType)} ${entry.itemCount}`).join(" · ")}
                              </small>
                            )}
                          </td>
                          <td data-label="作者">
                            {work.subject ? (
                              <span>{work.subject.displayName}</span>
                            ) : (
                              <span className="admin-media-subtle">未关联</span>
                            )}
                          </td>
                          <td data-label="系列">
                            {work.series ? work.series.title : <span className="admin-media-subtle">—</span>}
                          </td>
                          <td data-label="合集">
                            {work.collections.length === 0 ? (
                              <span className="admin-media-subtle">—</span>
                            ) : (
                              <span className="admin-media-inline-list">
                                {work.collections.slice(0, 2).map((collection) => (
                                  <span key={collection.collectionId} className="admin-media-chip admin-media-chip--small">{collection.title}</span>
                                ))}
                                {work.collections.length > 2 && <small className="admin-media-subtle">+{work.collections.length - 2}</small>}
                              </span>
                            )}
                          </td>
                          <td data-label="操作" className="is-actions">
                            <div className="admin-media-row-actions">
                              <button type="button" className="admin-btn admin-btn--small" onClick={() => setEditWorkId(work.workId)}>
                                <Pencil size={14} aria-hidden="true" /> 编辑
                              </button>
                              {work.mediaTypes?.some((entry) => entry.mediaType === "video" && entry.itemCount > 0) && (
                                <button
                                  type="button"
                                  className="admin-btn admin-btn--small"
                                  disabled={hideBusy}
                                  title="前台隐藏该作品，文件与数据不删除，可在「视频隐藏」恢复"
                                  onClick={() => { void hideOneWork(work.workId); }}
                                >
                                  <EyeOff size={14} aria-hidden="true" /> 隐藏
                                </button>
                              )}
                              <a
                                className="admin-btn admin-btn--small"
                                href={`/library/works/${encodeURIComponent(work.workId)}`}
                                target="_blank"
                                rel="noreferrer"
                                title="在新窗口查看前台详情"
                              >
                                <ExternalLink size={14} aria-hidden="true" /> 前台
                              </a>
                            </div>
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
              </div>
              <AdminPagination
                page={workFilters.page}
                totalPages={Math.max(1, works.data.totalPages)}
                total={works.data.total}
                itemLabel="作品"
                pending={works.refreshing}
                onPage={(next) => {
                  const page = typeof next === "function" ? next(workFilters.page) : next;
                  setWorkFilters((current) => ({ ...current, page }));
                }}
              />
            </>
          )}
        </>
      )}

      {tab === "collections" && (
        <>
          <div className="admin-media-toolbar" role="search" aria-label="合集筛选">
            <div className="admin-media-inline-search admin-media-inline-search--grow">
              <Search size={14} aria-hidden="true" />
              <input
                className="admin-input"
                placeholder="搜索合集标题"
                value={collectionQueryInput}
                onChange={(event) => setCollectionQueryInput(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter") applyCollectionFilters({ q: collectionQueryInput.trim() });
                }}
              />
              <button type="button" className="admin-btn" onClick={() => applyCollectionFilters({ q: collectionQueryInput.trim() })}>搜索</button>
            </div>
            <label className="admin-media-filter">
              <span>类型</span>
              <select className="admin-input" value={collectionFilters.kind} onChange={(event) => applyCollectionFilters({ kind: event.target.value })}>
                <option value="">全部类型</option>
                {collections.data.facets.kinds.map((facet) => (
                  <option key={facet.value} value={facet.value}>{facet.label || facet.value}（{facet.count}）</option>
                ))}
              </select>
            </label>
            <label className="admin-media-filter">
              <span>人工修改</span>
              <select className="admin-input" value={collectionFilters.edited} onChange={(event) => applyCollectionFilters({ edited: event.target.value })}>
                <option value="all">全部</option>
                <option value="edited">已人工修改</option>
                <option value="unedited">未人工修改</option>
              </select>
            </label>
            <label className="admin-media-filter">
              <span>排序</span>
              <select className="admin-input" value={collectionFilters.sort} onChange={(event) => applyCollectionFilters({ sort: event.target.value })}>
                <option value="title">标题 A→Z</option>
                <option value="-title">标题 Z→A</option>
                <option value="-member_count">成员最多</option>
                <option value="member_count">成员最少</option>
                <option value="-direct_item_count">直属条目最多</option>
                <option value="id">按 ID</option>
                <option value="-id">按 ID（倒序）</option>
                <option value="updated">最近修改</option>
              </select>
            </label>
            <button
              type="button"
              className="admin-btn"
              onClick={() => {
                setCollectionQueryInput("");
                setCollectionFilters(DEFAULT_COLLECTION_FILTERS);
              }}
            >
              重置
            </button>
          </div>

          {collections.error && (
            <div className="admin-detail-error" role="alert">
              合集加载失败：{collections.error}
              <button type="button" className="admin-btn" onClick={() => void invalidateCollections()}>重试</button>
            </div>
          )}
          {collections.loading && !collections.ready && <div className="admin-media-state">正在加载合集列表...</div>}
          {collections.ready && (
            <>
              <div className="admin-table-wrap">
                <table className="admin-table admin-media-table admin-media-collections-table">
                  <thead>
                    <tr>
                      <th>合集</th>
                      <th>类型 / 分类</th>
                      <th>成员</th>
                      <th>直属条目</th>
                      <th>人工调整</th>
                      <th>操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    {collections.data.items.length === 0 ? (
                      <tr className="admin-empty-row">
                        <td className="admin-empty-cell" colSpan={6}>没有符合条件的合集</td>
                      </tr>
                    ) : (
                      collections.data.items.map((collection) => (
                        <tr key={collection.collectionId}>
                          <td data-label="合集" className="admin-media-table__title-cell">
                            <strong>{collection.title}</strong>
                            <span className="admin-media-mono">{collection.collectionId}</span>
                          </td>
                          <td data-label="类型 / 分类">
                            <span className="admin-media-badge">{collection.kind}</span>
                            <small className="admin-media-subtle">{collection.category || "—"}{collection.treeCategory ? ` · ${collection.treeCategory}` : ""}</small>
                          </td>
                          <td data-label="成员">
                            <span>{collection.memberCount} 个</span>
                            <small className="admin-media-subtle">作品 {collection.workCount} · 子合集 {collection.collectionCount}</small>
                          </td>
                          <td data-label="直属条目">
                            <span>{collection.directItemCount} 个</span>
                            <small className="admin-media-subtle">{formatBytes(collection.directItemBytes)}</small>
                          </td>
                          <td data-label="人工调整">
                            {collection.manualFields.length > 0 && (
                              <span className="admin-media-badges">
                                {collection.manualFields.map((field) => (
                                  <span key={field} className="admin-media-badge is-manual">{field}</span>
                                ))}
                              </span>
                            )}
                            {collection.memberOverride && <span className="admin-media-badge is-manual">成员/排序</span>}
                            {collection.manualFields.length === 0 && !collection.memberOverride && <span className="admin-media-subtle">—</span>}
                          </td>
                          <td data-label="操作" className="is-actions">
                            <div className="admin-media-row-actions">
                              <button type="button" className="admin-btn admin-btn--small" onClick={() => setEditCollectionId(collection.collectionId)}>
                                <Pencil size={14} aria-hidden="true" /> 编辑
                              </button>
                              <a
                                className="admin-btn admin-btn--small"
                                href={`/library/collections/${encodeURIComponent(collection.collectionId)}`}
                                target="_blank"
                                rel="noreferrer"
                                title="在新窗口查看前台合集"
                              >
                                <ExternalLink size={14} aria-hidden="true" /> 前台
                              </a>
                            </div>
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
              </div>
              <AdminPagination
                page={collectionFilters.page}
                totalPages={Math.max(1, collections.data.totalPages)}
                total={collections.data.total}
                itemLabel="合集"
                pending={collections.refreshing}
                onPage={(next) => {
                  const page = typeof next === "function" ? next(collectionFilters.page) : next;
                  setCollectionFilters((current) => ({ ...current, page }));
                }}
              />
            </>
          )}
        </>
      )}

      {tab === "subjects" && (
        <>
          <button
            data-admin-floating-actions
            type="button"
            className="admin-btn admin-create-fab"
            onClick={() => setSubjectEditor({ mode: "create" })}
          >
            <Plus size="1em" aria-hidden="true" />
            新建作者
          </button>
          <div className="admin-media-toolbar" role="search" aria-label="作者筛选">
            <div className="admin-media-inline-search admin-media-inline-search--grow">
              <Search size={14} aria-hidden="true" />
              <input
                className="admin-input"
                placeholder="搜索作者显示名称或作者名"
                value={subjectQueryInput}
                onChange={(event) => setSubjectQueryInput(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter") applySubjectFilters({ q: subjectQueryInput.trim(), topLevelTag: subjectTagInput.trim() });
                }}
              />
              <button type="button" className="admin-btn" onClick={() => applySubjectFilters({ q: subjectQueryInput.trim(), topLevelTag: subjectTagInput.trim() })}>搜索</button>
            </div>
            <label className="admin-media-filter">
              <span>类型</span>
              <select className="admin-input" value={subjectFilters.type} onChange={(event) => applySubjectFilters({ type: event.target.value })}>
                <option value="">全部类型</option>
                <option value="creator">创作者</option>
                <option value="source_group">来源分组</option>
              </select>
            </label>
            <label className="admin-media-filter">
              <span>顶级标签</span>
              <input
                className="admin-input"
                placeholder="如：自然"
                value={subjectTagInput}
                onChange={(event) => setSubjectTagInput(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter") applySubjectFilters({ topLevelTag: subjectTagInput.trim() });
                }}
              />
            </label>
            <label className="admin-media-filter">
              <span>人工修改</span>
              <select className="admin-input" value={subjectFilters.edited} onChange={(event) => applySubjectFilters({ edited: event.target.value })}>
                <option value="all">全部</option>
                <option value="edited">已人工修改/创建</option>
                <option value="unedited">未人工修改</option>
              </select>
            </label>
            <label className="admin-media-filter">
              <span>排序</span>
              <select className="admin-input" value={subjectFilters.sort} onChange={(event) => applySubjectFilters({ sort: event.target.value })}>
                <option value="title">名称 A→Z</option>
                <option value="-title">名称 Z→A</option>
                <option value="-work_count">作品最多</option>
                <option value="work_count">作品最少</option>
                <option value="id">按 ID</option>
                <option value="-id">按 ID（倒序）</option>
                <option value="updated">最近修改</option>
              </select>
            </label>
            <button
              type="button"
              className="admin-btn"
              onClick={() => {
                setSubjectQueryInput("");
                setSubjectTagInput("");
                setSubjectFilters(DEFAULT_SUBJECT_FILTERS);
              }}
            >
              重置
            </button>
          </div>

          {subjects.error && (
            <div className="admin-detail-error" role="alert">
              作者加载失败：{subjects.error}
              <button type="button" className="admin-btn" onClick={() => void invalidateSubjects()}>重试</button>
            </div>
          )}
          {subjects.loading && !subjects.ready && <div className="admin-media-state">正在加载作者列表...</div>}
          {subjects.ready && (
            <>
              <div className="admin-table-wrap">
                <table className="admin-table admin-media-table admin-media-subjects-table">
                  <thead>
                    <tr>
                      <th>作者</th>
                      <th>类型</th>
                      <th>标签</th>
                      <th>归属作品</th>
                      <th>条目</th>
                      <th>最近修改</th>
                      <th>操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    {subjects.data.items.length === 0 ? (
                      <tr className="admin-empty-row">
                        <td className="admin-empty-cell" colSpan={7}>没有符合条件的作者</td>
                      </tr>
                    ) : (
                      subjects.data.items.map((subject) => (
                        <tr key={subject.subjectId}>
                          <td data-label="作者" className="admin-media-table__title-cell">
                            <strong>{subject.displayName}</strong>
                            <span className="admin-media-mono">{subject.subjectId}</span>
                            <span className="admin-media-badges">
                              {subject.manualCreated && <span className="admin-media-badge is-manual">手动创建</span>}
                              {subject.manualFields.filter((field) => !(subject.manualCreated && field === "displayName")).map((field) => (
                                <span key={field} className="admin-media-badge is-manual">{field}</span>
                              ))}
                            </span>
                          </td>
                          <td data-label="类型">
                            <span className="admin-media-badge">{subject.subjectType || "—"}</span>
                            {subject.author && subject.author !== subject.displayName && (
                              <small className="admin-media-subtle">作者名：{subject.author}</small>
                            )}
                          </td>
                          <td data-label="标签">
                            <span>{subject.topLevelTag || "—"}</span>
                            {subject.mainTag && <small className="admin-media-subtle">主标签：{subject.mainTag}</small>}
                          </td>
                          <td data-label="归属作品">
                            <span>{subject.workCount} 部作品</span>
                            <small className="admin-media-subtle">合集 {subject.collectionCount}</small>
                          </td>
                          <td data-label="条目">
                            <span>{subject.itemCount} 个</span>
                            <small className="admin-media-subtle">{formatBytes(subject.itemBytes)}</small>
                          </td>
                          <td data-label="最近修改">
                            <span>{formatTime(subject.updatedAt)}</span>
                            {subject.updatedBy && <small className="admin-media-subtle">{subject.updatedBy}</small>}
                          </td>
                          <td data-label="操作" className="is-actions">
                            <div className="admin-media-row-actions">
                              <button
                                type="button"
                                className="admin-btn admin-btn--small"
                                onClick={() => setSubjectEditor({ mode: "edit", id: subject.subjectId })}
                              >
                                <UserPen size={14} aria-hidden="true" /> 编辑
                              </button>
                              <a
                                className="admin-btn admin-btn--small"
                                href={`/library/subjects/${encodeURIComponent(subject.subjectId)}`}
                                target="_blank"
                                rel="noreferrer"
                                title="在新窗口查看前台作者页"
                              >
                                <ExternalLink size={14} aria-hidden="true" /> 前台
                              </a>
                            </div>
                          </td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
              </div>
              <AdminPagination
                page={subjectFilters.page}
                totalPages={Math.max(1, subjects.data.totalPages)}
                total={subjects.data.total}
                itemLabel="作者"
                pending={subjects.refreshing}
                onPage={(next) => {
                  const page = typeof next === "function" ? next(subjectFilters.page) : next;
                  setSubjectFilters((current) => ({ ...current, page }));
                }}
              />
            </>
          )}
        </>
      )}

      {tab === "quality" && userId != null && <QualityPanel key={userId} userId={userId} active={routeActive} />}
      {tab === "scans" && (
        <ScanAnomaliesPanel active={routeActive && tab === "scans"} onChanged={refreshOverview} />
      )}

      {tab === "hidden" && (
        <div id="admin-hidden-panel">
          <div className="admin-media-toolbar" role="form" aria-label="隐藏视频作品或条目">
            <input
              className="admin-input"
              placeholder="作品 ID（如 rc-...）"
              aria-label="隐藏作品 ID"
              value={hideWorkId}
              onChange={(event) => setHideWorkId(event.target.value)}
            />
            <input
              className="admin-input"
              placeholder="视频条目 ID（留空隐藏整部作品）"
              aria-label="隐藏视频条目 ID"
              value={hideItemId}
              onChange={(event) => setHideItemId(event.target.value)}
            />
            <input
              className="admin-input"
              placeholder="隐藏原因（可选）"
              aria-label="隐藏原因"
              value={hideReason}
              onChange={(event) => setHideReason(event.target.value)}
            />
            <button
              type="button"
              className="admin-btn admin-btn--primary"
              disabled={hideBusy || !hideWorkId.trim()}
              onClick={() => { void submitHideForm(); }}
            >
              <EyeOff size={14} aria-hidden="true" /> 隐藏
            </button>
          </div>
          <p className="admin-media-subtle">
            隐藏只在前台浏览、播放、推荐与短视频中过滤，不删除任何文件、条目、进度或赞踩数据；恢复后立即重新展示。
          </p>
          {hideError && <div className="admin-detail-error" role="alert">{hideError}</div>}
          {hidden.error && (
            <div className="admin-detail-error" role="alert">
              隐藏列表加载失败：{hidden.error}
              <button type="button" className="admin-btn" onClick={() => void invalidateHidden()}>重试</button>
            </div>
          )}
          {hidden.ready && (
            <div className="admin-table-wrap">
              <table className="admin-table admin-media-table" id="admin-hidden-table">
                <thead>
                  <tr>
                    <th>隐藏对象</th>
                    <th>类型</th>
                    <th>原因</th>
                    <th>隐藏时间 / 操作人</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {hidden.data.items.length === 0 ? (
                    <tr className="admin-empty-row">
                      <td className="admin-empty-cell" colSpan={5}>当前没有被隐藏的视频作品或条目</td>
                    </tr>
                  ) : (
                    hidden.data.items.map((entry) => (
                      <tr key={`${entry.workId}:${entry.itemId}`}>
                        <td data-label="隐藏对象" className="admin-media-table__title-cell">
                          <strong>{entry.workTitle || entry.workId}</strong>
                          <span className="admin-media-mono">{entry.workId}{entry.itemId ? ` / ${entry.itemId}` : ""}</span>
                          {entry.fileName && <small className="admin-media-subtle">{entry.fileName}</small>}
                        </td>
                        <td data-label="类型">
                          <span className="admin-media-badge">{entry.itemId ? "单个视频" : "整个作品"}</span>
                        </td>
                        <td data-label="原因">{entry.reason || "—"}</td>
                        <td data-label="隐藏时间 / 操作人">
                          <span>{formatTime(entry.hiddenAt)}</span>
                          {entry.hiddenBy && <small className="admin-media-subtle">{entry.hiddenBy}</small>}
                        </td>
                        <td data-label="操作" className="is-actions">
                          <button
                            type="button"
                            className="admin-btn admin-btn--small"
                            disabled={hideBusy}
                            onClick={() => { void restoreHidden(entry); }}
                          >
                            恢复展示
                          </button>
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}

      {editWorkId && (
        <WorkEditModal
          workId={editWorkId}
          onClose={() => setEditWorkId(null)}
          onChanged={handleWorkChanged}
        />
      )}
      {editCollectionId && (
        <CollectionEditModal
          collectionId={editCollectionId}
          onClose={() => setEditCollectionId(null)}
          onChanged={handleCollectionChanged}
        />
      )}
      {subjectEditor && (
        <SubjectEditModal
          subjectId={subjectEditor.mode === "edit" ? subjectEditor.id : null}
          onClose={() => setSubjectEditor(null)}
          onChanged={handleSubjectChanged}
        />
      )}
    </div>
  );
}

function OverviewMetric({ label, value, tone }: { label: string; value?: number | null; tone?: "warn" }) {
  return (
    <div className={`admin-media-overview__metric${tone ? ` is-${tone}` : ""}`}>
      <span>{label}</span>
      <strong>{value === undefined || value === null ? "—" : value}</strong>
    </div>
  );
}
