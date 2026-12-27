import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import { ArrowLeft, Heart, History, Trash2 } from "lucide-react";
import type { MouseEvent as ReactMouseEvent } from "react";
import type { V2HistoryItem, V2HistoryListResult } from "@91/client";
import { client } from "@/client";
import { errorMessage, useAsyncData, usePageTitle } from "./hooks";
import { PageError, PageLoading, Pagination, V2Dialog } from "./shared";
import { HistoryCard } from "./ReadingCards";
import { VideoHistoryCard } from "./VideoPanels";
import { ImageHistoryCard, ViewHistoryCard } from "./HistoryCards";
import { useVideoWriteVersion } from "./videoWrites";
import { useUserData } from "./userData";
import {
  findV2Snapshot,
  getLastLibrarySearch,
  saveV2Snapshot,
  scheduleScrollRestore,
} from "./navigationMemory";
import { parsePositiveInt } from "./urlState";

const HISTORY_PAGE_SIZE = 12;

type HistoryType = "all" | "comic" | "video" | "image" | "view";

const HISTORY_TABS: { value: HistoryType; label: string; id: string }[] = [
  { value: "all", label: "全部", id: "history-filter-all" },
  { value: "comic", label: "漫画", id: "history-filter-comic" },
  { value: "video", label: "视频", id: "history-filter-video" },
  { value: "image", label: "图片", id: "history-filter-image" },
  { value: "view", label: "浏览", id: "history-filter-view" },
];

function parseHistoryType(value: string | null): HistoryType {
  return value === "comic" || value === "video" || value === "image" || value === "view" ? value : "all";
}

function tabCount(data: V2HistoryListResult | null, type: HistoryType): number {
  if (!data) return 0;
  if (type === "comic") return data.counts.comic;
  if (type === "video") return data.counts.video;
  if (type === "image") return data.counts.image;
  if (type === "view") return data.counts.view;
  return data.counts.all;
}

function HistoryEntryCard({ item }: { item: V2HistoryItem }) {
  if (item.kind === "video" && item.video) return <VideoHistoryCard item={item.video} />;
  if (item.kind === "comic" && item.comic) return <HistoryCard item={item.comic} />;
  if (item.kind === "image") return <ImageHistoryCard item={item} />;
  if (item.kind === "view") {
    if (item.video) return <VideoHistoryCard item={item.video} />;
    if (item.comic) return <HistoryCard item={item.comic} />;
    return <ViewHistoryCard item={item} />;
  }
  if (item.video) return <VideoHistoryCard item={item.video} />;
  if (item.comic) return <HistoryCard item={item.comic} />;
  return <ViewHistoryCard item={item} />;
}

