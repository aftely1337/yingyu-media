import { useState } from "react";
import { Link } from "react-router";
import { ArrowRight, BookOpen, CheckCircle2, History, ImageOff } from "lucide-react";
import type { V2ComicProgressItem } from "@91/client";
import { client } from "@/client";
import { errorMessage } from "./hooks";
import { formatReadingTime, readerLink } from "./comicReaderModel";

function ReadingCover({ workId }: { workId: string }) {
  const [failed, setFailed] = useState(false);
  return (
    <span className="v2-reading-card__cover" aria-hidden="true">
      {failed ? (
        <span className="v2-reading-card__cover-fallback">
          <BookOpen size={22} />
        </span>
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

function ReadingCard({
  item,
  idPrefix,
  finishedIdPrefix,
}: {
  item: V2ComicProgressItem;
  idPrefix: string;
  finishedIdPrefix?: string;
}) {
  const fromStart = item.finished;
  return (
    <Link
      to={readerLink(item.workId, fromStart ? { fromStart: true } : {})}
      state={{ v2Return: true, v2ReaderFromList: true }}
      id={`${idPrefix}-${item.workId}`}
      className={`v2-reading-card${item.finished ? " is-finished" : ""}`}
      data-work-id={item.workId}
      data-finished={item.finished ? "true" : "false"}
      aria-label={`${item.finished ? "重新阅读" : "继续阅读"}：${item.workTitle}，${item.chapterTitle}，第 ${item.globalIndex + 1} / ${item.totalPages} 页，已读 ${item.percent}%`}
    >
      <ReadingCover workId={item.workId} />
      <span className="v2-reading-card__body">
        <span className="v2-reading-card__top">
          <b className="v2-reading-card__title">{item.workTitle}</b>
          {item.finished && (
            <span className="v2-reading-card__done" id={finishedIdPrefix ? `${finishedIdPrefix}-${item.workId}` : undefined}>
              <CheckCircle2 size={12} aria-hidden="true" /> 已读完
            </span>
          )}
        </span>
        <span className="v2-reading-card__chapter">{item.chapterTitle}</span>
        <span className="v2-reading-card__meta">
          第 {item.globalIndex + 1} / {item.totalPages} 页
          {item.chapterCount > 1 ? ` · 第 ${item.chapterIndex + 1} / ${item.chapterCount} 章` : " · 全一卷"}
        </span>
        <span className="v2-reading-card__bar" aria-hidden="true">
          <span style={{ width: `${item.percent}%` }} />
        </span>
        <span className="v2-reading-card__foot">
          <em>{item.percent}% · {formatReadingTime(item.updatedAt)}</em>
          <span className="v2-reading-card__go">
            {item.finished ? "重新阅读" : "继续阅读"} <ArrowRight size={13} aria-hidden="true" />
          </span>
        </span>
      </span>
    </Link>
  );
}

export function ContinueReadingStrip({
  items,
  loading,
  error,
  onRetry,
}: {
  items: V2ComicProgressItem[];
  loading: boolean;
  error: unknown;
  onRetry?: () => void;
}) {
  return (
    <section className="v2-continue-strip" id="continue-reading-section" aria-labelledby="continue-reading-title">
      <div className="v2-continue-strip__head">
        <div>
          <div className="v2-eyebrow">CONTINUE · 继续阅读</div>
          <h2 id="continue-reading-title">接着上次的进度</h2>
        </div>
        <Link to="/library/history" id="library-history-link" state={{ v2Return: true }} className="v2-text-btn">
          <History size={14} aria-hidden="true" /> 全部阅读记录 <ArrowRight size={13} aria-hidden="true" />
        </Link>
      </div>
      {error && items.length === 0 ? (
        <div className="v2-continue-strip__state" id="continue-reading-error" role="alert">
          <span>阅读记录读取失败：{errorMessage(error)}</span>
          {onRetry && <button type="button" className="v2-text-btn" onClick={onRetry}>重试</button>}
        </div>
      ) : loading && items.length === 0 ? (
        <div className="v2-continue-strip__state" id="continue-reading-loading" role="status">正在读取阅读记录…</div>
      ) : items.length === 0 ? (
        <div className="v2-continue-strip__state" id="continue-reading-empty">
          <BookOpen size={16} aria-hidden="true" />
          <span>还没有阅读记录。打开任意漫画的连续阅读器后，会在这里和「阅读记录」中出现。</span>
        </div>
      ) : (
        <div className="v2-reading-cards v2-reading-cards--strip" id="continue-reading-list">
          {items.map((item) => (
            <ReadingCard key={item.workId} item={item} idPrefix="continue-card" finishedIdPrefix="continue-finished" />
          ))}
        </div>
      )}
    </section>
  );
}

export function HistoryCard({ item }: { item: V2ComicProgressItem }) {
  return <ReadingCard item={item} idPrefix="history-card" finishedIdPrefix="history-finished" />;
}

export function ReadingHistoryEmpty() {
  return (
    <div className="v2-reading-empty" id="history-empty">
      <ImageOff size={28} aria-hidden="true" />
      <h2>还没有阅读记录</h2>
      <p>打开漫画作品并进入连续阅读器后，服务端会按当前账号保存所在章节与页码。</p>
      <Link to="/library" className="v2-button v2-button--primary">去作品库看看</Link>
    </div>
  );
}
