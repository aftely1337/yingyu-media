import { useState, type FormEvent } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import {
  ArrowLeft,
  ArrowRight,
  FolderOpen,
  Layers,
  Search,
  User,
  X,
} from "lucide-react";
import { client } from "@/client";
import type { V2SeriesSort, V2SubjectSort } from "@91/client";
import { errorMessage, useAsyncData, usePageTitle } from "./hooks";
import {
  EmptyState,
  PageError,
  PageLoading,
  Pagination,
  WorkRefRow,
} from "./shared";
import {
  collectionKindLabel,
  collectionLink,
  formatBytes,
  seriesLink,
  subjectLink,
  subjectRoleLabel,
  subjectTypeLabel,
} from "./format";
import { parsePositiveInt } from "./urlState";

const SUBJECT_SORTS: { value: V2SubjectSort; label: string }[] = [
  { value: "work_count", label: "作品多 → 少" },
  { value: "-work_count", label: "作品少 → 多" },
  { value: "title", label: "名称 A → Z" },
  { value: "-title", label: "名称 Z → A" },
  { value: "id", label: "编号升序" },
  { value: "-id", label: "编号降序" },
];
const SUBJECT_SORT_VALUES = new Set(SUBJECT_SORTS.map((item) => item.value));
const DIRECTORY_PAGE_SIZE = 12;

const SERIES_SORTS: { value: V2SeriesSort; label: string }[] = [
  { value: "work_count", label: "作品多 → 少" },
  { value: "-work_count", label: "作品少 → 多" },
  { value: "title", label: "标题 A → Z" },
  { value: "-title", label: "标题 Z → A" },
  { value: "id", label: "编号升序" },
  { value: "-id", label: "编号降序" },
];
const SERIES_SORT_VALUES = new Set(SERIES_SORTS.map((item) => item.value));

