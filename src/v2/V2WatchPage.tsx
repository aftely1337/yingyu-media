import { useEffect, useRef, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import {
  ArrowLeft,
  ArrowRight,
  Bookmark,
  Info,
  ListPlus,
  ListVideo,
  LoaderCircle,
  Play,
  Trash2,
  VideoOff,
  X,
} from "lucide-react";
import { client } from "@/client";
import { usePageTitle } from "./hooks";
import { findV2Snapshot, getLastLibrarySearch, saveV2Snapshot, scheduleScrollRestore } from "./navigationMemory";
import { V2Dialog } from "./shared";
import { videoLink } from "./VideoPanels";
import { useWatchAccount, useWatchEntryDetails } from "./useWatchStore";
import { entryKey, inQueue, type WatchEntry } from "./watchStore";

type WatchCollectionMode = "later" | "queue";

function WatchCover({ workId, itemId }: { workId: string; itemId: string }) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return (
      <span className="v2-watch-card__cover v2-watch-card__cover--fallback" aria-hidden="true">
        <VideoOff size={20} />
      </span>
    );
  }
  return (
    <span className="v2-watch-card__cover" aria-hidden="true">
      <img
        src={client.v2.videoCoverUrl(workId, itemId)}
        alt=""
        loading="lazy"
        decoding="async"
        draggable={false}
        onError={() => setFailed(true)}
      />
    </span>
  );
}

