import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import { Link, useLocation } from "react-router";
import {
  ArrowRight,
  BookOpen,
  Clock,
  Heart,
  History,
  ImageOff,
  LibraryBig,
  Play,
  RotateCcw,
} from "lucide-react";
import { client } from "@/client";
import type {
  V2ContinueItem,
  V2HomeResult,
  V2HomeWork,
  V2WorkSummary,
} from "@91/client";
import { useOptionalAuth } from "@/admin/AuthContext";
import { errorMessage, usePageTitle } from "./hooks";
import { PageError, PageLoading, WorkMetaLinks, MediaIcon } from "./shared";
import {
  categoryLabel,
  formatBytes,
  primaryMediaType,
  subjectRoleLabel,
  workLink,
  workMediaSummary,
} from "./format";
import { formatReadingTime, readerLink } from "./comicReaderModel";
import { formatPlaybackTime } from "./videoPlayerModel";
import { videoLink } from "./VideoPanels";
import { useUserData } from "./userData";
import {
  findV2Snapshot,
  saveV2Snapshot,
  scheduleScrollRestore,
} from "./navigationMemory";

const POSTER_COUNT = 8;
const RULE_PICK_COUNT = 3;
const CONTINUE_COUNT = 2;

function pad2(value: number): string {
  return String(value).padStart(2, "0");
}

