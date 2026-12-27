import { useEffect, useState } from "react";
import { Link } from "react-router";
import { ThumbsDown, ThumbsUp, Video } from "lucide-react";
import type { V2VideoReaction, V2VideoReactionState, V2VideoRecommendation } from "@91/client";
import { client } from "@/client";
import { useOptionalAuth } from "@/admin/AuthContext";
import { errorMessage } from "./hooks";
import { videoLink } from "./VideoPanels";
import { notifyUserDataChanged } from "./userData";
import { canHoverPreview, HoverPreviewVideo, useHoverPreview, usePreviewPolicy } from "./quickPreview";
import { useRecommendFeedback } from "./recommendFeedback";
import { RecommendFeedbackBar } from "./RecommendFeedbackBar";

// VideoReactionBar shows the shared like/dislike counts for one visible video
// item. The counts and caller reaction come from the same v2_video_reactions
// store used by the shorts like endpoint, so both surfaces stay consistent.
export function VideoReactionBar({
  workId,
  itemId,
}: {
  workId: string;
  itemId: string;
}) {
  const key = `${workId}:${itemId}`;
  const [state, setState] = useState<(V2VideoReactionState & { key: string }) | null>(null);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState<V2VideoReaction | "">("");
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!workId || !itemId) return;
    let cancelled = false;
    setLoading(true);
    setError(null);
    setState(null);
    client.v2.videoReaction(workId, itemId)
      .then((result) => {
        if (cancelled) return;
        setState({ ...result, key });
      })
      .catch((err) => {
        if (cancelled) return;
        setError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => { cancelled = true; };
  }, [workId, itemId, key]);

  const current = state && state.key === key ? state : null;

  const toggle = async (next: "like" | "dislike") => {
    if (busy || !workId || !itemId) return;
    const target: V2VideoReaction = current?.reaction === next ? "" : next;
    setBusy(next);
    setError(null);
    try {
      const saved = await client.v2.setVideoReaction(workId, itemId, target);
      setState({ ...saved, key });
      notifyUserDataChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy("");
    }
  };

  return (
    <div className="v2-work-reactions" id="work-video-reactions" aria-busy={loading}>
      <button
        type="button"
        id="video-reaction-like-btn"
        className={`v2-button v2-button--outline v2-work-reaction-btn${current?.reaction === "like" ? " is-active" : ""}`}
        aria-pressed={current?.reaction === "like"}
        aria-label={current?.reaction === "like" ? "取消赞" : "赞"}
        disabled={Boolean(busy) || loading}
        onClick={() => { void toggle("like"); }}
      >
        <ThumbsUp size={15} fill={current?.reaction === "like" ? "currentColor" : "none"} aria-hidden="true" />
        <span>赞</span>
        <span className="v2-work-reaction-count" id="video-reaction-like-count">{current?.likes ?? 0}</span>
      </button>
      <button
        type="button"
        id="video-reaction-dislike-btn"
        className={`v2-button v2-button--outline v2-work-reaction-btn${current?.reaction === "dislike" ? " is-active" : ""}`}
        aria-pressed={current?.reaction === "dislike"}
        aria-label={current?.reaction === "dislike" ? "取消踩" : "踩"}
        disabled={Boolean(busy) || loading}
        onClick={() => { void toggle("dislike"); }}
      >
        <ThumbsDown size={15} fill={current?.reaction === "dislike" ? "currentColor" : "none"} aria-hidden="true" />
        <span>踩</span>
        <span className="v2-work-reaction-count" id="video-reaction-dislike-count">{current?.dislikes ?? 0}</span>
      </button>
      {error && <span className="v2-inline-error" id="work-video-reaction-error" role="alert">{error}</span>}
    </div>
  );
}