function WatchCollectionPage({ mode }: { mode: WatchCollectionMode }) {
  usePageTitle(mode === "queue" ? "播放队列" : "稍后观看");
  const location = useLocation();
  const navigate = useNavigate();
  const watch = useWatchAccount();
  const { queue, watchLater, prefs } = watch.snapshot;
  const entries = mode === "queue" ? queue : watchLater;
  const { details, reload } = useWatchEntryDetails(entries);
  const [status, setStatus] = useState("");
  const [clearOpen, setClearOpen] = useState(false);

  // Entering a watch collection from a scrolled page should start at its heading,
  // not inherit a clamped scroll offset from the previous route.
  useEffect(() => {
    window.scrollTo({ top: 0, left: 0, behavior: "auto" });
  }, [location.key, mode]);

  const restored = useRef("");
  useEffect(() => {
    if (restored.current === location.key) return;
    const saved = findV2Snapshot(location.key, location.pathname, location.search);
    if (!saved?.focusId || !document.getElementById(saved.focusId)) return;
    restored.current = location.key;
    scheduleScrollRestore(saved.scrollY, saved.focusId);
  }, [details, location]);

  const rememberEntry = (focusId: string) => saveV2Snapshot({
    key: location.key, path: location.pathname, search: location.search, scrollY: window.scrollY, focusId,
  });

  const goBack = () => {
    const state = location.state;
    if (state && typeof state === "object" && "v2Return" in state) {
      navigate(-1);
      return;
    }
    navigate(`/library${getLastLibrarySearch()}`);
  };

  const removeEntry = (entry: WatchEntry) => {
    const result = mode === "queue" ? watch.removeFromQueue(entry) : watch.removeWatchLater(entry);
    if (!result) {
      setStatus("当前账号未就绪，无法保存到本设备");
      return;
    }
    setStatus(mode === "queue" ? "已从播放队列移除" : "已移出稍后观看");
  };

  const restoreClearFocus = () => {
    // Wait for the dialog's inert/scroll-lock cleanup, then retry over a few frames
    // if the page is still inert when the first focus attempt runs.
    const focusTarget = () => {
      const trigger = document.getElementById("watch-clear-btn") as HTMLButtonElement | null;
      const target = trigger && !trigger.disabled ? trigger : document.getElementById("watch-heading");
      target?.focus({ preventScroll: true });
      return target !== null && document.activeElement === target;
    };
    let attempts = 0;
    const tryFocus = () => {
      if (focusTarget()) return;
      attempts += 1;
      if (attempts <= 4) window.requestAnimationFrame(tryFocus);
    };
    window.setTimeout(tryFocus, 0);
  };

  const requestClear = () => {
    if (!entries.length) return;
    setClearOpen(true);
  };

  const cancelClear = () => {
    setClearOpen(false);
    restoreClearFocus();
  };

  const clearAll = () => {
    if (!entries.length) {
      setClearOpen(false);
      return;
    }
    const result = mode === "queue" ? watch.clearQueue() : watch.clearWatchLater();
    setClearOpen(false);
    if (!result) {
      setStatus("当前账号未就绪，无法保存到本设备");
      restoreClearFocus();
      return;
    }
    setStatus(mode === "queue" ? "已清空播放队列" : "已清空稍后观看");
    restoreClearFocus();
  };

  const addEntryToQueue = (entry: WatchEntry) => {
    if (inQueue(watch.snapshot.queue, entry)) {
      setStatus("该条目已在播放队列中");
      return;
    }
    const result = watch.addToQueue(entry);
    if (!result) {
      setStatus("当前账号未就绪，无法保存到本设备");
      return;
    }
    setStatus("已加入播放队列");
  };

  const addAllToQueue = () => {
    if (!watchLater.length) return;
    const queuedKeys = new Set(watch.snapshot.queue.map(entryKey));
    let added = 0;
    for (const entry of watchLater) {
      const key = entryKey(entry);
      if (queuedKeys.has(key)) continue;
      const result = watch.addToQueue(entry);
      if (!result) {
        setStatus("当前账号未就绪，无法保存到本设备");
        return;
      }
      queuedKeys.add(key);
      added += 1;
    }
    setStatus(added > 0 ? `已把 ${added} 条加入播放队列` : "全部条目都已在播放队列中");
  };

  const toggleAutoNext = () => {
    const next = !prefs.autoNext;
    const result = watch.updatePrefs({ autoNext: next });
    if (!result) {
      setStatus("当前账号未就绪，无法保存到本设备");
      return;
    }
    setStatus(next ? "已开启连播：播完自动接队列下一条" : "已停止连播：播完停在当前这一条");
  };

  const firstPlayable = entries.find((entry) => details.get(entryKey(entry))?.status === "ready") ?? null;
  const anyLoading = entries.some((entry) => details.get(entryKey(entry))?.status === "loading");
  const anyUnavailable = entries.some((entry) => details.get(entryKey(entry))?.status === "unavailable");

  useEffect(() => {
    // Switching tabs or accounts clears the previous action feedback.
    setStatus("");
    setClearOpen(false);
  }, [mode, watch.userId]);

  useEffect(() => {
    if (!status) return;
    const timer = window.setTimeout(() => setStatus(""), 4800);
    return () => window.clearTimeout(timer);
  }, [status]);

  return (
    <div className="v2-watch-page" id="watch-page" data-mode={mode}>
      <div className="v2-container v2-history-head">
        <div className="v2-history-head__top">
          <button type="button" id="watch-back-btn" className="v2-button v2-button--outline" onClick={goBack}>
            <ArrowLeft size={15} aria-hidden="true" /> 返回
          </button>
          <Link to="/" className="v2-text-btn">回到全部视频</Link>
        </div>
        <div className="v2-history-head__main">
          <div>
            <div className="v2-eyebrow">{mode === "queue" ? "PLAY QUEUE · 播放队列" : "WATCH LATER · 稍后观看"}</div>
            <h1 id="watch-heading" tabIndex={-1}>{mode === "queue" ? "播放队列" : "稍后观看"}</h1>
            <p>
              {mode === "queue"
                ? "按添加顺序排队；一条播完自动接下一条，可随时移除、清空或停止连播。与收藏、历史记录互不影响。"
                : "把想看的单片先记下来，与收藏分开保存；点任意一条即可直达该视频播放。"}
            </p>
          </div>
          <div className="v2-history-head__stats" aria-live="polite">
            <span id="watch-total">{mode === "queue" ? `共 ${queue.length} 条` : `共 ${watchLater.length} 条`}</span>
            <span id="watch-account-note">{watch.ready ? "仅本设备 · 按当前账号隔离" : "账号未就绪，暂不保存"}</span>
          </div>
        </div>
        <div className="v2-history-tabs" role="tablist" aria-label="稍后观看与播放队列">
          <Link
            to="/library/watch-later"
            id="watch-tab-later"
            role="tab"
            aria-selected={mode === "later"}
            className={`v2-history-tab v2-watch-tab${mode === "later" ? " is-active" : ""}`}
          >
            <Bookmark size={13} aria-hidden="true" /> 稍后观看 <span id="watch-tab-later-count">{watchLater.length}</span>
          </Link>
          <Link
            to="/library/queue"
            id="watch-tab-queue"
            role="tab"
            aria-selected={mode === "queue"}
            className={`v2-history-tab v2-watch-tab${mode === "queue" ? " is-active" : ""}`}
          >
            <ListVideo size={13} aria-hidden="true" /> 播放队列 <span id="watch-tab-queue-count">{queue.length}</span>
          </Link>
        </div>
      </div>

      <div className="v2-container v2-history-body">
        <p className="v2-watch-local-note" id="watch-local-note">
          <Info size={13} aria-hidden="true" />
          稍后观看、播放队列与播放偏好只保存在本设备浏览器中，并按当前账号隔离；切换账号互不可见，清除浏览器数据会一并清除。
        </p>
        <div className="v2-watch-toolbar" id="watch-toolbar">
          {mode === "queue" ? (
            <>
              {firstPlayable ? (
                <Link
                  to={videoLink(firstPlayable.workId, firstPlayable.itemId)}
                  state={{ v2Return: true, v2PlayerFromList: true }}
                  id="watch-play-first"
                  onClick={(event) => rememberEntry(event.currentTarget.id)}
                  className="v2-button v2-button--primary v2-button--sm"
                >
                  <Play size={14} aria-hidden="true" /> 从队列播放
                </Link>
              ) : (
                <span className="v2-watch-toolbar__hint">
                  {entries.length === 0 ? "队列为空" : anyLoading ? "正在读取队列…" : "队列中没有可播放的条目"}
                </span>
              )}
              <button
                type="button"
                id="watch-autonext-toggle"
                className={`v2-button v2-button--outline v2-button--sm${prefs.autoNext ? " is-on" : ""}`}
                aria-pressed={prefs.autoNext}
                onClick={toggleAutoNext}
              >
                {prefs.autoNext ? "连播：开" : "连播：关（已停止连播）"}
              </button>
              <button
                type="button"
                id="watch-clear-btn"
                className="v2-button v2-button--outline v2-button--sm v2-watch-clear"
                disabled={!queue.length}
                onClick={requestClear}
              >
                <Trash2 size={13} aria-hidden="true" /> 清空队列
              </button>
            </>
          ) : (
            <>
              <button
                type="button"
                id="watch-add-queue-all"
                className="v2-button v2-button--outline v2-button--sm"
                disabled={!watchLater.length}
                onClick={addAllToQueue}
              >
                <ListPlus size={13} aria-hidden="true" /> 全部加入队列
              </button>
              <button
                type="button"
                id="watch-clear-btn"
                className="v2-button v2-button--outline v2-button--sm v2-watch-clear"
                disabled={!watchLater.length}
                onClick={requestClear}
              >
                <Trash2 size={13} aria-hidden="true" /> 清空稍后观看
              </button>
            </>
          )}
          {anyUnavailable && (
            <button type="button" id="watch-retry-resolve" className="v2-text-btn" onClick={reload}>
              重新读取可用性
            </button>
          )}
        </div>

        {entries.length === 0 ? (
          <div className="v2-reading-empty" id="watch-empty">
            {mode === "queue" ? <ListVideo size={28} aria-hidden="true" /> : <Bookmark size={28} aria-hidden="true" />}
            <h2>{mode === "queue" ? "播放队列还是空的" : "还没有稍后观看的条目"}</h2>
            <p>
              {mode === "queue"
                ? "在首页视频卡片点「更多」→「加入播放队列」，或在稍后观看页添加；播放时一条播完会自动接下一条。"
                : "在首页视频卡片点「更多」→「稍后观看」，或在播放页、作品详情页加入；之后可在本页直达该单片播放。"}
            </p>
            <Link to="/" className="v2-button v2-button--primary">去首页挑视频</Link>
          </div>
        ) : (
          <div className="v2-watch-list" id="watch-list">
            {entries.map((entry, index) => {
              const key = entryKey(entry);
              const detail = details.get(key);
              const ready = detail?.status === "ready";
              const loading = detail?.status === "loading";
              const title = ready ? (detail.workTitle ?? "未命名视频") : loading ? "正在读取视频信息…" : "暂不可用";
              const readyMeta = ready
                ? `${detail.fileName ?? ""}${(detail.episodeCount ?? 0) > 1 ? ` · 第 ${detail.episodeIndex} / ${detail.episodeCount} 集` : ""}`
                : loading
                  ? "按当前账号读取这条视频的信息"
                  : "可能已隐藏、删除或当前账号无权访问；连播时会自动跳过";
              const stateLabel = detail?.status ?? "loading";
              const body = (
                <>
                  <span className="v2-watch-card__kind">
                    {mode === "queue"
                      ? <><ListVideo size={12} aria-hidden="true" /> 队列第 {index + 1} 条</>
                      : <><Bookmark size={12} aria-hidden="true" /> 稍后观看</>}
                  </span>
                  <b className="v2-watch-card__title" title={ready ? `${title} · ${detail.fileName ?? ""}` : title}>{title}</b>
                  <span className="v2-watch-card__meta">{readyMeta}</span>
                  {ready ? (
                    <span className="v2-watch-card__go">播放这一条 <ArrowRight size={13} aria-hidden="true" /></span>
                  ) : (
                    <span className="v2-watch-card__go v2-watch-card__go--muted">
                      {loading ? <><LoaderCircle size={12} className="v2-spin" aria-hidden="true" /> 读取中</> : "无法播放"}
                    </span>
                  )}
                </>
              );
              return (
                <article
                  key={key}
                  id={`watch-entry-${entry.itemId}`}
                  className={`v2-watch-card${ready ? "" : " is-pending"}`}
                  data-work-id={entry.workId}
                  data-item-id={entry.itemId}
                  data-state={stateLabel}
                >
                  {ready ? (
                    <Link
                      to={videoLink(entry.workId, entry.itemId)}
                      state={{ v2Return: true, v2PlayerFromList: true }}
                      id={`watch-play-${entry.itemId}`}
                      onClick={(event) => rememberEntry(event.currentTarget.id)}
                      className="v2-watch-card__main"
                      aria-label={`播放：${title} · ${detail.fileName ?? ""}`}
                    >
                      <WatchCover workId={entry.workId} itemId={entry.itemId} />
                      <span className="v2-watch-card__body">{body}</span>
                    </Link>
                  ) : (
                    <div className="v2-watch-card__main" aria-busy={loading || undefined}>
                      <span className="v2-watch-card__cover v2-watch-card__cover--placeholder" aria-hidden="true">
                        {loading ? <LoaderCircle size={18} className="v2-spin" /> : <VideoOff size={18} />}
                      </span>
                      <span className="v2-watch-card__body">{body}</span>
                    </div>
                  )}
                  <div className="v2-watch-card__actions">
                    {mode === "later" && (
                      <button
                        type="button"
                        id={`watch-add-queue-${entry.itemId}`}
                        className={`v2-button v2-button--outline v2-button--sm${inQueue(queue, entry) ? " is-on" : ""}`}
                        aria-pressed={inQueue(queue, entry)}
                        onClick={() => addEntryToQueue(entry)}
                      >
                        <ListPlus size={13} aria-hidden="true" /> {inQueue(queue, entry) ? "已在队列" : "加入队列"}
                      </button>
                    )}
                    <button
                      type="button"
                      id={`watch-remove-${entry.itemId}`}
                      className="v2-button v2-button--outline v2-button--sm v2-watch-card__remove"
                      onClick={() => removeEntry(entry)}
                    >
                      <X size={13} aria-hidden="true" /> {mode === "queue" ? "移出队列" : "移出稍后观看"}
                    </button>
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </div>

      {status && (
        <div className="v2-fixed-toast" id="watch-status" role="status" aria-live="polite" aria-atomic="true">
          <span>{status}</span>
        </div>
      )}

      <V2Dialog
        open={clearOpen}
        onClose={cancelClear}
        className="v2-confirm-dialog"
        labelledBy="watch-clear-title"
      >
        <div className="v2-confirm-dialog__inner" id="watch-clear-dialog">
          <div className="v2-eyebrow">CLEAR COLLECTION</div>
          <h2 id="watch-clear-title">{mode === "queue" ? "清空播放队列？" : "清空稍后观看？"}</h2>
          <p id="watch-clear-desc">
            {mode === "queue"
              ? "将移除当前账号在此设备上的全部播放队列条目；稍后观看、收藏、历史记录和逐集播放进度不会被删除。"
              : "将移除当前账号在此设备上的全部稍后观看条目；播放队列、收藏、历史记录和逐集播放进度不会被删除。"}
          </p>
          <div className="v2-confirm-dialog__summary" id="watch-clear-summary">
            将清空 {mode === "queue" ? queue.length : watchLater.length} 条{mode === "queue" ? "播放队列" : "稍后观看"}条目 · 仅影响本设备当前账号
          </div>
          <div className="v2-confirm-dialog__actions">
            <button
              type="button"
              id="watch-clear-cancel"
              className="v2-button v2-button--outline"
              onClick={cancelClear}
              data-autofocus
            >
              取消
            </button>
            <button
              type="button"
              id="watch-clear-confirm"
              className="v2-button v2-button--danger"
              onClick={clearAll}
            >
              <Trash2 size={14} aria-hidden="true" /> {mode === "queue" ? "确认清空队列" : "确认清空稍后观看"}
            </button>
          </div>
        </div>
      </V2Dialog>
    </div>
  );
}

export function V2WatchLaterPage() {
  return <WatchCollectionPage mode="later" />;
}

export function V2QueuePage() {
  return <WatchCollectionPage mode="queue" />;
}
