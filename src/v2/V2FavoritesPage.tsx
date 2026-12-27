import { useEffect, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import { ArrowLeft, ArrowRight, Heart, ImageIcon, ImageOff, X } from "lucide-react";
import { client } from "@/client";
import type { V2FavoriteItem } from "@91/client";
import { errorMessage, useAsyncData, usePageTitle } from "./hooks";
import { PageError, PageLoading, Pagination } from "./shared";
import { categoryLabel, workLink } from "./format";
import { formatReadingTime } from "./comicReaderModel";
import { videoLink } from "./VideoPanels";
import { findV2Snapshot, getLastLibrarySearch, saveV2Snapshot, scheduleScrollRestore } from "./navigationMemory";
import { useUserData } from "./userData";
import { parsePositiveInt } from "./urlState";

const FAVORITES_PAGE_SIZE = 12;

type FavoriteType = "all" | "work" | "image";

const FAVORITE_TABS: { value: FavoriteType; label: string; id: string }[] = [
  { value: "all", label: "全部", id: "favorites-filter-all" },
  { value: "work", label: "作品", id: "favorites-filter-work" },
  { value: "image", label: "图片", id: "favorites-filter-image" },
];

function parseFavoriteType(value: string | null): FavoriteType {
  return value === "work" || value === "image" ? value : "all";
}

function WorkFavoriteCover({ workId }: { workId: string }) {
  const [failed, setFailed] = useState(false);
  return (
    <span className="v2-favorite-card__cover" aria-hidden="true">
      {failed ? (
        <Heart size={24} />
      ) : (
        <img
          src={client.v2.workCoverUrl(workId)}
          alt=""
          loading="lazy"
          decoding="async"
          draggable={false}
          onError={() => setFailed(true)}
        />
      )}
    </span>
  );
}

function ImageFavoriteCover({ workId, itemId }: { workId: string; itemId: string }) {
  const [failed, setFailed] = useState(false);
  return (
    <span className="v2-favorite-card__cover" aria-hidden="true">
      {failed ? (
        <ImageIcon size={24} />
      ) : (
        <img
          src={client.v2.imageThumbnailUrl(workId, itemId)}
          alt=""
          loading="lazy"
          decoding="async"
          draggable={false}
          onError={() => setFailed(true)}
        />
      )}
    </span>
  );
}

export default function V2FavoritesPage() {
  usePageTitle("我的收藏");
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const { refresh } = useUserData();
  const type = parseFavoriteType(searchParams.get("type"));
  const page = parsePositiveInt(searchParams.get("page"), 1);
  const pageRef = useRef<HTMLDivElement>(null);
  const [pendingKey, setPendingKey] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [status, setStatus] = useState("");

  const query = useAsyncData(
    () => client.v2.favorites({ type, page, pageSize: FAVORITES_PAGE_SIZE }),
    [type, page],
  );
  const data = query.data;
  const items = data?.items ?? [];
  const totalPages = Math.max(1, data?.totalPages ?? 1);

  useEffect(() => {
    if (!data) return;
    const saved = findV2Snapshot(location.key, location.pathname, location.search);
    if (saved) scheduleScrollRestore(saved.scrollY, saved.focusId, "favorites-heading");
  }, [location, data]);

  useEffect(() => {
    if (!data) return;
    if (page > totalPages && (data.total > 0 || page > 1)) {
      const next = new URLSearchParams(searchParams);
      if (totalPages > 1) next.set("page", String(totalPages));
      else next.delete("page");
      setSearchParams(next, { replace: true, state: location.state });
    }
  }, [data, page, totalPages, searchParams, setSearchParams, location.state]);

  const selectType = (nextType: FavoriteType) => {
    const params = new URLSearchParams(searchParams);
    if (nextType === "all") params.delete("type");
    else params.set("type", nextType);
    params.delete("page");
    setActionError(null);
    setStatus("");
    setSearchParams(params, { replace: true, state: location.state });
  };

  const goToPage = (next: number) => {
    const target = Math.min(Math.max(1, next), totalPages);
    if (target === page) return;
    const params = new URLSearchParams(searchParams);
    if (target > 1) params.set("page", String(target));
    else params.delete("page");
    setSearchParams(params, { replace: true, state: location.state });
  };

  const removeFavorite = async (item: V2FavoriteItem) => {
    const key = item.targetType === "work" ? `work:${item.workId}` : `image:${item.itemId ?? ""}`;
    setPendingKey(key);
    setActionError(null);
    setStatus("");
    try {
      if (item.targetType === "work") {
        await client.v2.deleteWorkFavorite(item.workId);
      } else if (item.itemId) {
        await client.v2.deleteImageFavorite(item.workId, item.itemId);
      }
      setStatus(`已取消收藏：${item.workTitle}${item.targetType === "image" && item.fileName ? ` · ${item.fileName}` : ""}`);
      refresh();
      query.reload();
    } catch (error) {
      setActionError(`取消收藏失败：${errorMessage(error)}`);
    } finally {
      setPendingKey(null);
    }
  };

  const goBack = () => {
    const state = location.state;
    if (state && typeof state === "object" && "v2Return" in state) {
      navigate(-1);
      return;
    }
    navigate(`/library${getLastLibrarySearch()}`);
  };

  const counts = data?.counts ?? { all: 0, works: 0, images: 0 };
  const tabCount: Record<FavoriteType, number> = {
    all: counts.all,
    work: counts.works,
    image: counts.images,
  };
  const isFiltered = type !== "all";

  return (
    <div className="v2-favorites-page" id="favorites-page" ref={pageRef}>
      <div className="v2-container v2-history-head">
        <div className="v2-history-head__top">
          <button type="button" id="favorites-back-link" className="v2-button v2-button--outline" onClick={goBack}>
            <ArrowLeft size={15} aria-hidden="true" /> 返回
          </button>
          <Link to="/library" className="v2-text-btn">返回作品库</Link>
        </div>
        <div className="v2-history-head__main">
          <div>
            <div className="v2-eyebrow">FAVORITES · 我的收藏</div>
            <h1 id="favorites-heading" tabIndex={-1}>我的收藏</h1>
            <p>作品收藏与图片收藏统一保存在当前账号下；取消收藏只影响该条目，不会删除历史或续播进度。</p>
          </div>
          <div className="v2-history-head__stats" aria-live="polite">
            <span id="favorites-total">
              {data ? `共 ${data.total} 项 · 作品 ${counts.works} · 图片 ${counts.images}` : "正在读取…"}
            </span>
            <span id="favorites-page-summary">
              {data ? `第 ${page} / ${totalPages} 页 · 本页 ${items.length} 项` : ""}
            </span>
          </div>
        </div>
        <div className="v2-history-tabs" role="tablist" aria-label="收藏类型筛选">
          {FAVORITE_TABS.map((tab) => (
            <button
              key={tab.value}
              type="button"
              id={tab.id}
              role="tab"
              aria-selected={type === tab.value}
              className={`v2-history-tab${type === tab.value ? " is-active" : ""}`}
              onClick={() => selectType(tab.value)}
            >
              {tab.label}
              <span>{data ? tabCount[tab.value] : "…"}</span>
            </button>
          ))}
        </div>
      </div>

      <div className="v2-container v2-history-body">
        {status && <div className="v2-inline-note" id="favorites-status" role="status">{status}</div>}
        {actionError && <div className="v2-inline-error" id="favorites-error" role="alert">{actionError}</div>}
        {query.error && !data ? (
          <div id="favorites-load-error">
            <PageError message={errorMessage(query.error)} onRetry={query.reload} />
          </div>
        ) : !data ? (
          <PageLoading label="正在读取收藏…" />
        ) : items.length === 0 ? (
          <div className="v2-reading-empty" id="favorites-empty">
            <ImageOff size={28} aria-hidden="true" />
            <h2>{isFiltered ? "该分类下还没有收藏" : "还没有收藏"}</h2>
            <p>
              {isFiltered
                ? "切换到其他类型，或回到全部收藏查看。"
                : "在作品详情点击「收藏作品」，或在图片查看器中收藏图片后，会按当前账号出现在这里。"}
            </p>
            {isFiltered ? (
              <button type="button" className="v2-button v2-button--primary" onClick={() => selectType("all")}>
                查看全部收藏
              </button>
            ) : (
              <Link to="/library" className="v2-button v2-button--primary">去作品库看看</Link>
            )}
          </div>
        ) : (
          <>
            {query.error && (
              <div className="v2-inline-error" role="alert">刷新失败：{errorMessage(query.error)}</div>
            )}
            <div className="v2-favorites-grid" id="favorites-list">
              {items.map((item) => {
                const key = item.targetType === "work" ? `work:${item.workId}` : `image:${item.itemId ?? ""}`;
                const busy = pendingKey === key;
                if (item.targetType === "work") {
                  const video = item.workCategory === "video_work";
                  return (
                    <article
                      key={`work:${item.workId}`}
                      id={`favorite-card-work-${item.workId}`}
                      className="v2-favorite-card"
                      data-target-type="work"
                      data-work-id={item.workId}
                    >
                      <Link
                        id={`favorite-open-${item.workId}`}
                        to={video ? videoLink(item.workId) : workLink(item.workId)}
                        state={video ? { v2Return: true, v2PlayerFromList: true } : { v2Return: true }}
                        onClick={(event) => saveV2Snapshot({
                          key: location.key, path: location.pathname, search: location.search,
                          scrollY: window.scrollY, focusId: event.currentTarget.id,
                        })}
                        className="v2-favorite-card__main"
                      >
                        <WorkFavoriteCover workId={item.workId} />
                        <span className="v2-favorite-card__body">
                          <span className="v2-favorite-card__kind">
                            <Heart size={12} fill="currentColor" aria-hidden="true" /> 作品收藏
                          </span>
                          <b className="v2-favorite-card__title">{item.workTitle}</b>
                          <span className="v2-favorite-card__meta">
                            {categoryLabel(item.workCategory)} · 收藏于 {formatReadingTime(item.createdAt)}
                          </span>
                          <span className="v2-favorite-card__go">
                            {video ? "播放视频" : "查看作品"} <ArrowRight size={13} aria-hidden="true" />
                          </span>
                        </span>
                      </Link>
                      <button
                        type="button"
                        id={`favorite-remove-work-${item.workId}`}
                        className="v2-button v2-button--outline v2-button--sm v2-favorite-card__remove"
                        disabled={busy}
                        onClick={() => { void removeFavorite(item); }}
                      >
                        <X size={13} aria-hidden="true" /> {busy ? "正在取消…" : "取消收藏"}
                      </button>
                    </article>
                  );
                }
                const itemId = item.itemId ?? "";
                return (
                  <article
                    key={`image:${itemId}`}
                    id={`favorite-card-image-${itemId}`}
                    className="v2-favorite-card"
                    data-target-type="image"
                    data-work-id={item.workId}
                    data-item-id={itemId}
                  >
                    <Link
                      to={`${workLink(item.workId)}?tab=image&image=${encodeURIComponent(itemId)}`}
                      state={{ v2Return: true }}
                      className="v2-favorite-card__main"
                    >
                      <ImageFavoriteCover workId={item.workId} itemId={itemId} />
                      <span className="v2-favorite-card__body">
                        <span className="v2-favorite-card__kind">
                          <ImageIcon size={12} aria-hidden="true" /> 图片收藏
                        </span>
                        <b className="v2-favorite-card__title">{item.workTitle}</b>
                        <span className="v2-favorite-card__meta">
                          {item.fileName} · 收藏于 {formatReadingTime(item.createdAt)}
                        </span>
                        <span className="v2-favorite-card__go">
                          查看图片 <ArrowRight size={13} aria-hidden="true" />
                        </span>
                      </span>
                    </Link>
                    <button
                      type="button"
                      id={`favorite-remove-image-${itemId}`}
                      className="v2-button v2-button--outline v2-button--sm v2-favorite-card__remove"
                      disabled={busy}
                      onClick={() => { void removeFavorite(item); }}
                    >
                      <X size={13} aria-hidden="true" /> {busy ? "正在取消…" : "取消收藏"}
                    </button>
                  </article>
                );
              })}
            </div>
            <Pagination
              page={page}
              totalPages={totalPages}
              total={data.total}
              onChange={goToPage}
              idPrefix="favorites-page"
            />
          </>
        )}
      </div>
    </div>
  );
}