export default function V2HistoryPage() {
  usePageTitle("历史记录");
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const { summary, clearHistory, videoWrites } = useUserData();
  const writeVersion = useVideoWriteVersion(videoWrites);
  const type = parseHistoryType(searchParams.get("type"));
  const page = parsePositiveInt(searchParams.get("page"), 1);
  const pageRef = useRef<HTMLDivElement>(null);
  const leavingRef = useRef(false);
  const pendingScrollRef = useRef<number | null>(null);
  const restoredMarkerRef = useRef("");
  const clearButtonRef = useRef<HTMLButtonElement>(null);
  const [clearOpen, setClearOpen] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [clearError, setClearError] = useState<string | null>(null);
  const [clearStatus, setClearStatus] = useState("");

  const query = useMemo(() => ({ type, page, videoWrites }), [type, page, videoWrites]);
  const historyQuery = useAsyncData(
    async () => ({ query, result: await client.v2.history({ type, page, pageSize: HISTORY_PAGE_SIZE }) }),
    [query, writeVersion],
  );
  // Preserve the mounted card through a late PUT, only for this exact query.
  const previous = useRef<typeof historyQuery.data>(null);
  useEffect(() => {
    if (historyQuery.data) previous.current = historyQuery.data;
  }, [historyQuery.data]);
  const response = historyQuery.data ?? (historyQuery.loading ? previous.current : null);
  const data = response?.query === query ? response.result : null;
  const items = data?.items ?? [];
  const totalPages = Math.max(1, data?.totalPages ?? 1);

  // Save scroll/focus so returning from the reader/player restores the history list.
  useEffect(() => {
    let frame = 0;
    const onScroll = () => {
      if (frame) return;
      frame = window.requestAnimationFrame(() => {
        frame = 0;
        if (leavingRef.current) return;
        const marker = `${location.key}:${location.search}`;
        const existing = findV2Snapshot(location.key, "/library/history", location.search);
        if (existing && restoredMarkerRef.current !== marker) return;
        saveV2Snapshot({
          key: location.key,
          path: "/library/history",
          search: location.search,
          scrollY: window.scrollY,
          focusId: existing?.focusId ?? null,
          videoWorkId: existing?.videoWorkId,
        });
      });
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      if (frame) window.cancelAnimationFrame(frame);
      window.removeEventListener("scroll", onScroll);
    };
  }, [location.key, location.search]);

  useEffect(() => {
    const marker = `${location.key}:${location.search}`;
    if (restoredMarkerRef.current === marker) return;
    const snapshot = findV2Snapshot(location.key, "/library/history", location.search);
    if (!snapshot) return;
    if (!data) {
      if (!snapshot.videoWorkId) return;
      // A slow response must not take the page back from the user.
      const cancel = () => { restoredMarkerRef.current = marker; };
      window.addEventListener("keydown", cancel, true);
      window.addEventListener("pointerdown", cancel, true);
      window.addEventListener("wheel", cancel, true);
      return () => {
        window.removeEventListener("keydown", cancel, true);
        window.removeEventListener("pointerdown", cancel, true);
        window.removeEventListener("wheel", cancel, true);
      };
    }
    restoredMarkerRef.current = marker;
    // A new episode replaces the previous video history card for the same work.
    const updated = snapshot.videoWorkId && data.items.find((item) =>
      item.kind === "video" && item.workId === snapshot.videoWorkId,
    )?.video;
    const fallback = updated ? "video-history-card-" + updated.itemId : "history-heading";
    scheduleScrollRestore(snapshot.scrollY, snapshot.focusId, fallback);
  }, [data, location.key, location.search]);

  useEffect(() => {
    if (!data) return;
    if (pendingScrollRef.current !== null) {
      const y = pendingScrollRef.current;
      pendingScrollRef.current = null;
      scheduleScrollRestore(y, "history-heading", "history-heading");
      return;
    }
    if (page > totalPages && (data.total > 0 || page > 1)) {
      const next = new URLSearchParams(searchParams);
      if (totalPages > 1) next.set("page", String(totalPages));
      else next.delete("page");
      setSearchParams(next, { replace: true, state: location.state });
    }
  }, [data, page, totalPages, searchParams, setSearchParams, location.state]);

  const selectType = (nextType: HistoryType) => {
    if (nextType === type && page === 1) return;
    const params = new URLSearchParams(searchParams);
    if (nextType === "all") params.delete("type");
    else params.set("type", nextType);
    params.delete("page");
    pendingScrollRef.current = 0;
    setSearchParams(params, { replace: true, state: location.state });
  };

  const goToPage = (next: number) => {
    const target = Math.min(Math.max(1, next), totalPages);
    if (target === page) return;
    pendingScrollRef.current = 0;
    const params = new URLSearchParams(searchParams);
    if (target > 1) params.set("page", String(target));
    else params.delete("page");
    setSearchParams(params, { replace: true, state: location.state });
  };

  const handleLinkCapture = useCallback((event: ReactMouseEvent<HTMLElement>) => {
    const target = event.target;
    if (typeof Element === "undefined" || !(target instanceof Element)) return;
    const anchor = target.closest("a");
    if (!(anchor instanceof HTMLAnchorElement)) return;
    const href = anchor.getAttribute("href") ?? "";
    if (!href.startsWith("/library/works/")) return;
    leavingRef.current = true;
    saveV2Snapshot({
      key: location.key,
      path: location.pathname,
      search: location.search,
      scrollY: window.scrollY,
      focusId: anchor.id || null,
      videoWorkId: anchor.matches(".v2-video-history-card") ? anchor.dataset.workId : undefined,
    });
  }, [location.key, location.pathname, location.search]);

  const goBack = () => {
    const state = location.state;
    if (state && typeof state === "object" && "v2Return" in state) {
      navigate(-1);
      return;
    }
    navigate(`/library${getLastLibrarySearch()}`);
  };

  const openClearDialog = () => {
    if (!data || data.total === 0) return;
    setClearError(null);
    setClearStatus("");
    setClearOpen(true);
  };

  const cancelClear = () => {
    if (clearing) return;
    setClearOpen(false);
    setClearError(null);
    window.requestAnimationFrame(() => clearButtonRef.current?.focus());
  };

  const confirmClear = async () => {
    if (clearing) return;
    setClearing(true);
    setClearError(null);
    try {
      const result = await clearHistory();
      setClearOpen(false);
      setClearStatus(
        `已清空 ${result.cleared} 条历史记录；收藏 ${summary?.favorites.total ?? 0} 项与续播进度仍保留。`,
      );
      const params = new URLSearchParams(searchParams);
      params.delete("page");
      setSearchParams(params, { replace: true, state: location.state });
      historyQuery.reload();
      window.requestAnimationFrame(() => clearButtonRef.current?.focus());
    } catch (error) {
      setClearError(errorMessage(error));
    } finally {
      setClearing(false);
    }
  };

  const counts = data?.counts;

  return (
    <div
      className="v2-history-page"
      id="history-page"
      ref={pageRef}
      onClickCapture={handleLinkCapture}
      data-history-epoch={data?.historyEpoch ?? ""}
      data-history-type={type}
    >
      <div className="v2-container v2-history-head">
        <div className="v2-history-head__top">
          <button type="button" id="history-back-link" className="v2-button v2-button--outline" onClick={goBack}>
            <ArrowLeft size={15} aria-hidden="true" /> 返回
          </button>
          <Link to="/library" className="v2-text-btn">返回作品库</Link>
          <Link to="/library/favorites" id="history-favorites-link" className="v2-text-btn">
            <Heart size={14} aria-hidden="true" /> 我的收藏
          </Link>
        </div>
        <div className="v2-history-head__main">
          <div>
            <div className="v2-eyebrow">HISTORY · 浏览与播放历史</div>
            <h1 id="history-heading" tabIndex={-1}>历史记录</h1>
            <p>
              统一记录当前账号的浏览作品、图片、漫画阅读与视频播放活动；漫画与视频进度直接来自现有进度表，
              清空历史只移除活动记录，不影响收藏与续播。
            </p>
          </div>
          <div className="v2-history-head__actions">
            <div className="v2-history-head__stats" aria-live="polite">
              <span id="history-total">{data ? `共 ${data.total} 条记录` : "正在读取…"}</span>
              <span id="history-page-summary">
                {data ? `第 ${page} / ${totalPages} 页 · 本页 ${items.length} 条` : ""}
              </span>
              {counts && (
                <span id="history-kind-summary">
                  漫画 {counts.comic} · 视频 {counts.video} · 图片 {counts.image} · 浏览 {counts.view}
                </span>
              )}
            </div>
            <button
              type="button"
              ref={clearButtonRef}
              id="history-clear-btn"
              className="v2-button v2-button--outline v2-history-clear-btn"
              disabled={!data || data.total === 0 || clearing}
              onClick={openClearDialog}
            >
              <Trash2 size={14} aria-hidden="true" /> 清空历史
            </button>
          </div>
        </div>
        <div className="v2-history-tabs" role="tablist" aria-label="历史类型筛选">
          {HISTORY_TABS.map((tab) => (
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
              <span>{data ? tabCount(data, tab.value) : "…"}</span>
            </button>
          ))}
        </div>
      </div>

      <div className="v2-container v2-history-body">
        {clearStatus && (
          <div className="v2-inline-note" id="history-clear-status" role="status">{clearStatus}</div>
        )}
        {historyQuery.error && !data ? (
          <div id="history-error">
            <PageError message={errorMessage(historyQuery.error)} onRetry={historyQuery.reload} />
          </div>
        ) : !data ? (
          <PageLoading label="正在读取历史记录…" />
        ) : items.length === 0 ? (
          counts?.all === 0 ? (
            <div className="v2-reading-empty" id="history-empty">
              <History size={28} aria-hidden="true" />
              <h2>还没有历史记录</h2>
              <p>打开作品、浏览图片、阅读漫画或播放视频后，会按当前账号记录在这里；清空历史不会影响收藏与续播进度。</p>
              <div className="v2-empty-actions">
                <Link to="/library" className="v2-button v2-button--primary">去作品库看看</Link>
                <Link to="/library/favorites" className="v2-button v2-button--outline">查看我的收藏</Link>
              </div>
            </div>
          ) : (
            <div className="v2-reading-empty" id="history-filter-empty">
              <History size={28} aria-hidden="true" />
              <h2>当前筛选下没有历史记录</h2>
              <p>切换其他类型，或回到全部历史查看。</p>
              <button type="button" className="v2-button v2-button--primary" onClick={() => selectType("all")}>
                查看全部历史
              </button>
            </div>
          )
        ) : (
          <>
            {historyQuery.error && (
              <div className="v2-inline-error" role="alert">刷新失败：{errorMessage(historyQuery.error)}</div>
            )}
            <div className="v2-reading-cards v2-reading-cards--history v2-history-list" id="history-list">
              {items.map((item) => (
                <HistoryEntryCard key={`${item.workId}:${item.kind}`} item={item} />
              ))}
            </div>
            <Pagination
              page={page}
              totalPages={totalPages}
              total={data.total}
              onChange={goToPage}
              idPrefix="history-page"
            />
          </>
        )}
      </div>

      <V2Dialog
        open={clearOpen}
        onClose={cancelClear}
        className="v2-confirm-dialog"
        labelledBy="clear-history-title"
      >
        <div className="v2-confirm-dialog__inner" id="clear-history-dialog">
          <div className="v2-eyebrow">CLEAR HISTORY</div>
          <h2 id="clear-history-title">清空历史记录？</h2>
          <p id="clear-history-desc">
            仅清空当前账号的历史活动记录（浏览作品、图片、漫画与视频）。收藏、漫画阅读进度与视频逐集播放进度不会被删除，继续观看 / 阅读入口仍会保留。
          </p>
          <div className="v2-confirm-dialog__summary" id="clear-history-summary">
            将清空 {data?.total ?? 0} 条记录 · 收藏 {summary?.favorites.total ?? 0} 项 · 续播 {summary?.continue.total ?? 0} 项将保留
          </div>
          {clearError && (
            <div className="v2-inline-error" id="clear-history-error" role="alert">{clearError}</div>
          )}
          <div className="v2-confirm-dialog__actions">
            <button
              type="button"
              id="clear-history-cancel"
              className="v2-button v2-button--outline"
              disabled={clearing}
              onClick={cancelClear}
              data-autofocus
            >
              取消
            </button>
            <button
              type="button"
              id="clear-history-confirm"
              className="v2-button v2-button--danger"
              disabled={clearing}
              onClick={() => { void confirmClear(); }}
            >
              <Trash2 size={14} aria-hidden="true" /> {clearing ? "正在清空…" : "确认清空历史"}
            </button>
          </div>
        </div>
      </V2Dialog>
    </div>
  );
}
