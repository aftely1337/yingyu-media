import { useEffect, useState, type MouseEvent } from "react";
import { Link, useInRouterContext, useLocation } from "react-router";
import { client } from "@/client";
import type { V2RelatedMedia } from "@91/client";
import { useOptionalAuth } from "@/admin/AuthContext";
import { workLink } from "./format";
import { useRecommendFeedback } from "./recommendFeedback";
import { RecommendFeedbackBar } from "./RecommendFeedbackBar";

const labels = { image: "图集", comic: "漫画", video: "视频" };
const positions = new Map<string, { target: string; offset: number; left: number }>();

type RelatedMediaProps = { workId: string; player?: boolean; beforeLeave?: () => void; emptyText?: string };

function RelatedMediaInner({ workId, player = false, beforeLeave, emptyText, locationKey, routed }: RelatedMediaProps & {
  locationKey: string;
  routed: boolean;
}) {
  const [entries, setEntries] = useState<V2RelatedMedia[]>([]);
  const [loaded, setLoaded] = useState(false);
  const userId = useOptionalAuth()?.userId ?? null;
  const feedback = useRecommendFeedback(userId);
  const key = `${locationKey}:${workId}:${player}`;
  useEffect(() => {
    let live = true;
    setEntries([]);
    setLoaded(false);
    void client.v2.relatedMedia(workId).then(
      data => { if (live) { setEntries(data); setLoaded(true); } },
      () => { if (live) setLoaded(true); },
    );
    return () => { live = false; };
  }, [workId]);
  useEffect(() => {
    const saved = positions.get(key);
    if (!saved || !entries.length) return;
    const frame = requestAnimationFrame(() => {
      const link = document.getElementById(saved.target);
      if (!link) return;
      link.focus({ preventScroll: true });
      const scroller = link.closest<HTMLElement>(".v2-cross-media");
      if (scroller) scroller.scrollLeft = saved.left;
      const delta = link.getBoundingClientRect().top - saved.offset;
      if (player) document.getElementById("player-scroll")?.scrollBy(0, delta);
      else window.scrollBy(0, delta);
      positions.delete(key);
    });
    return () => cancelAnimationFrame(frame);
  }, [entries, key, player]);
  if (!entries.length) {
    if (!emptyText || !loaded) return null;
    return <p className="v2-player__related-empty" role="status">{emptyText}</p>;
  }
  const visibleEntries = feedback.enabled
    ? entries.filter(item => !feedback.hiddenIds.has(item.workId))
    : entries;
  const hiddenCount = entries.length - visibleEntries.length;
  return <div className="v2-cross-media-wrap">
    <RecommendFeedbackBar feedback={feedback} idPrefix={player ? "player-related" : "detail-related"} compact />
    <nav className={`v2-cross-media${visibleEntries.length === 0 ? " is-collapsed" : ""}`} aria-label="关联内容">
      <strong>继续探索</strong>
      {visibleEntries.map(item => {
        const target = `${player ? "player" : "detail"}-${item.kind}-${item.workId}`;
        const href = `${workLink(item.workId)}?tab=${item.kind}`;
        const onClick = (event: MouseEvent<HTMLAnchorElement>) => {
          if (event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
          if (positions.size >= 40) positions.delete(positions.keys().next().value ?? "");
          const scroller = event.currentTarget.closest<HTMLElement>(".v2-cross-media");
          positions.set(key, { target, offset: event.currentTarget.getBoundingClientRect().top, left: scroller?.scrollLeft ?? 0 });
          beforeLeave?.();
        };
        return <div className="v2-cross-media__item" key={target}>
          {routed
            ? <Link id={target} to={href} state={{ v2Return: true }} onClick={onClick}>
              <small>{item.reason} · {labels[item.kind]}</small>
              <span>{item.title || item.workId}</span>
            </Link>
            : <a id={target} href={href} onClick={onClick}>
              <small>{item.reason} · {labels[item.kind]}</small>
              <span>{item.title || item.workId}</span>
            </a>}
          {feedback.enabled && (
            <button
              type="button"
              className="v2-cross-media__dismiss"
              data-feedback-dismiss="true"
              data-work-id={item.workId}
              aria-label={`不感兴趣：${item.title || item.workId}（仅此浏览器）`}
              title="不感兴趣（仅此浏览器）"
              onClick={() => feedback.hide(item.workId)}
            >
              不感兴趣
            </button>
          )}
        </div>;
      })}
      {visibleEntries.length === 0 && hiddenCount > 0 && (
        <p className="v2-cross-media__collapsed" role="status">相关推荐已隐藏 {hiddenCount} 条</p>
      )}
    </nav>
  </div>;
}

function RoutedRelatedMedia(props: RelatedMediaProps) {
  const location = useLocation();
  return <RelatedMediaInner {...props} locationKey={location.key} routed />;
}

export function RelatedMedia(props: RelatedMediaProps) {
  const routed = useInRouterContext();
  if (!routed) return <RelatedMediaInner {...props} locationKey="standalone" routed={false} />;
  return <RoutedRelatedMedia {...props} />;
}