export function V2SubjectsPage() {
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const q = (searchParams.get("q") ?? "").trim();
  const type = (searchParams.get("type") ?? "").trim();
  const sortRaw = (searchParams.get("sort") ?? "work_count") as V2SubjectSort;
  const sort = SUBJECT_SORT_VALUES.has(sortRaw) ? sortRaw : "work_count";
  const page = parsePositiveInt(searchParams.get("page"), 1);
  const [draft, setDraft] = useState(q);
  usePageTitle(q ? `搜索作者与来源「${q}」` : "作者与来源");

  const query = useAsyncData(
    () => client.v2.subjects({
      page,
      pageSize: DIRECTORY_PAGE_SIZE,
      ...(q ? { q } : {}),
      ...(type ? { type } : {}),
      sort,
    }),
    [q, type, sort, page],
  );
  const data = query.data;
  const items = data?.items ?? [];

  const update = (patch: Record<string, string>) => {
    const next = new URLSearchParams(searchParams);
    for (const [key, value] of Object.entries(patch)) {
      if (value) next.set(key, value);
      else next.delete(key);
    }
    if (!("page" in patch)) next.delete("page");
    setSearchParams(next, { replace: true, state: null });
  };

  const submitSearch = (event: FormEvent) => {
    event.preventDefault();
    update({ q: draft.trim() });
  };

  const goPage = (next: number) => {
    const params = new URLSearchParams(searchParams);
    if (next > 1) params.set("page", String(next));
    else params.delete("page");
    const qs = params.toString();
    navigate({ pathname: "/library/subjects", search: qs ? `?${qs}` : "" }, { state: null });
    window.scrollTo({ top: 0, behavior: "auto" });
  };

  return (
    <div className="v2-subject-list-page">
      <div className="v2-container v2-page-head">
        <div>
          <div className="v2-eyebrow">SUBJECTS · 作者与来源</div>
          <h1 id="results-heading" tabIndex={-1}>作者与来源</h1>
          <p>
            查看作者、来源分组以及合集与系列主体；进入详情可浏览关联作品与合集。
          </p>
          <div className="v2-page-head__stats" aria-live="polite">
            <span id="subjects-total">{data ? `共 ${data.total} 个主体` : "正在读取…"}</span>
            {data && <span>本页 {items.length} 个 · 第 {data.page} / {Math.max(1, data.totalPages)} 页</span>}
          </div>
        </div>
        <Link to="/library" className="v2-button v2-button--outline">
          <ArrowLeft size={15} aria-hidden="true" /> 返回作品库
        </Link>
      </div>

      <div className="v2-container">
        <div className="v2-list-toolbar">
          <form className="v2-library-search" role="search" onSubmit={submitSearch}>
            <Search size={16} className="v2-library-search__icon" aria-hidden="true" />
            <input
              id="subjects-search-input"
              type="search"
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
              placeholder="搜索作者、来源或主体名称…"
              aria-label="搜索作者与来源"
              autoComplete="off"
            />
            {draft && (
              <button
                type="button"
                className="v2-library-search__clear"
                aria-label="清除主体搜索"
                onClick={() => {
                  setDraft("");
                  update({ q: "" });
                }}
              >
                <X size={14} aria-hidden="true" />
              </button>
            )}
          </form>
          <div className="v2-kind-chips" role="group" aria-label="主体类型">
            <button
              type="button"
              className={`v2-type-chip${type === "" ? " is-active" : ""}`}
              aria-pressed={type === ""}
              onClick={() => update({ type: "" })}
            >
              全部
            </button>
            {(data?.facets.types ?? []).map((item) => (
              <button
                key={item.value}
                type="button"
                className={`v2-type-chip${type === item.value ? " is-active" : ""}`}
                aria-pressed={type === item.value}
                onClick={() => update({ type: item.value })}
              >
                {subjectTypeLabel(item.value)} <span>{item.count}</span>
              </button>
            ))}
          </div>
          <label className="v2-sort-select">
            <span>排序</span>
            <select value={sort} aria-label="主体排序" onChange={(event) => update({ sort: event.target.value })}>
              {SUBJECT_SORTS.map((option) => (
                <option key={option.value} value={option.value}>{option.label}</option>
              ))}
            </select>
          </label>
        </div>

        {query.error ? (
          <PageError message={errorMessage(query.error)} onRetry={query.reload} />
        ) : !data ? (
          <PageLoading />
        ) : items.length === 0 ? (
          <EmptyState
            title="没有找到匹配的主体"
            description="试试更换关键词，或切换主体类型。"
            action={
              <button
                type="button"
                className="v2-button v2-button--primary"
                onClick={() => {
                  setDraft("");
                  setSearchParams(new URLSearchParams(), { replace: true, state: null });
                }}
              >
                清除全部筛选
              </button>
            }
          />
        ) : (
          <>
            <div className="v2-directory-grid">
              {items.map((subject) => (
                <article key={subject.subjectId} className="v2-directory-card" id={`subject-card-${subject.subjectId}`}>
                  <Link to={subjectLink(subject.subjectId)} className="v2-directory-card__main" id={`subject-open-${subject.subjectId}`}>
                    <div className="v2-directory-card__top">
                      <span className="v2-pill">{subjectTypeLabel(subject.subjectType)}</span>
                      {subject.topLevelTag && <span className="v2-pill v2-pill--muted">{subject.topLevelTag}</span>}
                    </div>
                    <h2>{subject.displayName}</h2>
                    {subject.author && <p className="v2-directory-card__sub">作者：{subject.author}</p>}
                    <div className="v2-directory-card__stats">
                      <span><b>{subject.workCount}</b> 作品</span>
                      <span><b>{subject.collectionCount}</b> 合集</span>
                      <span><b>{subject.itemCount}</b> 文件</span>
                      <span><b>{formatBytes(subject.itemBytes)}</b></span>
                    </div>
                    <span className="v2-directory-card__cta">
                      查看主体 <ArrowRight size={14} aria-hidden="true" />
                    </span>
                  </Link>
                </article>
              ))}
            </div>
            <Pagination
              page={data.page}
              totalPages={data.totalPages}
              total={data.total}
              onChange={goPage}
              idPrefix="subjects-page"
            />
          </>
        )}
      </div>
    </div>
  );
}

