import { useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Link } from "react-router";
import {
  AlertCircle,
  Archive,
  ArrowLeft,
  ArrowRight,
  Box,
  FileText,
  FolderOpen,
  Image as ImageIcon,
  LoaderCircle,
  Music,
  PlayCircle,
  RotateCcw,
  Video,
} from "lucide-react";
import { useDocumentScrollLock } from "@/lib/useDocumentScrollLock";
import {
  categoryLabel,
  collectionLink,
  formatBytes,
  isCollectionKind,
  mediaTypeLabel,
  seriesLink,
  subjectLink,
  subjectRoleLabel,
  workLink,
  workMediaSummary,
} from "./format";
import { paginationWindow } from "./urlState";
import { useFocusTrap } from "./useFocusTrap";
import { useSetPageInert } from "./overlayContext";
import type { V2WorkRef, V2WorkSummary } from "@91/client";

export function PageLoading({ label = "正在读取资源库…" }: { label?: string }) {
  return (
    <div className="v2-state v2-state--loading" role="status" aria-live="polite">
      <LoaderCircle size={22} className="v2-spin" aria-hidden="true" />
      <span>{label}</span>
    </div>
  );
}

export function PageError({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div className="v2-state v2-state--error" role="alert">
      <AlertCircle size={22} aria-hidden="true" />
      <div>
        <b>无法读取资源库</b>
        <p>{message}</p>
      </div>
      {onRetry && (
        <button type="button" className="v2-button v2-button--outline" onClick={onRetry}>
          <RotateCcw size={14} aria-hidden="true" /> 重试
        </button>
      )}
    </div>
  );
}

export function EmptyState({
  title,
  description,
  action,
}: {
  title: string;
  description: string;
  action?: ReactNode;
}) {
  return (
    <div className="v2-empty">
      <div className="v2-empty__icon" aria-hidden="true"><Box size={24} /></div>
      <h2>{title}</h2>
      <p>{description}</p>
      {action && <div className="v2-empty__actions">{action}</div>}
    </div>
  );
}

export function MediaIcon({ mediaType, size = 14 }: { mediaType: string; size?: number }) {
  const props = { size, "aria-hidden": true as const };
  switch (mediaType) {
    case "image": return <ImageIcon {...props} />;
    case "video": return <Video {...props} />;
    case "audio": return <Music {...props} />;
    case "document": return <FileText {...props} />;
    case "archive": return <Archive {...props} />;
    case "other": return <PlayCircle {...props} />;
    default: return <Box {...props} />;
  }
}

export function MediaBadges({ work }: { work: Pick<V2WorkSummary, "mediaTypes"> }) {
  if (!work.mediaTypes.length) return <span className="v2-badge v2-badge--muted">无媒体</span>;
  return (
    <span className="v2-badge-row">
      {work.mediaTypes.map((entry) => (
        <span key={entry.mediaType} className="v2-badge">
          <MediaIcon mediaType={entry.mediaType} size={12} />
          {mediaTypeLabel(entry.mediaType)} {entry.itemCount}
        </span>
      ))}
    </span>
  );
}

export function WorkMetaLinks({ work }: { work: Pick<V2WorkSummary, "subject" | "series" | "collections"> }) {
  const hasAny = Boolean(work.subject || work.series || work.collections.length);
  if (!hasAny) return <span className="v2-meta-muted">未关联作者、系列或合集</span>;
  return (
    <span className="v2-meta-links">
      {work.subject && (
        <Link to={subjectLink(work.subject.subjectId)} className="v2-meta-link">
          {subjectRoleLabel(work.subject.subjectType)} · {work.subject.displayName}
        </Link>
      )}
      {work.series && (
        <Link to={seriesLink(work.series.seriesId)} className="v2-meta-link">
          系列 · {work.series.title}
        </Link>
      )}
      {work.collections.map((collection) => (
        <Link key={collection.collectionId} to={collectionLink(collection.collectionId)} className="v2-meta-link">
          合集 · {collection.title}
        </Link>
      ))}
    </span>
  );
}

