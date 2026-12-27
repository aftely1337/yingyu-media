import { useMemo, useState, type FormEvent } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router";
import {
  ArrowLeft,
  ArrowRight,
  Info,
  Search,
  X,
} from "lucide-react";
import { client } from "@/client";
import type { V2CollectionSort } from "@91/client";
import { errorMessage, useAsyncData, usePageTitle } from "./hooks";
import {
  EmptyState,
  PageError,
  PageLoading,
  Pagination,
  WorkRefRow,
} from "./shared";
import {
  categoryLabel,
  collectionBadgeText,
  collectionKindLabel,
  collectionLink,
  formatBytes,
  mediaTypeLabel,
  subjectLink,
} from "./format";
import { parsePositiveInt } from "./urlState";

const COLLECTION_SORTS: { value: V2CollectionSort; label: string }[] = [
  { value: "member_count", label: "成员多 → 少" },
  { value: "-member_count", label: "成员少 → 多" },
  { value: "direct_item_count", label: "直属文件多 → 少" },
  { value: "-direct_item_count", label: "直属文件少 → 多" },
  { value: "title", label: "标题 A → Z" },
  { value: "-title", label: "标题 Z → A" },
  { value: "id", label: "编号升序" },
  { value: "-id", label: "编号降序" },
];

const COLLECTION_SORT_VALUES = new Set(COLLECTION_SORTS.map((item) => item.value));
const COLLECTION_PAGE_SIZE = 12;