export function V2SubjectDetailPage() {
  const { id = "" } = useParams();
  const query = useAsyncData(() => client.v2.subject(id), [id], Boolean(id));
  const detail = query.data;
  usePageTitle(detail ? `主体 · ${detail.displayName}` : "主体");

  return (
    <div className="v2-subject-detail-page">
      <div className="v2-container v2-page-head">
        <div>
          <div className="v2-eyebrow">SUBJECT · 作者与来源详情</div>
          <h1 id="results-heading" tabIndex={-1}>{detail?.displayName ?? "主体"}</h1>
          {detail && (
            <p>
              {subjectRoleLabel(detail.subjectType)}
              {detail.author ? ` · 作者 ${detail.author}` : ""}
              {detail.topLevelTag ? ` · 分类 ${detail.topLevelTag}` : ""}
              {detail.mainTag ? ` · 主标签 ${detail.mainTag}` : ""}
            </p>
          )}
          <div className="v2-page-head__stats" aria-live="polite">
            {detail ? (
              <>
                <span id="subject-work-count">作品 {detail.workCount}</span>
                <span id="subject-collection-count">合集 {detail.collectionCount}</span>
                <span>文件 {detail.itemCount}</span>
                <span>体积 {formatBytes(detail.itemBytes)}</span>
              </>
            ) : "正在读取…"}
          </div>
        </div>
        <div className="v2-page-head__actions">
          <Link to="/library/subjects" className="v2-button v2-button--outline">
            <ArrowLeft size={15} aria-hidden="true" /> 返回作者与来源
          </Link>
          {detail && (
            <Link to={`/library?subjectId=${encodeURIComponent(detail.subjectId)}`} className="v2-button v2-button--primary">
              在作品库中筛选此主体
            </Link>
          )}
        </div>
      </div>

      <div className="v2-container">
        {query.error ? (
          <PageError message={errorMessage(query.error)} onRetry={query.reload} />
        ) : !detail ? (
          <PageLoading />
        ) : (
          <>
            <section className="v2-detail-section" aria-labelledby="subject-works-title">
              <div className="v2-section-head">
                <h2 id="subject-works-title">关联作品</h2>
                <span>{detail.works.length} 部作品</span>
              </div>
              {detail.works.length > 0 ? (
                <ul className="v2-ref-list">
                  {detail.works.map((work) => <WorkRefRow key={work.workId} work={work} />)}
                </ul>
              ) : (
                <EmptyState title="该主体暂无直属作品" description="该主体可能通过合集或其他关联组织内容。" />
              )}
            </section>

            <section className="v2-detail-section" aria-labelledby="subject-collections-title">
              <div className="v2-section-head">
                <h2 id="subject-collections-title">关联合集</h2>
                <span>{detail.collections.length} 个合集</span>
              </div>
              {detail.collections.length > 0 ? (
                <ul className="v2-ref-list">
                  {detail.collections.map((collection) => (
                    <li key={collection.collectionId} className="v2-ref-row">
                      <Link to={collectionLink(collection.collectionId)} className="v2-ref-row__main" id={`subject-collection-${collection.collectionId}`}>
                        <span className="v2-ref-row__icon" aria-hidden="true"><FolderOpen size={17} /></span>
                        <span className="v2-ref-row__copy">
                          <b>{collection.title}</b>
                          <span>{collectionKindLabel(collection.kind)}</span>
                        </span>
                        <ArrowRight size={15} aria-hidden="true" />
                      </Link>
                    </li>
                  ))}
                </ul>
              ) : (
                <EmptyState title="该主体暂无关联合集" description="目前没有关联合集。" />
              )}
            </section>
          </>
        )}
      </div>
    </div>
  );
}

