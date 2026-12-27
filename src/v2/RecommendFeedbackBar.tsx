import { useEffect, useState } from "react";
import type { UseRecommendFeedbackResult } from "./recommendFeedback";

function compactId(workId: string): string {
  return workId.length > 16 ? `${workId.slice(0, 6)}…${workId.slice(-8)}` : workId;
}

function formatTime(at: number): string {
  const date = new Date(at);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function RecommendFeedbackBar({
  feedback,
  idPrefix,
  compact = false,
  inlineUndo = true,
}: {
  feedback: UseRecommendFeedbackResult;
  idPrefix: string;
  compact?: boolean;
  inlineUndo?: boolean;
}) {
  const [open, setOpen] = useState(false);

  useEffect(() => {
    if (feedback.entries.length === 0) setOpen(false);
  }, [feedback.entries.length]);

  if (!feedback.enabled) return null;
  const showUndo = inlineUndo && Boolean(feedback.lastHidden);
  // An empty bar leaves no row; the local-only scope is stated at the
  // dismiss and recovery controls where it matters.
  if (feedback.entries.length === 0 && !feedback.storageWarning && !showUndo) return null;

  return (
    <div
      className={`v2-recommend-feedback${compact ? " is-compact" : ""}`}
      id={`${idPrefix}-recommend-feedback`}
      data-testid={`${idPrefix}-recommend-feedback`}
    >
      <span className="v2-feedback-scope" data-testid={`${idPrefix}-feedback-scope`}>
        不感兴趣仅记于此浏览器
      </span>
      {showUndo && (
        <span className="v2-feedback-undo" role="status">
          已隐藏此推荐
          <button
            type="button"
            className="v2-feedback-action"
            onClick={feedback.undoLast}
          >
            撤销
          </button>
        </span>
      )}
      {feedback.entries.length > 0 && (
        <button
          type="button"
          className="v2-feedback-action"
          aria-expanded={open}
          aria-controls={`${idPrefix}-feedback-panel`}
          onClick={() => setOpen((value) => !value)}
        >
          已隐藏 {feedback.entries.length} 条
        </button>
      )}
      {feedback.storageWarning && (
        <span className="v2-feedback-warning" role="status">
          本地存储不可用，仅本页有效
        </span>
      )}
      {open && feedback.entries.length > 0 && (
        <div
          className="v2-feedback-panel"
          id={`${idPrefix}-feedback-panel`}
          role="region"
          aria-label="已隐藏的推荐"
        >
          <ul>
            {feedback.entries.map((entry) => (
              <li key={entry.workId}>
                <code title={entry.workId}>{compactId(entry.workId)}</code>
                <time dateTime={new Date(entry.at).toISOString()}>{formatTime(entry.at)}</time>
                <button
                  type="button"
                  className="v2-feedback-action"
                  onClick={() => feedback.restore(entry.workId)}
                >
                  恢复
                </button>
              </li>
            ))}
          </ul>
          <div className="v2-feedback-panel__foot">
            <button
              type="button"
              className="v2-feedback-action"
              onClick={() => {
                feedback.restoreAll();
                setOpen(false);
              }}
            >
              全部恢复
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
