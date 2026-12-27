import { useState } from "react";
import { Link } from "react-router";
import { ArrowRight, CheckCircle2, History, LoaderCircle, Play, RotateCcw, Video, VideoOff } from "lucide-react";
import type { V2VideoProgressItem, V2VideoWork } from "@91/client";
import { client } from "@/client";
import { errorMessage } from "./hooks";
import { formatReadingTime } from "./comicReaderModel";
import {
  episodeDisplayTitle,
  formatPlaybackTime,
  pickInitialEpisode,
  progressPercent,
} from "./videoPlayerModel";
import { canHoverPreview, HoverPreviewVideo, useHoverPreview, usePreviewPolicy } from "./quickPreview";

export function videoLink(workId: string, itemId?: string): string {
  const base = `/library/works/${encodeURIComponent(workId)}`;
  return itemId ? `${base}?play=1&item=${encodeURIComponent(itemId)}` : `${base}?play=1`;
}

export function VideoOverviewCard({
  video,
  loading,
  error,
  onRetry,
  onPlay,
}: {
  video: V2VideoWork | null;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  onPlay: (itemId: string | undefined, trigger: HTMLButtonElement) => void;
}) {
  const episodes = video?.episodes ?? [];
  const resume = pickInitialEpisode(episodes, "");
  const resumeIndex = resume ? episodes.findIndex((episode) => episode.itemId === resume.itemId) : -1;
  const resumeLabel = resume?.progress.saved
    ? resume.progress.finished
      ? `重新播放 · 第 ${resumeIndex + 1} 集`
      : `继续播放 · 第 ${resumeIndex + 1} 集 ${formatPlaybackTime(resume.progress.positionMs / 1000)}`
    : resume
      ? `开始播放 · 第 ${resumeIndex + 1} 集`
      : "暂无可播放视频";

  return (
    <section className="v2-video-overview" id="work-video-overview" aria-labelledby="work-video-overview-title">
      <div className="v2-video-overview__head">
        <div>
          <div className="v2-eyebrow">VIDEO · 视频播放</div>
          <h3 id="work-video-overview-title">逐集播放与续播</h3>
          <p>
            {video
              ? `共 ${video.total} 集 · 按当前账号保存每一集的播放位置，切换集数不会互相覆盖。`
              : loading ? "正在读取视频选集…" : "视频选集暂不可用"}
          </p>
        </div>
        <span className="v2-badge"><Video size={12} aria-hidden="true" /> 视频 {video?.total ?? 0}</span>
      </div>

      {error ? (
        <div className="v2-video-overview__foot" id="work-video-overview-error" role="alert">
          <span>视频选集读取失败：{errorMessage(error)}</span>
          <button type="button" className="v2-text-btn" onClick={onRetry}>重试</button>
        </div>
      ) : loading && !video ? (
        <div className="v2-video-overview__foot" id="work-video-overview-loading" role="status">
          <span><LoaderCircle size={13} className="v2-spin" aria-hidden="true" /> 正在读取视频选集…</span>
        </div>
      ) : episodes.length === 0 ? (
        <div className="v2-video-overview__foot" id="work-video-overview-empty">
          <span>该作品暂无可播放的视频条目。</span>
        </div>
      ) : (
        <>
          <div className="v2-video-overview__list" id="work-video-overview-list">
            {episodes.map((episode, index) => {
              const progress = episode.progress;
              const percent = progress.saved ? progress.percent : 0;
              const isCurrent = resume?.itemId === episode.itemId;
              return (
                <button
                  key={episode.itemId}
                  type="button"
                  id={`video-overview-ep-${episode.itemId}`}
                  className={`v2-video-overview__ep${isCurrent ? " is-current" : ""}`}
                  data-item-id={episode.itemId}
                  onClick={(event) => onPlay(episode.itemId, event.currentTarget)}
                >
                  <span className="v2-player__ep-no">{String(index + 1).padStart(2, "0")}</span>
                  <span className="v2-video-overview__ep-copy">
                    <b>{episode.fileName}</b>
                    <em>
                      {progress.saved
                        ? progress.finished
                          ? "已看完 · 点击重新播放"
                          : `看到 ${formatPlaybackTime(progress.positionMs / 1000)} · ${progress.percent}%`
                        : "未观看 · 点击播放"}
                    </em>
                    <span className="v2-player__ep-bar" aria-hidden="true">
                      <span style={{ width: `${percent}%` }} />
                    </span>
                  </span>
                  <Play size={14} aria-hidden="true" />
                </button>
              );
            })}
          </div>
          <div className="v2-video-overview__foot">
            <span id="work-video-overview-progress">
              {resume?.progress.saved
                ? `最近进度：${episodeDisplayTitle(resume.fileName, resumeIndex)} · ${resume.progress.percent}%${resume.progress.finished ? " · 已看完" : ""}`
                : "还没有播放记录，点击开始第一集。"}
            </span>
            <button
              type="button"
              id="video-overview-play-btn"
              className="v2-button v2-button--primary v2-button--sm"
              onClick={(event) => onPlay(resume?.itemId, event.currentTarget)}
            >
              {resume?.progress.saved && resume.progress.finished ? <RotateCcw size={14} aria-hidden="true" /> : <Play size={14} aria-hidden="true" />}
              {resumeLabel}
            </button>
          </div>
        </>
      )}
    </section>
  );
}