export function V2SeriesListPage() {
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const q = (searchParams.get("q") ?? "").trim();
  const treeCategory = (searchParams.get("treeCategory") ?? "").trim();
  const sortRaw = (searchParams.get("sort") ?? "work_count") as V2SeriesSort;
  const sort = SERIES_SORT_VALUES.has(sortRaw) ? sortRaw : "work_count";
  const page = parsePositiveInt(searchParams.get("page"), 1);
  const [draft, setDraft] = useState(q);
  usePageTitle(q ? `搜索系列「${q}」` : "系列目录");

  const query = useAsyncData(
    () => client.v2.series({
      page,
      pageSize: DIRECTORY_PAGE_SIZE,
      ...(q ? { q } : {}),
      ...(treeCategory ? { treeCategory } : {}),
      sort,
    }),
    [q, treeCategory, sort, page],
  );
  const data = query.data;
  const items = data?.items ?? [];

  const update = (patch: Record<string, string>) => {
    const next = new URLSearchParams(searchParams);
    for (const [key, value] of Object.entries(patch)) {
      if (value) next.set(key, value);
      else next.delete(key);
    }
    if (!("page" in patch)) next.delete("page");
    setSearchParams(next, { replace: true, state: null });
  };

  const submitSearch = (event: FormEvent) => {
    event.preventDefault();
    update({ q: draft.trim() });
  };

  const goPage = (next: number) => {
    const params = new URLSearchParams(searchParams);
    if (next > 1) params.set("page", String(next));
    else params.delete("page");
    const qs = params.toString();
    navigate({ pathname: "/library/series", search: qs ? `?${qs}` : "" }, { state: null });
    window.scrollTo({ top: 0, behavior: "auto" });
  };

  return (
    <div className="v2-series-list-page">
      <div className="v2-container v2-page-head">
        <div>
          <div className="v2-eyebrow">SERIES · 系列目录</div>
          <h1 id="results-heading" tabIndex={-1}>系列目录</h1>
          <p>系列把同一主题或版本的作品聚合在一起，可进入详情查看成员并回到作品库筛选。</p>
          <div className="v2-page-head__stats" aria-live="polite">
            <span id="series-total">{data ? `共 ${data.total} 个系列` : "正在读取…"}</span>
            {data && <span>本页 {items.length} 个 · 第 {data.page} / {Math.max(1, data.totalPages)} 页</span>}
          </div>
        </div>
        <Link to="/library" className="v2-button v2-button--outline">
          <ArrowLeft size={15} aria-hidden="true" /> 返回作品库
        </Link>
      </div>

      <div className="v2-container">
        <div className="v2-list-toolbar">
          <form className="v2-library-search" role="search" onSubmit={submitSearch}>
            <Search size={16} className="v2-library-search__icon" aria-hidden="true" />
            <input
              id="series-search-input"
              type="search"
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
              placeholder="搜索系列标题…"
              aria-label="搜索系列标题"
              autoComplete="off"
            />
            {draft && (
              <button
                type="button"
                className="v2-library-search__clear"
                aria-label="清除系列搜索"
                onClick={() => {
                  setDraft("");
                  update({ q: "" });
                }}
              >
                <X size={14} aria-hidden="true" />
              </button>
            )}
          </form>
          <div className="v2-kind-chips" role="group" aria-label="系列分类">
            <button
              type="button"
              className={`v2-type-chip${treeCategory === "" ? " is-active" : ""}`}
              aria-pressed={treeCategory === ""}
              onClick={() => update({ treeCategory: "" })}
            >
              全部
            </button>
            {(data?.facets.treeCategories ?? []).map((item) => (
              <button
                key={item.value}
                type="button"
                className={`v2-type-chip${treeCategory === item.value ? " is-active" : ""}`}
                aria-pressed={treeCategory === item.value}
                onClick={() => update({ treeCategory: item.value })}
              >
                {item.value} <span>{item.count}</span>
              </button>
            ))}
          </div>
          <label className="v2-sort-select">
            <span>排序</span>
            <select value={sort} aria-label="系列排序" onChange={(event) => update({ sort: event.target.value })}>
              {SERIES_SORTS.map((option) => (
                <option key={option.value} value={option.value}>{option.label}</option>
              ))}
            </select>
          </label>
        </div>

        {query.error ? (
          <PageError message={errorMessage(query.error)} onRetry={query.reload} />
        ) : !data ? (
          <PageLoading />
        ) : items.length === 0 ? (
          <EmptyState
            title="没有找到匹配的系列"
            description="试试更换关键词或切换系列分类。"
            action={
              <button
                type="button"
                className="v2-button v2-button--primary"
                onClick={() => {
                  setDraft("");
                  setSearchParams(new URLSearchParams(), { replace: true, state: null });
                }}
              >
                清除全部筛选
              </button>
            }
          />
        ) : (
          <>
            <div className="v2-directory-grid">
              {items.map((series) => (
                <article key={series.seriesId} className="v2-directory-card" id={`series-card-${series.seriesId}`}>
                  <Link to={seriesLink(series.seriesId)} className="v2-directory-card__main" id={`series-open-${series.seriesId}`}>
                    <div className="v2-directory-card__top">
                      <span className="v2-pill"><Layers size={12} aria-hidden="true" /> 系列</span>
                      {series.treeCategory && <span className="v2-pill v2-pill--muted">{series.treeCategory}</span>}
                    </div>
                    <h2>{series.title}</h2>
                    {series.baseTitle && series.baseTitle !== series.title && (
                      <p className="v2-directory-card__sub">基础标题：{series.baseTitle}</p>
                    )}
                    <div className="v2-directory-card__stats">
                      <span><b>{series.workCount}</b> 作品</span>
                      <span><b>{series.itemCount}</b> 文件</span>
                      <span><b>{formatBytes(series.itemBytes)}</b></span>
                    </div>
                    <span className="v2-directory-card__cta">
                      查看系列 <ArrowRight size={14} aria-hidden="true" />
                    </span>
                  </Link>
                  {series.subject && (
                    <div className="v2-directory-card__foot">
                      <Link to={subjectLink(series.subject.subjectId)} className="v2-meta-link">
                        <User size={13} aria-hidden="true" /> {series.subject.displayName}
                      </Link>
                    </div>
                  )}
                </article>
              ))}
            </div>
            <Pagination
              page={data.page}
              totalPages={data.totalPages}
              total={data.total}
              onChange={goPage}
              idPrefix="series-page"
            />
          </>
        )}
      </div>
    </div>
  );
}