export function V2CollectionsPage() {
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const q = (searchParams.get("q") ?? "").trim();
  const kind = (searchParams.get("kind") ?? "").trim();
  const hasDirectRaw = searchParams.get("hasDirect") ?? "";
  const sortRaw = (searchParams.get("sort") ?? "member_count") as V2CollectionSort;
  const sort = COLLECTION_SORT_VALUES.has(sortRaw) ? sortRaw : "member_count";
  const page = parsePositiveInt(searchParams.get("page"), 1);
  const [draft, setDraft] = useState(q);
  usePageTitle(q ? `搜索合集「${q}」` : "合集目录");

  const query = useAsyncData(
    () => client.v2.collections({
      page,
      pageSize: COLLECTION_PAGE_SIZE,
      ...(q ? { q } : {}),
      ...(kind ? { kind } : {}),
      ...(hasDirectRaw === "1" ? { hasDirectItems: true } : hasDirectRaw === "0" ? { hasDirectItems: false } : {}),
      sort,
    }),
    [q, kind, hasDirectRaw, sort, page],
  );

  const update = (patch: Record<string, string>, replace = true) => {
    const next = new URLSearchParams(searchParams);
    for (const [key, value] of Object.entries(patch)) {
      if (value) next.set(key, value);
      else next.delete(key);
    }
    if (!("page" in patch)) next.delete("page");
    setSearchParams(next, { replace, state: null });
  };

  const submitSearch = (event: FormEvent) => {
    event.preventDefault();
    update({ q: draft.trim() });
  };

  const data = query.data;
  const items = data?.items ?? [];

  return (
    <div className="v2-collection-list-page">
      <div className="v2-container v2-page-head">
        <div>
          <div className="v2-eyebrow">COLLECTIONS · 合集目录</div>
          <h1 id="results-heading" tabIndex={-1}>合集目录</h1>
          <p>
            合集通过成员组织作品与嵌套合集；没有直属媒体文件的合集也会列出真实成员，可直接进入成员浏览，不会显示为空。
          </p>
          <div className="v2-page-head__stats" aria-live="polite">
            <span id="collections-total">{data ? `共 ${data.total} 个合集` : "正在读取…"}</span>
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
              id="collections-search-input"
              type="search"
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
              placeholder="搜索合集标题…"
              aria-label="搜索合集标题"
              autoComplete="off"
            />
            {draft && (
              <button
                type="button"
                className="v2-library-search__clear"
                aria-label="清除合集搜索"
                onClick={() => {
                  setDraft("");
                  update({ q: "" });
                }}
              >
                <X size={14} aria-hidden="true" />
              </button>
            )}
          </form>
          <div className="v2-kind-chips" role="group" aria-label="合集类型">
            {[{ value: "", label: "全部" }, ...(data?.facets.kinds ?? []).map((item) => ({ value: item.value, label: `${collectionKindLabel(item.value)} ${item.count}` }))].map((option) => (
              <button
                key={option.value || "all"}
                type="button"
                className={`v2-type-chip${kind === option.value ? " is-active" : ""}`}
                aria-pressed={kind === option.value}
                onClick={() => update({ kind: option.value })}
              >
                {option.label}
              </button>
            ))}
          </div>
          <label className="v2-sort-select">
            <span>直属媒体</span>
            <select
              value={hasDirectRaw}
              aria-label="按直属媒体筛选"
              onChange={(event) => update({ hasDirect: event.target.value })}
            >
              <option value="">全部合集</option>
              <option value="0">无直属媒体（通过成员导航）</option>
              <option value="1">有直属媒体</option>
            </select>
          </label>
          <label className="v2-sort-select">
            <span>排序</span>
            <select value={sort} aria-label="合集排序" onChange={(event) => update({ sort: event.target.value })}>
              {COLLECTION_SORTS.map((option) => (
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
            title="没有找到匹配的合集"
            description="试试更换关键词，或切换合集类型与直属媒体筛选。"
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
            <div className="v2-collection-grid">
              {items.map((collection) => (
                <article key={collection.collectionId} className="v2-collection-card" id={`collection-card-${collection.collectionId}`}>
                  <Link
                    to={collectionLink(collection.collectionId)}
                    className="v2-collection-card__main"
                    id={`collection-open-${collection.collectionId}`}
                  >
                    <div className="v2-collection-card__top">
                      <span className="v2-pill">{collectionKindLabel(collection.kind)}</span>
                      {collection.directItemCount === 0 ? (
                        <span className="v2-pill v2-pill--accent">成员导航</span>
                      ) : (
                        <span className="v2-pill v2-pill--muted">直属 {collection.directItemCount}</span>
                      )}
                    </div>
                    <h2>{collection.title}</h2>
                    <p className="v2-collection-card__meta">
                      {collection.treeCategory ? `${collection.treeCategory} · ` : ""}
                      {categoryLabel(collection.category)}
                    </p>
                    <div className="v2-collection-card__badge">{collectionBadgeText(collection)}</div>
                    <div className="v2-collection-card__stats">
                      <span><b>{collection.workCount}</b> 作品成员</span>
                      <span><b>{collection.collectionCount}</b> 嵌套合集</span>
                      <span><b>{formatBytes(collection.directItemBytes)}</b> 直属体积</span>
                    </div>
                    <span className="v2-collection-card__cta">
                      查看成员 <ArrowRight size={14} aria-hidden="true" />
                    </span>
                  </Link>
                  {collection.subject && (
                    <div className="v2-collection-card__foot">
                      <Link to={subjectLink(collection.subject.subjectId)} className="v2-meta-link">
                        {collection.subject.displayName}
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
              onChange={(next) => {
                const params = new URLSearchParams(searchParams);
                if (next > 1) params.set("page", String(next));
                else params.delete("page");
                const qs = params.toString();
                navigate({ pathname: location.pathname, search: qs ? `?${qs}` : "" }, { state: null });
                window.scrollTo({ top: 0, behavior: "auto" });
              }}
              idPrefix="collections-page"
            />
          </>
        )}
      </div>
    </div>
  );
}

export function V2CollectionDetailPage() {
  const { id = "" } = useParams();
  const query = useAsyncData(() => client.v2.collection(id), [id], Boolean(id));
  const detail = query.data;
  usePageTitle(detail ? `合集 · ${detail.title}` : "合集");
  const workMembers = useMemo(() => detail?.members.filter((member) => member.kind === "work") ?? [], [detail]);
  const nestedCollections = useMemo(() => detail?.members.filter((member) => member.kind !== "work") ?? [], [detail]);

  return (
    <div className="v2-collection-detail-page">
      <div className="v2-container v2-page-head">
        <div>
          <div className="v2-eyebrow">COLLECTION · 合集详情</div>
          <h1 id="results-heading" tabIndex={-1}>{detail?.title ?? "合集"}</h1>
          {detail && (
            <p>
              {collectionKindLabel(detail.kind)}
              {detail.treeCategory ? ` · ${detail.treeCategory}` : ""}
              {detail.category ? ` · ${categoryLabel(detail.category)}` : ""}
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
                <span id="collection-direct-count">直属媒体 {detail.directItemCount} 项</span>
                <span id="collection-member-count">成员 {detail.memberCount} 个</span>
                <span>作品成员 {detail.workCount}</span>
                <span>嵌套合集 {detail.collectionCount}</span>
                <span>直属体积 {formatBytes(detail.directItemBytes)}</span>
              </>
            ) : "正在读取…"}
          </div>
        </div>
        <div className="v2-page-head__actions">
          <Link to="/library/collections" className="v2-button v2-button--outline">
            <ArrowLeft size={15} aria-hidden="true" /> 返回合集目录
          </Link>
          {detail && (
            <Link to={`/library?collectionId=${encodeURIComponent(detail.collectionId)}`} className="v2-button v2-button--primary">
              在作品库中筛选此合集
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
            {detail.directItemCount === 0 && detail.memberCount > 0 ? (
              <div className="v2-member-notice" id="collection-empty-note" role="note">
                <Info size={17} aria-hidden="true" />
                <div>
                  <b>此合集没有直属媒体文件</b>
                  <p>
                    该合集的直属媒体数为 0，内容通过下方 {detail.memberCount} 个成员组织。
                    请从成员进入作品或嵌套合集继续浏览，这里不会显示为空。
                  </p>
                </div>
              </div>
            ) : detail.directItemCount === 0 && detail.memberCount === 0 ? (
              <div className="v2-member-notice v2-member-notice--empty" id="collection-empty-members-note" role="note">
                <Info size={17} aria-hidden="true" />
                <div>
                  <b>此合集暂无可见成员</b>
                  <p>
                    该合集没有直属媒体文件，也没有可导航的作品或嵌套合集。
                  </p>
                </div>
              </div>
            ) : null}
            {detail.directItemCount > 0 && (
              <section className="v2-detail-section" aria-labelledby="direct-items-title">
                <div className="v2-section-head">
                  <h2 id="direct-items-title">直属媒体文件</h2>
                  <span>{detail.directItemCount} 项 · {formatBytes(detail.directItemBytes)}</span>
                </div>
                <div className="v2-item-table-wrap">
                  <table className="v2-item-table">
                    <thead>
                      <tr>
                        <th scope="col">序号</th>
                        <th scope="col">文件名</th>
                        <th scope="col">类型</th>
                        <th scope="col">体积</th>
                      </tr>
                    </thead>
                    <tbody>
                      {detail.directItems.map((item) => (
                        <tr key={item.itemId}>
                          <td>{item.order}</td>
                          <td className="v2-item-name">{item.fileName}</td>
                          <td>{mediaTypeLabel(item.mediaType)}</td>
                          <td>{formatBytes(item.sizeBytes)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                <p className="v2-section-note">
                  <Info size={13} aria-hidden="true" />
                  条目信息仅包含文件名、类型与体积，不提供预览图或播放地址。
                </p>
              </section>
            )}

            <section className="v2-detail-section" aria-labelledby="members-title">
              <div className="v2-section-head">
                <h2 id="members-title">合集成员</h2>
                <span>{detail.memberCount} 个成员（{workMembers.length} 个作品 · {nestedCollections.length} 个嵌套合集）</span>
              </div>
              {detail.members.length > 0 ? (
                <ul className="v2-ref-list">
                  {detail.members.map((member) => (
                    <WorkRefRow key={member.workId} work={member} />
                  ))}
                </ul>
              ) : (
                <div id="collection-members-empty">
                  <EmptyState
                    title="该合集暂无可见成员"
                    description="目前没有可导航的作品或嵌套合集。"
                  />
                </div>
              )}
            </section>

          </>
        )}
      </div>
    </div>
  );
}