export function WorkRefRow({ work, showCategory = true }: { work: V2WorkRef; showCategory?: boolean }) {
  const collection = isCollectionKind(work.kind);
  return (
    <li className="v2-ref-row">
      <Link
        to={collection ? collectionLink(work.workId) : workLink(work.workId)}
        className="v2-ref-row__main"
        id={`member-${work.workId}`}
        state={{ v2Return: true }}
      >
        <span className="v2-ref-row__icon" aria-hidden="true">
          {collection ? <FolderOpen size={17} /> : <FileText size={17} />}
        </span>
        <span className="v2-ref-row__copy">
          <b>{work.title}</b>
          <span>
            {collection ? "嵌套合集" : categoryLabel(work.category)}
            {showCategory ? " · " : ""}
            {work.itemCount} 个文件 · {formatBytes(work.itemBytes)}
          </span>
        </span>
        <ArrowRight size={15} aria-hidden="true" />
      </Link>
    </li>
  );
}

export function Pagination({
  page,
  totalPages,
  total,
  onChange,
  idPrefix = "page",
}: {
  page: number;
  totalPages: number;
  total: number;
  onChange: (page: number) => void;
  idPrefix?: string;
}) {
  if (totalPages <= 1) {
    return (
      <div className="v2-pagination v2-pagination--single" aria-label="分页">
        <span>共 {total} 条 · 第 1 / 1 页</span>
      </div>
    );
  }
  const items = paginationWindow(page, totalPages);
  return (
    <nav className="v2-pagination" aria-label="分页">
      <span className="v2-pagination__summary">共 {total} 条 · 第 {page} / {totalPages} 页</span>
      <div className="v2-pagination__controls">
        <button
          type="button"
          id={`${idPrefix}-prev`}
          className="v2-page-btn"
          disabled={page <= 1}
          onClick={() => onChange(page - 1)}
          aria-label="上一页"
        >
          <ArrowLeft size={15} aria-hidden="true" />
        </button>
        {items.map((item, index) =>
          item === "ellipsis" ? (
            <span key={`ellipsis-${index}`} className="v2-page-ellipsis" aria-hidden="true">…</span>
          ) : (
            <button
              key={item}
              type="button"
              id={`${idPrefix}-${item}`}
              className={`v2-page-btn${item === page ? " is-active" : ""}`}
              aria-current={item === page ? "page" : undefined}
              aria-label={`第 ${item} 页`}
              onClick={() => onChange(item)}
            >
              {item}
            </button>
          ),
        )}
        <button
          type="button"
          id={`${idPrefix}-next`}
          className="v2-page-btn"
          disabled={page >= totalPages}
          onClick={() => onChange(page + 1)}
          aria-label="下一页"
        >
          <ArrowRight size={15} aria-hidden="true" />
        </button>
      </div>
    </nav>
  );
}

export function V2Dialog({
  standalone = false,
  open,
  onClose,
  className,
  ariaLabel,
  labelledBy,
  children,
}: {
  standalone?: boolean;
  open: boolean;
  onClose: () => void;
  className: string;
  ariaLabel?: string;
  labelledBy?: string;
  children: ReactNode;
}) {
  const dialogRef = useRef<HTMLDivElement>(null);
  useFocusTrap(dialogRef, open, onClose);
  useDocumentScrollLock(open);
  useSetPageInert(open);

  if (!open) return null;
  return createPortal(
    <div className={standalone ? "v2-overlay-layer v2-playback" : "v2-overlay-layer"}>
      {!standalone && <div className="v2-overlay-backdrop" onClick={onClose} aria-hidden="true" />}
      <div
        ref={dialogRef}
        className={className}
        role="dialog"
        aria-modal="true"
        aria-label={ariaLabel}
        aria-labelledby={labelledBy}
        tabIndex={-1}
      >
        {children}
      </div>
    </div>,
    document.body,
  );
}

export function StatPill({ label, value }: { label: string; value: ReactNode }) {
  return (
    <span className="v2-stat-pill">
      <em>{label}</em>
      <b>{value}</b>
    </span>
  );
}

export function WorkSummaryLine({ work }: { work: V2WorkSummary }) {
  return (
    <span className="v2-summary-line">
      <span>{categoryLabel(work.category)}</span>
      {work.treeCategory && <span>{work.treeCategory}</span>}
      <span>{work.itemCount} 个文件</span>
      <span>{formatBytes(work.itemBytes)}</span>
    </span>
  );
}

export function mediaTypeCountsText(work: Pick<V2WorkSummary, "mediaTypes">): string {
  return workMediaSummary(work);
}
