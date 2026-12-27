import { useState } from "react";
import { Link } from "react-router";
import { ArrowRight, Eye, Image as ImageIcon, ImageOff } from "lucide-react";
import type { V2HistoryItem } from "@91/client";
import { client } from "@/client";
import { categoryLabel, workLink } from "./format";
import { formatReadingTime } from "./comicReaderModel";

function HistoryCover({ workId }: { workId: string }) {
  const [failed, setFailed] = useState(false);
  return (
    <span className="v2-reading-card__cover" aria-hidden="true">
      {failed ? (
        <span className="v2-reading-card__cover-fallback">
          <Eye size={22} />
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

function ImageHistoryThumb({ workId, itemId }: { workId: string; itemId: string }) {
  const [failed, setFailed] = useState(false);
  return (
    <span className="v2-reading-card__cover" aria-hidden="true">
      {failed ? (
        <span className="v2-reading-card__cover-fallback">
          <ImageOff size={22} />
        </span>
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

export function ViewHistoryCard({ item }: { item: V2HistoryItem }) {
  return (
    <Link
      to={workLink(item.workId)}
      state={{ v2Return: true }}
      id={`history-view-card-${item.workId}`}
      className="v2-reading-card v2-history-view-card"
      data-work-id={item.workId}
      data-history-kind="view"
      aria-label={`查看作品：${item.workTitle}`}
    >
      <HistoryCover workId={item.workId} />
      <span className="v2-reading-card__body">
        <span className="v2-reading-card__top">
          <b className="v2-reading-card__title">{item.workTitle}</b>
          <span className="v2-history-kind-badge">
            <Eye size={12} aria-hidden="true" /> 浏览作品
          </span>
        </span>
        <span className="v2-reading-card__chapter">{categoryLabel(item.workCategory)}</span>
        <span className="v2-reading-card__meta">查看了作品详情</span>
        <span className="v2-reading-card__foot">
          <em>{formatReadingTime(item.activityAt)}</em>
          <span className="v2-reading-card__go">
            查看作品 <ArrowRight size={13} aria-hidden="true" />
          </span>
        </span>
      </span>
    </Link>
  );
}

export function ImageHistoryCard({ item }: { item: V2HistoryItem }) {
  const itemId = item.itemId ?? "";
  if (!itemId) return <ViewHistoryCard item={item} />;
  return (
    <Link
      to={`${workLink(item.workId)}?tab=image&image=${encodeURIComponent(itemId)}`}
      state={{ v2Return: true }}
      id={`history-image-card-${itemId}`}
      className="v2-reading-card v2-history-view-card"
      data-work-id={item.workId}
      data-item-id={itemId}
      data-history-kind="image"
      aria-label={`浏览图片：${item.workTitle}，${item.fileName ?? ""}`}
    >
      <ImageHistoryThumb workId={item.workId} itemId={itemId} />
      <span className="v2-reading-card__body">
        <span className="v2-reading-card__top">
          <b className="v2-reading-card__title">{item.workTitle}</b>
          <span className="v2-history-kind-badge">
            <ImageIcon size={12} aria-hidden="true" /> 浏览图片
          </span>
        </span>
        <span className="v2-reading-card__chapter">{item.fileName ?? "图片"}</span>
        <span className="v2-reading-card__meta">{categoryLabel(item.workCategory)} · 在图片查看器中浏览</span>
        <span className="v2-reading-card__foot">
          <em>{formatReadingTime(item.activityAt)}</em>
          <span className="v2-reading-card__go">
            查看图片 <ArrowRight size={13} aria-hidden="true" />
          </span>
        </span>
      </span>
    </Link>
  );
}