export function V2SeriesDetailPage() {
  const { id = "" } = useParams();
  const query = useAsyncData(() => client.v2.seriesDetail(id), [id], Boolean(id));
  const detail = query.data;
  usePageTitle(detail ? `系列 · ${detail.title}` : "系列");

  return (
    <div className="v2-series-detail-page">
      <div className="v2-container v2-page-head">
        <div>
          <div className="v2-eyebrow">SERIES · 系列详情</div>
          <h1 id="results-heading" tabIndex={-1}>{detail?.title ?? "系列"}</h1>
          {detail && (
            <p>
              {detail.treeCategory ? `${detail.treeCategory}` : "系列"}
              {detail.baseTitle && detail.baseTitle !== detail.title ? ` · 基础标题 ${detail.baseTitle}` : ""}
              {detail.subject ? " · " : ""}
              {detail.subject && (
                <Link to={subjectLink(detail.subject.subjectId)} className="v2-inline-link">
                  {detail.subject.displayName}
                </Link>
              )}
            </p>
          )}
          <div className="v2-page-head__stats" aria-live="polite">
            {detail ? (
              <>
                <span id="series-work-count">作品 {detail.workCount}</span>
                <span>文件 {detail.itemCount}</span>
                <span>体积 {formatBytes(detail.itemBytes)}</span>
              </>
            ) : "正在读取…"}
          </div>
        </div>
        <div className="v2-page-head__actions">
          <Link to="/library/series" className="v2-button v2-button--outline">
            <ArrowLeft size={15} aria-hidden="true" /> 返回系列目录
          </Link>
          {detail && (
            <Link to={`/library?seriesId=${encodeURIComponent(detail.seriesId)}`} className="v2-button v2-button--primary">
              在作品库中筛选此系列
            </Link>
          )}
        </div>
      </div>

      <div className="v2-container">
        {query.error ? (
          <PageError message={errorMessage(query.error)} onRetry={query.reload} />
        ) : !detail ? (
          <PageLoading />
        ) : (
          <section className="v2-detail-section" aria-labelledby="series-works-title">
            <div className="v2-section-head">
              <h2 id="series-works-title">系列作品</h2>
              <span>{detail.works.length} 部作品</span>
            </div>
            {detail.works.length > 0 ? (
              <ul className="v2-ref-list">
                {detail.works.map((work) => <WorkRefRow key={work.workId} work={work} />)}
              </ul>
            ) : (
              <EmptyState title="该系列暂无作品" description="目前没有关联作品。" />
            )}
          </section>
        )}
      </div>
    </div>
  );
}