function RelatedVideoCard({
  item,
  previewEnabled,
  feedback,
}: {
  item: V2VideoRecommendation;
  previewEnabled: boolean;
  feedback: ReturnType<typeof useRecommendFeedback>;
}) {
  const { previewing, onMouseEnter, onMouseLeave } = useHoverPreview(previewEnabled);
  return (
    <div className="v2-related-card-wrap">
      <Link
        to={videoLink(item.workId, item.itemId)}
        state={{ v2Return: true }}
        id={`related-video-${item.itemId}`}
        className="v2-related-card"
        onMouseEnter={onMouseEnter}
        onMouseLeave={onMouseLeave}
        data-previewing={previewing ? "true" : undefined}
      >
        <span className="v2-related-card__cover">
          <img
            src={client.v2.videoCoverUrl(item.workId, item.itemId)}
            alt=""
            loading="lazy"
            decoding="async"
            onError={(event) => { event.currentTarget.style.visibility = "hidden"; }}
          />
          {previewing && (
            <HoverPreviewVideo
              workId={item.workId}
              itemId={item.itemId}
              className="v2-quick-preview v2-related-card__preview"
            />
          )}
          <Video size={22} aria-hidden="true" />
        </span>
        <span className="v2-related-card__copy">
          <b>{item.workTitle}</b>
          <span>{item.fileName}</span>
          <em>
            {item.reason}
            {item.episodeCount > 1 ? ` · 第 ${item.episodeIndex} / ${item.episodeCount} 集` : ""}
          </em>
        </span>
      </Link>
      {feedback.enabled && (
        <button
          type="button"
          className="v2-related-card__dismiss"
          data-feedback-dismiss="true"
          data-work-id={item.workId}
          aria-label={`不感兴趣：${item.workTitle}（仅此浏览器）`}
          title="不感兴趣（仅此浏览器）"
          onClick={() => feedback.hide(item.workId)}
        >
          不感兴趣
        </button>
      )}
    </div>
  );
}

// VideoRecommendationsRail lists related visible videos for a work using the
// same strict visibility as the flat grid. It renders nothing when there are
// no related items or the request fails.
export function VideoRecommendationsRail({ workId }: { workId: string }) {
  const [items, setItems] = useState<V2VideoRecommendation[]>([]);
  const [loading, setLoading] = useState(false);
  const userId = useOptionalAuth()?.userId ?? null;
  const feedback = useRecommendFeedback(userId);
  const previewEnabled = usePreviewPolicy(canHoverPreview());

  useEffect(() => {
    if (!workId) return;
    let cancelled = false;
    setLoading(true);
    setItems([]);
    client.v2.videoRecommendations(workId, 12)
      .then((result) => {
        if (!cancelled) setItems(result.items ?? []);
      })
      .catch(() => {
        if (!cancelled) setItems([]);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => { cancelled = true; };
  }, [workId]);

  if (!loading && items.length === 0) return null;
  const visibleItems = feedback.enabled
    ? items.filter((item) => !feedback.hiddenIds.has(item.workId))
    : items;
  const hiddenCount = items.length - visibleItems.length;

  return (
    <section className="v2-detail-section v2-related-videos" id="work-related-videos" aria-labelledby="work-related-videos-title">
      <div className="v2-related-videos__head">
        <div>
          <div className="v2-eyebrow">RELATED · 相关推荐</div>
          <h2 id="work-related-videos-title">相关推荐</h2>
        </div>
        <span className="v2-meta-muted">按系列、合集、作者与分类关联</span>
      </div>
      <RecommendFeedbackBar feedback={feedback} idPrefix="related-videos" compact />
      {items.length === 0 ? (
        <div className="v2-related-videos__loading" role="status">正在读取相关推荐…</div>
      ) : visibleItems.length === 0 ? (
        <div className="v2-related-videos__collapsed" id="work-related-videos-collapsed" role="status">
          相关推荐已隐藏 {hiddenCount} 条
        </div>
      ) : (
        <div className="v2-related-videos__grid" id="work-related-videos-list">
          {visibleItems.map((item) => (
            <RelatedVideoCard
              key={item.itemId}
              item={item}
              previewEnabled={previewEnabled}
              feedback={feedback}
            />
          ))}
        </div>
      )}
    </section>
  );
}