function VideoCover({
  workId,
  itemId,
  previewing,
}: {
  workId: string;
  itemId: string;
  previewing: boolean;
}) {
  const [failed, setFailed] = useState(false);
  return (
    <span className="v2-video-history-card__cover" aria-hidden="true">
      {failed ? (
        <Video size={24} />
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
      {previewing && (
        <HoverPreviewVideo
          workId={workId}
          itemId={itemId}
          className="v2-quick-preview v2-video-history-card__preview"
        />
      )}
    </span>
  );
}

function videoHistoryLabel(item: V2VideoProgressItem): string {
  if (item.finished) return "重新播放";
  if (item.positionMs > 0) return "继续播放";
  return "播放";
}

export function VideoHistoryCard({ item }: { item: V2VideoProgressItem }) {
  const action = videoHistoryLabel(item);
  const percent = item.percent || progressPercent(item.positionMs, item.durationMs);
  const previewEnabled = usePreviewPolicy(canHoverPreview());
  const { previewing, onMouseEnter, onMouseLeave } = useHoverPreview(previewEnabled);
  return (
    <Link
      to={videoLink(item.workId, item.itemId)}
      state={{ v2Return: true, v2PlayerFromList: true }}
      id={`video-history-card-${item.itemId}`}
      className="v2-video-history-card"
      data-work-id={item.workId}
      data-item-id={item.itemId}
      data-finished={item.finished ? "true" : "false"}
      data-previewing={previewing ? "true" : undefined}
      aria-label={`${action}：${item.workTitle}，第 ${item.episodeIndex} / ${item.episodeCount} 集 ${item.fileName}，已看 ${percent}%`}
      onMouseEnter={onMouseEnter}
      onMouseLeave={onMouseLeave}
    >
      <VideoCover workId={item.workId} itemId={item.itemId} previewing={previewing} />
      <span className="v2-video-history-card__body">
        <span className="v2-video-history-card__title">
          <b>{item.workTitle}</b>
          {item.finished && (
            <span className="v2-video-history-card__done" id={`video-history-finished-${item.itemId}`}>
              <CheckCircle2 size={11} aria-hidden="true" /> 已看完
            </span>
          )}
        </span>
        <span className="v2-video-history-card__ep">
          第 {item.episodeIndex} / {item.episodeCount} 集 · {item.fileName}
        </span>
        <span className="v2-video-history-card__meta">
          {formatPlaybackTime(item.positionMs / 1000)} / {formatPlaybackTime(item.durationMs / 1000)} · 已看 {percent}%
        </span>
        <span className="v2-video-history-card__bar" aria-hidden="true">
          <span style={{ width: `${percent}%` }} />
        </span>
        <span className="v2-video-history-card__foot">
          <em>{formatReadingTime(item.updatedAt)}</em>
          <span className="v2-video-history-card__go">
            {action} <ArrowRight size={12} aria-hidden="true" />
          </span>
        </span>
      </span>
    </Link>
  );
}

export function VideoHistoryEmpty() {
  return (
    <div className="v2-video-history-empty" id="video-history-empty">
      <VideoOff size={20} aria-hidden="true" />
      <span>还没有视频播放记录。打开视频作品并播放后，会按当前账号记录每一集的播放位置。</span>
    </div>
  );
}

export function ContinueWatchingStrip({
  items,
  loading,
  error,
  onRetry,
}: {
  items: V2VideoProgressItem[];
  loading: boolean;
  error: unknown;
  onRetry?: () => void;
}) {
  if (!loading && !error && items.length === 0) return null;
  return (
    <section className="v2-continue-watch" id="continue-watching-section" aria-labelledby="continue-watching-title">
      <div className="v2-continue-watch__head">
        <h3 id="continue-watching-title"><Video size={14} aria-hidden="true" /> 继续观看</h3>
        <Link to="/library/history" id="library-watching-history-link" state={{ v2Return: true }} className="v2-text-btn">
          <History size={13} aria-hidden="true" /> 视频播放记录 <ArrowRight size={12} aria-hidden="true" />
        </Link>
      </div>
      {error && items.length === 0 ? (
        <div className="v2-continue-strip__state" id="continue-watching-error" role="alert">
          <span>视频播放记录读取失败：{errorMessage(error)}</span>
          {onRetry && <button type="button" className="v2-text-btn" onClick={onRetry}>重试</button>}
        </div>
      ) : loading && items.length === 0 ? (
        <div className="v2-continue-strip__state" id="continue-watching-loading" role="status">正在读取视频播放记录…</div>
      ) : (
        <div className="v2-continue-watch__cards" id="continue-watching-list">
          {items.map((item) => {
            const percent = item.percent || progressPercent(item.positionMs, item.durationMs);
            const action = videoHistoryLabel(item);
            return (
              <Link
                key={item.itemId}
                to={videoLink(item.workId, item.itemId)}
                state={{ v2Return: true, v2PlayerFromList: true }}
                id={`video-continue-card-${item.itemId}`}
                className="v2-continue-watch__card"
                data-item-id={item.itemId}
              >
                <Play size={15} aria-hidden="true" />
                <span className="v2-continue-watch__copy">
                  <b>{item.workTitle} · 第 {item.episodeIndex} 集</b>
                  <em>
                    {action} · {formatPlaybackTime(item.positionMs / 1000)} / {formatPlaybackTime(item.durationMs / 1000)} · {percent}%
                  </em>
                </span>
                <ArrowRight size={13} aria-hidden="true" />
              </Link>
            );
          })}
        </div>
      )}
    </section>
  );
}