function useHomeData(userId: number | null) {
  const userIdRef = useRef(userId);
  userIdRef.current = userId;
  const [data, setData] = useState<V2HomeResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const generationRef = useRef(0);
  const backgroundTimerRef = useRef<number | null>(null);

  const clearBackgroundTimer = useCallback(() => {
    if (backgroundTimerRef.current !== null && typeof window !== "undefined") {
      window.clearTimeout(backgroundTimerRef.current);
      backgroundTimerRef.current = null;
    }
  }, []);

  const load = useCallback((background: boolean) => {
    const generation = ++generationRef.current;
    const requestUser = userIdRef.current;
    if (!background) {
      setLoading(true);
      setError(null);
    }
    client.v2.home().then(
      (next) => {
        if (generationRef.current !== generation) return;
        // Never render a payload across an account change, including a late
        // response that arrives after logout or a switch to another user.
        if (userIdRef.current !== requestUser) return;
        if (requestUser !== null && next.userId !== requestUser) return;
        setData(next);
        setError(null);
        setLoading(false);
      },
      (nextError) => {
        if (generationRef.current !== generation) return;
        setError(nextError);
        setLoading(false);
      },
    );
  }, []);

  useEffect(() => {
    clearBackgroundTimer();
    generationRef.current++;
    setData(null);
    setError(null);
    setLoading(true);
    load(false);
    return () => {
      generationRef.current++;
      clearBackgroundTimer();
    };
  }, [userId, load, clearBackgroundTimer]);

  // Coming back from the detail page, reader or player may have changed
  // continue progress or favorites; refresh quietly without clearing the page.
  // A short delay lets a focus-triggered session recheck settle first, so an
  // account switch does not also fire an obsolete request for the old user.
  useEffect(() => {
    const refreshInBackground = () => {
      clearBackgroundTimer();
      backgroundTimerRef.current = window.setTimeout(() => {
        backgroundTimerRef.current = null;
        load(true);
      }, 250);
    };
    const onVisibility = () => {
      if (document.visibilityState === "visible") refreshInBackground();
    };
    window.addEventListener("focus", refreshInBackground);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      clearBackgroundTimer();
      window.removeEventListener("focus", refreshInBackground);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [load, clearBackgroundTimer]);

  return {
    data,
    loading,
    error,
    reload: () => load(false),
  };
}

function HomeCover({
  workId,
  title,
  mediaType,
  className,
  eager = false,
  decorative = false,
}: {
  workId: string;
  title: string;
  mediaType?: string;
  className: string;
  eager?: boolean;
  decorative?: boolean;
}) {
  const [state, setState] = useState<"loading" | "loaded" | "error">("loading");
  useEffect(() => {
    setState("loading");
  }, [workId]);
  if (state === "error") {
    return (
      <span className={`${className} v2-home-cover-fallback v2-home-cover-fallback--${mediaType || "other"}`} data-cover-state="error" aria-hidden="true">
        {mediaType ? <MediaIcon mediaType={mediaType} size={22} /> : <ImageOff size={22} aria-hidden="true" />}
      </span>
    );
  }
  return (
    <img
      className={`${className}${state === "loaded" ? " is-loaded" : ""}`}
      data-cover-state={state}
      src={client.v2.workCoverUrl(workId)}
      alt={decorative ? "" : `${title} 封面`}
      loading={eager ? "eager" : "lazy"}
      fetchPriority={eager ? "high" : undefined}
      decoding="async"
      draggable={false}
      onLoad={() => setState("loaded")}
      onError={() => setState("error")}
    />
  );
}

function HomeFavoriteButton({
  id,
  workId,
  title,
  favorited,
  pending,
  onToggle,
  className = "",
  showLabel = false,
}: {
  id: string;
  workId: string;
  title: string;
  favorited: boolean;
  pending: boolean;
  onToggle: (workId: string) => void;
  className?: string;
  showLabel?: boolean;
}) {
  return (
    <button
      type="button"
      id={id}
      className={`v2-home-fav${favorited ? " is-fav" : ""}${className ? ` ${className}` : ""}`}
      aria-pressed={favorited}
      aria-label={`${favorited ? "取消收藏" : "收藏"}：${title}`}
      title={favorited ? "取消收藏" : "收藏作品"}
      disabled={pending}
      onClick={(event) => {
        event.preventDefault();
        event.stopPropagation();
        onToggle(workId);
      }}
    >
      <Heart size={16} fill={favorited ? "currentColor" : "none"} aria-hidden="true" />
      {showLabel && <span>{pending ? "处理中…" : favorited ? "已收藏" : "收藏"}</span>}
    </button>
  );
}

function continueLink(item: V2ContinueItem): string {
  if (item.kind === "comic" && item.comic) {
    return readerLink(item.workId, item.comic.finished ? { fromStart: true } : {});
  }
  if (item.kind === "video" && item.video) {
    return videoLink(item.workId, item.video.itemId);
  }
  return workLink(item.workId);
}

function ContinueCard({
  item,
  onNavigate,
}: {
  item: V2ContinueItem;
  onNavigate: (focusId: string) => void;
}) {
  const comic = item.comic;
  const video = item.video;
  if (!comic && !video) return null;
  const isComic = item.kind === "comic" && Boolean(comic);
  const percent = isComic ? comic?.percent ?? 0 : video?.percent ?? 0;
  const finished = isComic ? Boolean(comic?.finished) : Boolean(video?.finished);
  const action = isComic ? (finished ? "重新阅读" : "继续阅读") : (finished ? "重新播放" : "继续观看");
  const kindLabel = isComic ? "继续阅读" : "继续观看";
  const detail = isComic
    ? `${comic?.chapterTitle ?? "漫画"} · 第 ${(comic?.globalIndex ?? 0) + 1} / ${comic?.totalPages ?? 0} 页`
    : `第 ${video?.episodeIndex ?? 1} / ${video?.episodeCount ?? 1} 集 · ${formatPlaybackTime((video?.positionMs ?? 0) / 1000)} / ${formatPlaybackTime((video?.durationMs ?? 0) / 1000)}`;
  const updatedAt = isComic ? comic?.updatedAt ?? item.updatedAt : video?.updatedAt ?? item.updatedAt;
  const resumeTo = continueLink(item);
  const mediaType = isComic ? "image" : "video";
  return (
    <article className="v2-home-continue-card" id={`home-continue-card-${item.workId}`} data-work-id={item.workId} data-kind={item.kind}>
      <Link
        to={resumeTo}
        state={{ v2Return: true, ...(isComic ? { v2ReaderFromList: true } : { v2PlayerFromList: true }) }}
        id={`home-continue-resume-${item.workId}`}
        className="v2-home-continue-card__art"
        aria-label={`${action}：${item.workTitle}，${detail}，已完成 ${percent}%`}
        onClick={() => onNavigate(`home-continue-resume-${item.workId}`)}
      >
        <HomeCover workId={item.workId} title={item.workTitle} mediaType={mediaType} className="v2-home-continue-card__cover" />
        <span className="v2-home-continue-card__shade" aria-hidden="true" />
        <span className="v2-home-continue-card__kind">
          {isComic ? <BookOpen size={13} aria-hidden="true" /> : <Play size={13} aria-hidden="true" />}
          {kindLabel}
        </span>
        <span className="v2-home-continue-card__play" aria-hidden="true">
          {isComic ? <BookOpen size={22} /> : <Play size={22} />}
        </span>
        <span className="v2-home-continue-card__pct">{percent}%</span>
      </Link>
      <div className="v2-home-continue-card__body">
        <div className="v2-home-continue-card__top">
          <span className="v2-eyebrow">{isComic ? "COMIC · 漫画" : "VIDEO · 视频"}</span>
          <Link
            to={workLink(item.workId)}
            state={{ v2Return: true }}
            id={`home-continue-detail-${item.workId}`}
            className="v2-text-btn"
            onClick={() => onNavigate(`home-continue-detail-${item.workId}`)}
          >
            作品详情 <ArrowRight size={13} aria-hidden="true" />
          </Link>
        </div>
        <h3 className="v2-home-continue-card__title">{item.workTitle}</h3>
        <p className="v2-home-continue-card__meta">{detail}</p>
        <div className="v2-home-progress">
          <div className="v2-home-progress__top">
            <span>{isComic ? <BookOpen size={12} aria-hidden="true" /> : <Play size={12} aria-hidden="true" />} {action}</span>
            <b>{percent}%</b>
          </div>
          <span className="v2-home-progress__track" aria-hidden="true">
            <span style={{ width: `${Math.max(0, Math.min(100, percent))}%` }} />
          </span>
        </div>
        <div className="v2-home-continue-card__actions">
          <Link
            to={resumeTo}
            state={{ v2Return: true, ...(isComic ? { v2ReaderFromList: true } : { v2PlayerFromList: true }) }}
            id={`home-continue-btn-${item.workId}`}
            className="v2-button v2-button--primary v2-button--sm"
            onClick={() => onNavigate(`home-continue-btn-${item.workId}`)}
          >
            {isComic ? <BookOpen size={14} aria-hidden="true" /> : <Play size={14} aria-hidden="true" />}
            {action}
          </Link>
          <span className="v2-home-continue-card__updated">
            <Clock size={12} aria-hidden="true" /> {formatReadingTime(updatedAt)}
          </span>
        </div>
      </div>
    </article>
  );
}

function RuleCard({
  work,
  large,
  favorited,
  pending,
  onToggleFavorite,
  onNavigate,
}: {
  work: V2HomeWork;
  large: boolean;
  favorited: boolean;
  pending: boolean;
  onToggleFavorite: (workId: string) => void;
  onNavigate: (focusId: string) => void;
}) {
  const primary = primaryMediaType(work);
  return (
    <article
      className={`v2-home-rule-card${large ? " is-large" : ""}`}
      id={`home-rule-card-${work.workId}`}
      data-work-id={work.workId}
    >
      <Link
        to={workLink(work.workId)}
        state={{ v2Return: true }}
        id={`home-rule-open-${work.workId}`}
        className="v2-home-rule-card__main"
        onClick={() => onNavigate(`home-rule-open-${work.workId}`)}
      >
        <span className="v2-home-rule-card__art">
          <HomeCover workId={work.workId} title={work.title} mediaType={primary} className="v2-home-rule-card__cover" />
          <span className="v2-home-rule-card__badge">推荐</span>
        </span>
        <span className="v2-home-rule-card__copy">
          <span className="v2-eyebrow">
            {categoryLabel(work.category)}{work.treeCategory ? ` · ${work.treeCategory}` : ""}
          </span>
          <b className="v2-home-rule-card__title">{work.title}</b>
          <span className="v2-home-rule-card__meta">
            {workMediaSummary(work)} · {work.itemCount} 个文件 · {formatBytes(work.itemBytes)}
          </span>
          {work.subject && (
            <span className="v2-home-rule-card__subject">
              {subjectRoleLabel(work.subject.subjectType)} · {work.subject.displayName}
            </span>
          )}
          <span className="v2-home-rule-card__cta">
            查看作品 <ArrowRight size={14} aria-hidden="true" />
          </span>
        </span>
      </Link>
      <div className="v2-home-rule-card__foot">
        <WorkMetaLinks work={work} />
        <HomeFavoriteButton
          id={`home-rule-fav-${work.workId}`}
          workId={work.workId}
          title={work.title}
          favorited={favorited}
          pending={pending}
          onToggle={onToggleFavorite}
          className="v2-home-fav--icon"
        />
      </div>
    </article>
  );
}

function PosterCard({
  work,
  favorited,
  pending,
  onToggleFavorite,
  onNavigate,
}: {
  work: V2HomeWork;
  favorited: boolean;
  pending: boolean;
  onToggleFavorite: (workId: string) => void;
  onNavigate: (focusId: string) => void;
}) {
  const primary = primaryMediaType(work);
  const progress = work.progress;
  return (
    <article className="v2-home-poster-card" id={`home-poster-card-${work.workId}`} data-work-id={work.workId}>
      <Link
        to={workLink(work.workId)}
        state={{ v2Return: true }}
        id={`home-poster-open-${work.workId}`}
        className="v2-home-poster-card__main"
        onClick={() => onNavigate(`home-poster-open-${work.workId}`)}
      >
        <span className="v2-home-poster-card__art">
          <HomeCover workId={work.workId} title={work.title} mediaType={primary} className="v2-home-poster-card__cover" />
          <span className="v2-home-poster-card__hover">
            查看作品 <ArrowRight size={15} aria-hidden="true" />
          </span>
          {progress && (
            <span className="v2-home-poster-card__progress">
              <span className="v2-home-poster-card__progress-text">
                {progress.kind === "comic" ? "已读" : "已看"} {progress.percent}%{progress.finished ? " · 已完成" : ""}
              </span>
              <span className="v2-home-progress__track" aria-hidden="true">
                <span style={{ width: `${Math.max(0, Math.min(100, progress.percent))}%` }} />
              </span>
            </span>
          )}
        </span>
        <span className="v2-home-poster-card__copy">
          <span className="v2-home-poster-card__kicker">
            {categoryLabel(work.category)}{work.treeCategory ? ` · ${work.treeCategory}` : ""}
          </span>
          <b className="v2-home-poster-card__title">{work.title}</b>
          <span className="v2-home-poster-card__meta">{workMediaSummary(work)} · {formatBytes(work.itemBytes)}</span>
        </span>
      </Link>
      <div className="v2-home-poster-card__foot">
        <span className="v2-home-poster-card__subject">
          {work.subject ? `${subjectRoleLabel(work.subject.subjectType)} · ${work.subject.displayName}` : work.collections[0]?.title ?? "未关联作者"}
        </span>
        <HomeFavoriteButton
          id={`home-poster-fav-${work.workId}`}
          workId={work.workId}
          title={work.title}
          favorited={favorited}
          pending={pending}
          onToggle={onToggleFavorite}
          className="v2-home-fav--icon"
        />
      </div>
    </article>
  );
}

export default function V2HomePage() {
  usePageTitle("首页");
  const location = useLocation();
  const auth = useOptionalAuth();
  const userId = auth?.userId ?? null;
  const userIdRef = useRef(userId);
  userIdRef.current = userId;
  const { summary, refresh: refreshUserData } = useUserData();
  const { data, loading, error, reload } = useHomeData(userId);
  const [featureIndex, setFeatureIndex] = useState(0);
  const featureIndexRef = useRef(0);
  featureIndexRef.current = featureIndex;
  const pickRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const [favoriteOverrides, setFavoriteOverrides] = useState<Record<string, boolean>>({});
  const [pendingFavorite, setPendingFavorite] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [status, setStatus] = useState("");
  const restoredMarkerRef = useRef("");
  const leavingRef = useRef(false);
  const focusIdRef = useRef<string | null>(null);
  const pageRef = useRef<HTMLDivElement>(null);

  const features = data?.features ?? [];
  const activeIndex = features.length ? Math.min(featureIndex, features.length - 1) : 0;
  const feature = features[activeIndex] ?? null;

  const saveHomeSnapshot = useCallback((focusId?: string | null, homeFeature = featureIndexRef.current) => {
    if (typeof window === "undefined") return;
    saveV2Snapshot({
      key: location.key,
      path: "/",
      search: location.search,
      scrollY: window.scrollY,
      focusId: focusId ?? focusIdRef.current,
      homeFeature,
    });
  }, [location.key, location.search]);

  useEffect(() => {
    setFavoriteOverrides({});
    setPendingFavorite(null);
    setActionError(null);
    setStatus("");
  }, [data, userId]);

  useEffect(() => {
    if (!data) return;
    const marker = `${location.key}:${location.search}`;
    if (restoredMarkerRef.current === marker) return;
    restoredMarkerRef.current = marker;
    const snapshot = findV2Snapshot(location.key, "/", location.search);
    if (!snapshot) return;
    const maxFeature = Math.max(0, (data.features?.length ?? 1) - 1);
    if (typeof snapshot.homeFeature === "number" && snapshot.homeFeature >= 0) {
      const next = Math.min(snapshot.homeFeature, maxFeature);
      setFeatureIndex(next);
      featureIndexRef.current = next;
    }
    focusIdRef.current = snapshot.focusId;
    scheduleScrollRestore(snapshot.scrollY, snapshot.focusId, "home-hero-title");
  }, [data, location.key, location.search]);

  useEffect(() => {
    const onScroll = () => {
      if (leavingRef.current) return;
      const marker = `${location.key}:${location.search}`;
      const existing = findV2Snapshot(location.key, "/", location.search);
      if (existing && restoredMarkerRef.current !== marker) return;
      saveHomeSnapshot(focusIdRef.current, featureIndexRef.current);
    };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => window.removeEventListener("scroll", onScroll);
  }, [location.key, location.search, saveHomeSnapshot]);

  useEffect(() => {
    const onFocusIn = (event: FocusEvent) => {
      const target = event.target;
      if (!(target instanceof HTMLElement) || !target.id) return;
      if (target.closest("#v2-home-page")) focusIdRef.current = target.id;
    };
    document.addEventListener("focusin", onFocusIn);
    return () => document.removeEventListener("focusin", onFocusIn);
  }, []);

  const selectFeature = (index: number) => {
    const max = Math.max(0, features.length - 1);
    const next = Math.min(Math.max(0, index), max);
    setFeatureIndex(next);
    featureIndexRef.current = next;
    saveHomeSnapshot(`home-hero-pick-${next}`, next);
  };

  const onPickKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (!features.length) return;
    let next = -1;
    if (event.key === "ArrowDown" || event.key === "ArrowRight") next = (index + 1) % features.length;
    else if (event.key === "ArrowUp" || event.key === "ArrowLeft") next = (index - 1 + features.length) % features.length;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = features.length - 1;
    else return;
    event.preventDefault();
    selectFeature(next);
    window.requestAnimationFrame(() => pickRefs.current[next]?.focus());
  };

  const isFavorited = (work: V2HomeWork) => favoriteOverrides[work.workId] ?? work.favorited;

  const toggleFavorite = async (workId: string) => {
    const work = [...features, ...(data?.rulePicks ?? []), ...(data?.posters ?? [])].find((item) => item.workId === workId);
    if (!work) return;
    const current = isFavorited(work);
    const requestUser = userIdRef.current;
    setPendingFavorite(workId);
    setActionError(null);
    setStatus("");
    try {
      if (current) await client.v2.deleteWorkFavorite(workId);
      else await client.v2.setWorkFavorite(workId);
      if (userIdRef.current !== requestUser) return;
      setFavoriteOverrides((previous) => ({ ...previous, [workId]: !current }));
      setStatus(`${current ? "已取消收藏" : "已收藏"}：${work.title}`);
      refreshUserData();
    } catch (nextError) {
      if (userIdRef.current === requestUser) setActionError(`收藏操作失败：${errorMessage(nextError)}`);
    } finally {
      if (userIdRef.current === requestUser) setPendingFavorite(null);
    }
  };

  const onNavigate = (focusId: string) => {
    leavingRef.current = true;
    saveHomeSnapshot(focusId, featureIndexRef.current);
  };

  const resumeTarget = useMemo(() => {
    if (!feature?.progress) return null;
    const progress = feature.progress;
    if (progress.kind === "comic") {
      return {
        to: readerLink(feature.workId, progress.finished ? { fromStart: true } : {}),
        label: progress.finished ? "重新阅读" : "继续阅读",
        icon: "comic" as const,
      };
    }
    return {
      to: videoLink(feature.workId, progress.itemId),
      label: progress.finished ? "重新播放" : "继续播放",
      icon: "video" as const,
    };
  }, [feature]);

  const visibleContinue = (data?.continue ?? []).filter((item) => item.comic || item.video).slice(0, CONTINUE_COUNT);
  const rulePicks = (data?.rulePicks ?? []).slice(0, RULE_PICK_COUNT);
  const posters = (data?.posters ?? []).slice(0, POSTER_COUNT);

  if (!data && loading) {
    return (
      <div className="v2-home-page" id="v2-home-page">
        <div id="home-loading">
          <PageLoading label="正在读取首页…" />
        </div>
      </div>
    );
  }
  if (!data && error) {
    return (
      <div className="v2-home-page" id="v2-home-page">
        <div className="v2-container v2-home-state" id="home-error">
          <PageError message={errorMessage(error)} onRetry={reload} />
        </div>
      </div>
    );
  }
  if (!data) return null;

  const heroPrimary = feature ? primaryMediaType(feature) : "";
  const heroProgress = feature?.progress;

  return (
    <div
      className="v2-home-page"
      id="v2-home-page"
      ref={pageRef}
      data-user-id={data.userId}
      data-rule-id={data.rule.id}
      data-rule-editorial={data.rule.editorial ? "true" : "false"}
    >
      {status && <div className="v2-inline-note v2-home-status" id="home-status" role="status">{status}</div>}
      {actionError && <div className="v2-inline-error v2-home-status" id="home-action-error" role="alert">{actionError}</div>}
      {Boolean(error) && (
        <div className="v2-inline-error v2-home-status" id="home-refresh-error" role="alert">
          刷新首页失败：{errorMessage(error)}
          <button type="button" className="v2-text-btn" onClick={reload}>
            <RotateCcw size={13} aria-hidden="true" /> 重试
          </button>
        </div>
      )}

      {!feature ? (
        <section className="v2-home-empty-hero" id="home-empty" aria-labelledby="home-empty-title">
          <div className="v2-container v2-home-empty-hero__inner">
            <div className="v2-eyebrow">HOME · 首页</div>
            <h1 id="home-empty-title" tabIndex={-1}>资源库暂无可见作品</h1>
            <p>
              目前还没有可展示的作品。导入或下载作品后，这里会显示推荐、海报与继续观看入口。
            </p>
            <div className="v2-home-empty-hero__actions">
              <Link to="/library" className="v2-button v2-button--primary" id="home-empty-library-link">
                前往作品库 <ArrowRight size={15} aria-hidden="true" />
              </Link>
            </div>
            <div className="v2-home-empty-hero__stats">
              <span>含媒体作品 0</span>
              <span>媒体条目 0</span>
              <span>推荐 0</span>
            </div>
          </div>
        </section>
      ) : (
        <section
          className={`v2-home-hero v2-home-hero--${heroPrimary || "empty"}`}
          id="home-hero"
          aria-labelledby="home-hero-title"
          data-feature-index={activeIndex}
          data-feature-id={feature.workId}
          data-rule-id={data.rule.id}
        >
          <div className="v2-home-hero__art" aria-hidden="true">
            <HomeCover
              workId={feature.workId}
              title={feature.title}
              mediaType={heroPrimary}
              className="v2-home-hero__img"
              eager
              decorative
            />
            <div className="v2-home-hero__shade" />
          </div>
          <div className="v2-container v2-home-hero__inner">
            <div className="v2-home-hero__main">
              <div className="v2-home-hero__copy">
                <div className="v2-home-hero__kicker">
                  <span className="v2-home-hero__dot" aria-hidden="true" />
                  <span>推荐</span>
                  <span className="v2-home-hero__sep" aria-hidden="true">/</span>
                  <span>{categoryLabel(feature.category)} · {feature.treeCategory || "未分类"}</span>
                </div>
                <h1 id="home-hero-title" tabIndex={-1}>{feature.title}</h1>
                <p className="v2-home-hero__meta">
                  {feature.subject && <span>{subjectRoleLabel(feature.subject.subjectType)} · {feature.subject.displayName}</span>}
                  {feature.series && <span>系列 · {feature.series.title}</span>}
                  {feature.collections[0] && <span>合集 · {feature.collections[0].title}</span>}
                  <span>{workMediaSummary(feature)}</span>
                  <span>{feature.itemCount} 个文件 · {formatBytes(feature.itemBytes)}</span>
                </p>
                <p className="v2-home-hero__blurb">
                  {feature.subject ? `${feature.subject.displayName} 的作品。` : ""}
                  打开作品即可浏览其中的全部内容。
                </p>
                <div className="v2-home-hero__actions">
                  <Link
                    to={workLink(feature.workId)}
                    state={{ v2Return: true }}
                    id="home-hero-open"
                    className="v2-button v2-button--primary v2-home-hero__btn"
                    onClick={() => onNavigate("home-hero-open")}
                  >
                    打开作品 <ArrowRight size={16} aria-hidden="true" />
                  </Link>
                  {resumeTarget ? (
                    <Link
                      to={resumeTarget.to}
                      state={{ v2Return: true, ...(resumeTarget.icon === "comic" ? { v2ReaderFromList: true } : { v2PlayerFromList: true }) }}
                      id="home-hero-resume"
                      className="v2-home-glass-btn"
                      onClick={() => onNavigate("home-hero-resume")}
                    >
                      {resumeTarget.icon === "comic" ? <BookOpen size={16} aria-hidden="true" /> : <Play size={16} aria-hidden="true" />}
                      {resumeTarget.label}
                      <span>{heroProgress?.percent ?? 0}%</span>
                    </Link>
                  ) : (
                    <Link
                      to={workLink(feature.workId)}
                      state={{ v2Return: true }}
                      id="home-hero-start"
                      className="v2-home-glass-btn"
                      onClick={() => onNavigate("home-hero-start")}
                    >
                      <Play size={16} aria-hidden="true" /> 开始浏览
                    </Link>
                  )}
                  <HomeFavoriteButton
                    id="home-hero-fav"
                    workId={feature.workId}
                    title={feature.title}
                    favorited={isFavorited(feature)}
                    pending={pendingFavorite === feature.workId}
                    onToggle={(workId) => { void toggleFavorite(workId); }}
                    className="v2-home-hero__fav"
                    showLabel
                  />
                </div>
              </div>
              <div className="v2-home-hero__picks" role="group" aria-label="推荐作品">
                <div className="v2-home-hero__picks-label">
                  推荐 {pad2(activeIndex + 1)} <span>/ {pad2(features.length)}</span>
                </div>
                {features.map((work, index) => (
                  <button
                    key={work.workId}
                    ref={(node) => { pickRefs.current[index] = node; }}
                    type="button"
                    id={`home-hero-pick-${index}`}
                    className={`v2-home-hero__pick${index === activeIndex ? " is-active" : ""}`}
                    data-work-id={work.workId}
                    aria-pressed={index === activeIndex}
                    aria-label={`推荐 ${index + 1}：${work.title}`}
                    onClick={() => selectFeature(index)}
                    onKeyDown={(event) => onPickKeyDown(event, index)}
                  >
                    <span className="v2-home-hero__pick-no">{pad2(index + 1)}</span>
                    <span className="v2-home-hero__pick-art">
                      <HomeCover
                        workId={work.workId}
                        title={work.title}
                        mediaType={primaryMediaType(work)}
                        className="v2-home-hero__pick-img"
                        decorative
                      />
                    </span>
                    <span className="v2-home-hero__pick-copy">
                      <b>{work.title}</b>
                      <em>{categoryLabel(work.category)} · {workMediaSummary(work)}</em>
                    </span>
                  </button>
                ))}
              </div>
            </div>
            <div className="v2-home-hero__foot">
              <div className="v2-home-hero__stats">
                <span id="home-stat-works"><LibraryBig size={14} aria-hidden="true" /> 含媒体作品 {data.stats.works}</span>
                <span id="home-stat-items"><ImageOff size={14} aria-hidden="true" /> 媒体条目 {data.stats.items}</span>
                <span id="home-stat-bytes"><LibraryBig size={14} aria-hidden="true" /> {formatBytes(data.stats.bytes)}</span>
                <span id="home-stat-favorites"><Heart size={14} aria-hidden="true" /> 收藏 {summary ? summary.favorites.total : "…"}</span>
                <span id="home-stat-history"><History size={14} aria-hidden="true" /> 历史 {summary ? summary.history.total : "…"}</span>
              </div>
              <div className="v2-home-hero__hint">向下浏览继续观看与更多推荐</div>
            </div>
          </div>
        </section>
      )}

      {feature && (
        <div className="v2-container v2-home-body">
          <section className="v2-home-section" id="home-continue-section" aria-labelledby="home-continue-title">
            <div className="v2-home-section__head">
              <div>
                <div className="v2-eyebrow">CONTINUE · 继续观看与阅读</div>
                <h2 id="home-continue-title">接着上次的地方</h2>
                <p>视频与漫画进度按当前账号保存，这里展示最近更新的 2 个入口。</p>
              </div>
              <Link to="/library/history" state={{ v2Return: true }} id="home-continue-all-link" className="v2-text-btn">
                全部浏览记录 <ArrowRight size={14} aria-hidden="true" />
              </Link>
            </div>
            {visibleContinue.length === 0 ? (
              <div className="v2-home-inline-empty" id="home-continue-empty">
                <div>
                  <b>还没有观看或阅读记录</b>
                  <p>打开任意视频或漫画并开始播放 / 阅读后，最近的两个进度入口会出现在这里。</p>
                </div>
                <Link to="/library" className="v2-button v2-button--outline v2-button--sm" id="home-continue-empty-library">
                  去作品库看看
                </Link>
              </div>
            ) : (
              <div className="v2-home-continue-grid" id="home-continue-list">
                {visibleContinue.map((item) => (
                  <ContinueCard key={`${item.kind}:${item.workId}`} item={item} onNavigate={onNavigate} />
                ))}
              </div>
            )}
          </section>

          {rulePicks.length > 0 && (
            <section className="v2-home-section" id="home-rule-picks-section" aria-labelledby="home-rule-picks-title">
              <div className="v2-home-section__head">
                <div>
                  <div className="v2-eyebrow">PICKS · 为你推荐</div>
                  <h2 id="home-rule-picks-title">为你挑出的三部</h2>
                  <p id="home-rule-note" data-rule-id={data.rule.id}>
                    根据作品内容与体量自动挑选，每次展示三部。
                  </p>
                </div>
                <Link to="/library" id="home-rule-library-link" className="v2-text-btn">
                  进入作品库 <ArrowRight size={14} aria-hidden="true" />
                </Link>
              </div>
              <div className="v2-home-rule-grid" id="home-rule-picks-list">
                {rulePicks.map((work, index) => (
                  <RuleCard
                    key={work.workId}
                    work={work}
                    large={index === 0}
                    favorited={isFavorited(work)}
                    pending={pendingFavorite === work.workId}
                    onToggleFavorite={(workId) => { void toggleFavorite(workId); }}
                    onNavigate={onNavigate}
                  />
                ))}
              </div>
            </section>
          )}

          {posters.length > 0 && (
            <section className="v2-home-section" id="home-posters-section" aria-labelledby="home-posters-title">
              <div className="v2-home-section__head">
                <div>
                  <div className="v2-eyebrow">MORE · 更多作品</div>
                  <h2 id="home-posters-title">继续发现</h2>
                  <p>更多作品，封面缺失时以媒体类型占位。</p>
                </div>
                <Link to="/library" id="home-posters-library-link" className="v2-text-btn">
                  查看全部作品 <ArrowRight size={14} aria-hidden="true" />
                </Link>
              </div>
              <div className="v2-home-poster-grid" id="home-posters-list">
                {posters.map((work) => (
                  <PosterCard
                    key={work.workId}
                    work={work}
                    favorited={isFavorited(work)}
                    pending={pendingFavorite === work.workId}
                    onToggleFavorite={(workId) => { void toggleFavorite(workId); }}
                    onNavigate={onNavigate}
                  />
                ))}
              </div>
            </section>
          )}
        </div>
      )}
    </div>
  );
}

// Keep the public types referenced for downstream SDK consumers that import
// page-adjacent helpers from this module during tests.
export type { V2HomeResult, V2HomeWork, V2WorkSummary };
