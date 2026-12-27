import type {
  V2CollectionSummary,
  V2MediaType,
  V2SubjectSummary,
  V2WorkRef,
  V2WorkSummary,
} from "@91/client";

export const MEDIA_TYPES: V2MediaType[] = ["image", "video", "audio", "document", "archive", "other"];

const MEDIA_TYPE_LABELS: Record<string, string> = {
  image: "图片",
  video: "视频",
  audio: "音频",
  document: "文档",
  archive: "压缩包",
  other: "其他",
};

const CATEGORY_LABELS: Record<string, string> = {
  video_work: "视频作品",
  image_gallery: "图片图集",
  comic: "漫画",
  "3d_cg": "3D CG",
  mixed_work: "混合作品",
  cg: "CG",
  image_gallery_with_video: "图集含视频",
  gif_gallery: "GIF 图集",
  novel_text: "小说文本",
};

const SUBJECT_TYPE_LABELS: Record<string, string> = {
  independent_work: "独立作品",
  creator: "作者",
  collection: "合集主体",
  source_group: "来源分组",
  series: "系列",
  unsplit_group: "未拆分分组",
};

const COLLECTION_KIND_LABELS: Record<string, string> = {
  collection: "合集",
  multi_work_collection: "多作品合集",
  author_collection: "作者合集",
};

const RELATION_TYPE_LABELS: Record<string, string> = {
  version_group: "版本组",
  duplicate_group: "重复组",
};

export function formatBytes(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let size = value;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  const digits = size >= 100 || unit === 0 ? 0 : size >= 10 ? 1 : 2;
  return `${size.toFixed(digits)} ${units[unit]}`;
}

export function mediaTypeLabel(value: string): string {
  return MEDIA_TYPE_LABELS[value] ?? value;
}

export function categoryLabel(value: string): string {
  return CATEGORY_LABELS[value] ?? value;
}

export function subjectTypeLabel(value: string): string {
  return SUBJECT_TYPE_LABELS[value] ?? value;
}

export function subjectRoleLabel(value: string): string {
  switch (value) {
    case "creator": return "作者";
    case "source_group": return "来源";
    case "series": return "系列";
    case "collection": return "合集";
    case "independent_work": return "独立作品";
    case "unsplit_group": return "未拆分分组";
    default: return subjectTypeLabel(value);
  }
}

export function collectionKindLabel(value: string): string {
  return COLLECTION_KIND_LABELS[value] ?? value;
}

export function relationTypeLabel(value: string): string {
  return RELATION_TYPE_LABELS[value] ?? value;
}

export function isCollectionKind(kind: string): boolean {
  return kind === "collection" || kind === "multi_work_collection" || kind === "author_collection" || kind.endsWith("_collection");
}

export function workMediaSummary(work: Pick<V2WorkSummary, "mediaTypes">): string {
  if (!work.mediaTypes.length) return "无媒体文件";
  return work.mediaTypes
    .map((entry) => `${mediaTypeLabel(entry.mediaType)} ${entry.itemCount}`)
    .join(" · ");
}

export function workMediaCount(work: Pick<V2WorkSummary, "mediaTypes">): number {
  return work.mediaTypes.reduce((sum, entry) => sum + entry.itemCount, 0);
}

export function primaryMediaType(work: Pick<V2WorkSummary, "mediaTypes">): V2MediaType | "" {
  if (!work.mediaTypes.length) return "";
  const ordered = [...work.mediaTypes].sort(
    (left, right) => MEDIA_TYPES.indexOf(left.mediaType) - MEDIA_TYPES.indexOf(right.mediaType),
  );
  return ordered[0]?.mediaType ?? "";
}

export function subjectKindLabel(subject: Pick<V2SubjectSummary, "subjectType">): string {
  return subjectTypeLabel(subject.subjectType);
}

export function collectionBadgeText(collection: Pick<V2CollectionSummary, "directItemCount" | "memberCount" | "workCount" | "collectionCount">): string {
  if (collection.directItemCount > 0) {
    return `直属 ${collection.directItemCount} 项 · 成员 ${collection.memberCount}`;
  }
  return `无直属媒体 · 成员 ${collection.memberCount}`;
}

export function memberLinkTarget(member: Pick<V2WorkRef, "workId" | "kind">): string {
  if (isCollectionKind(member.kind)) return `/library/collections/${encodeURIComponent(member.workId)}`;
  return `/library/works/${encodeURIComponent(member.workId)}`;
}

export function collectionLink(id: string): string {
  return `/library/collections/${encodeURIComponent(id)}`;
}

export function subjectLink(id: string): string {
  return `/library/subjects/${encodeURIComponent(id)}`;
}

export function seriesLink(id: string): string {
  return `/library/series/${encodeURIComponent(id)}`;
}

export function workLink(id: string): string {
  return `/library/works/${encodeURIComponent(id)}`;
}
