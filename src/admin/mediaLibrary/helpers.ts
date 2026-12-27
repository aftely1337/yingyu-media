import type * as api from "../api";

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value >= 100 || unit === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[unit]}`;
}

export function formatTime(value?: string): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString("zh-CN");
}

export function errorMessage(error: unknown, fallback: string): string {
  return error instanceof Error && error.message.trim() ? error.message : fallback;
}

export function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === "AbortError";
}

export function coverURL(workId: string, version: string | number): string {
  return `/api/works/${encodeURIComponent(workId)}/cover?v=${encodeURIComponent(String(version))}`;
}

export function thumbnailURL(workId: string, itemId: string): string {
  return `/api/works/${encodeURIComponent(workId)}/items/${encodeURIComponent(itemId)}/thumbnail`;
}

export const WORK_FIELD_LABELS: Record<string, string> = {
  title: "标题",
  category: "分类",
  treeCategory: "目录分类",
  subjectId: "作者",
  seriesId: "系列",
  cover: "封面",
};

export const COLLECTION_FIELD_LABELS: Record<string, string> = {
  title: "合集标题",
  category: "分类",
  treeCategory: "目录分类",
};

export const SUBJECT_FIELD_LABELS: Record<string, string> = {
  displayName: "显示名称",
  author: "作者",
  topLevelTag: "顶级标签",
  mainTag: "主标签",
};

export const ANOMALY_KIND_LABELS: Record<string, string> = {
  empty_work: "空作品",
  missing_media_file: "媒体文件缺失",
  empty_collection: "空合集",
  orphan_work_override: "孤立作品人工修改",
  orphan_subject_override: "孤立作者人工修改",
  orphan_collection_override: "孤立合集人工修改",
  orphan_collection_member: "孤立合集成员覆盖",
  invalid_cover_item: "无效封面",
  invalid_work_subject: "无效作者关联",
  invalid_work_series: "无效系列关联",
  work_without_author: "作品缺少作者",
  collection_self_member: "合集包含自身",
  collection_cycle: "合集循环引用",
  dangling_collection_member: "悬空合集成员",
};

export function anomalyKindLabel(kind: string): string {
  return ANOMALY_KIND_LABELS[kind] ?? kind;
}

export const SEVERITY_LABELS: Record<string, string> = {
  error: "错误",
  warning: "警告",
  info: "提示",
};

export const ANOMALY_STATUS_LABELS: Record<string, string> = {
  open: "待处理",
  resolved: "已解决",
  ignored: "已忽略",
};

export const SCAN_STATUS_LABELS: Record<string, string> = {
  running: "扫描中",
  completed: "已完成",
  failed: "失败",
};

export const SCAN_MODE_LABELS: Record<string, string> = {
  quick: "快速扫描",
  full: "完整扫描",
};

export const MEDIA_TYPE_LABELS: Record<string, string> = {
  image: "图片",
  video: "视频",
  audio: "音频",
  document: "文档",
  archive: "压缩包",
  other: "其他",
};

export function mediaTypeLabel(mediaType: string): string {
  return MEDIA_TYPE_LABELS[mediaType] ?? mediaType;
}

export function severityStatusClass(severity: string): string {
  if (severity === "error") return "is-error";
  if (severity === "warning") return "is-pending";
  return "is-generating";
}

export function anomalyStatusClass(status: string): string {
  if (status === "open") return "is-pending";
  if (status === "resolved") return "is-ok";
  return "";
}

export function scanStatusClass(status: string): string {
  if (status === "running") return "is-generating";
  if (status === "completed") return "is-ok";
  if (status === "failed") return "is-error";
  return "";
}

/** Render only primitive allowlisted anomaly detail values. */
export function formatAnomalyDetail(detail: Record<string, unknown>): string {
  const parts: string[] = [];
  for (const [key, value] of Object.entries(detail ?? {})) {
    if (value === null || value === undefined) continue;
    if (typeof value === "string" || typeof value === "number" || typeof value === "boolean") {
      parts.push(`${key}: ${String(value)}`);
    } else if (Array.isArray(value) && value.every((entry) => typeof entry === "string" || typeof entry === "number")) {
      parts.push(`${key}: ${value.join(", ")}`);
    }
  }
  return parts.join(" · ");
}

export function workManualFieldLabel(field: string): string {
  return WORK_FIELD_LABELS[field] ?? field;
}

export type WorkDetail = api.AdminV2WorkDetail;
