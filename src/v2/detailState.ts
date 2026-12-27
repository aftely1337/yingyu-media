import type { V2ItemSort, V2MediaType, V2WorkDetail } from "@91/client";
import { MEDIA_TYPES, mediaTypeLabel } from "./format";
import { parseItemSort, parsePositiveInt } from "./urlState";

export type DetailTab = "overview" | "all" | V2MediaType | "comic" | "metadata";

export type DetailTabEntry = {
  key: DetailTab;
  label: string;
  count?: number;
};

export type DetailParams = {
  requestedTab: string;
  tab: DetailTab;
  page: number;
  sort: V2ItemSort;
};

export type DetailGap = {
  label: string;
  note: string;
};

export const DETAIL_GAPS: DetailGap[] = [
  { label: "简介与标签", note: "接口未提供作品简介或标签字段" },
  { label: "下载与下载记录", note: "在线源下载任务、进度、取消与失败重试已在在线源页接入；作品库内没有直接下载按钮，也没有统一的下载记录页" },
  { label: "音频 / 文档播放地址", note: "封面、图片缩略图、图片收藏、漫画章节与阅读进度已接入，视频播放、Range 拖动、选集与逐集续播也已接入；统一收藏、历史与续播接口已接入，作品与图片收藏共用同一事实来源，清空历史仅清本人活动记录且不影响收藏与续播；图片可查看鉴权原图；音频与文档的在线播放或阅读地址暂未提供" },
  { label: "发布时间、评分等扩展元数据", note: "接口只返回当前展示所需的分类、关联与文件统计" },
  { label: "条目缺失 / 损坏状态", note: "接口不返回文件可用性或损坏标记；漫画缺图、坏图或超限时单页降级为可重试占位，视频损坏或兼容副本失败时降级为可重试提示" },
];

export function isMediaDetailTab(tab: DetailTab): tab is "all" | V2MediaType | "comic" {
  return tab === "all" || tab === "comic" || MEDIA_TYPES.includes(tab as V2MediaType);
}

export function workDetailTabs(
  detail: Pick<V2WorkDetail, "category" | "itemCount" | "mediaTypes">,
): DetailTabEntry[] {
  const tabs: DetailTabEntry[] = [{ key: "overview", label: "概览" }];
  if (detail.itemCount > 0) {
    tabs.push({ key: "all", label: "全部", count: detail.itemCount });
  }
  for (const mediaType of MEDIA_TYPES) {
    const entry = detail.mediaTypes.find((item) => item.mediaType === mediaType);
    if (entry && entry.itemCount > 0) {
      tabs.push({ key: mediaType, label: mediaTypeLabel(mediaType), count: entry.itemCount });
    }
  }
  if (detail.category === "comic" && detail.itemCount > 0) {
    tabs.push({ key: "comic", label: "漫画", count: detail.itemCount });
  }
  tabs.push({ key: "metadata", label: "元数据" });
  return tabs;
}

export function resolveDetailTab(
  raw: string | null,
  detail: Pick<V2WorkDetail, "category" | "itemCount" | "mediaTypes">,
): DetailTab {
  const requested = (raw ?? "").trim();
  if (!requested) return "overview";
  const tabs = workDetailTabs(detail);
  return tabs.some((tab) => tab.key === requested) ? (requested as DetailTab) : "overview";
}

export function parseDetailParams(
  searchParams: URLSearchParams,
  detail: Pick<V2WorkDetail, "category" | "itemCount" | "mediaTypes"> | null,
): DetailParams {
  const requestedTab = (searchParams.get("tab") ?? "").trim();
  const tab = detail ? resolveDetailTab(requestedTab, detail) : "overview";
  return {
    requestedTab,
    tab,
    page: parsePositiveInt(searchParams.get("page"), 1),
    sort: parseItemSort(searchParams.get("sort")),
  };
}

export function detailTabNeedsItems(tab: DetailTab): boolean {
  return isMediaDetailTab(tab);
}

export function detailTabUsesPage(tab: DetailTab): boolean {
  return isMediaDetailTab(tab);
}

export function detailTabQuery(
  current: URLSearchParams,
  patch: { tab?: DetailTab; page?: number; sort?: V2ItemSort | "" },
): URLSearchParams {
  const next = new URLSearchParams(current);
  if ("tab" in patch) {
    const tab = patch.tab ?? "overview";
    if (tab === "overview") next.delete("tab");
    else next.set("tab", tab);
    if (!detailTabUsesPage(tab)) next.delete("page");
  }
  if ("page" in patch) {
    if (patch.page && patch.page > 1 && detailTabUsesPage(parseTabFromParams(next))) {
      next.set("page", String(patch.page));
    } else {
      next.delete("page");
    }
  }
  if ("sort" in patch) {
    if (patch.sort && patch.sort !== "order") next.set("sort", patch.sort);
    else next.delete("sort");
  }
  return next;
}

function parseTabFromParams(params: URLSearchParams): DetailTab {
  const raw = (params.get("tab") ?? "overview") as DetailTab;
  return raw;
}

export function isComicWork(detail: Pick<V2WorkDetail, "category">): boolean {
  return detail.category === "comic";
}
