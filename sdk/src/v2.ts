import { APIResponseError, type Transport } from "./http.js";
import { ShortsFeedExpiredError } from "./videos.js";
import type { ShortsFeedMode } from "./types.js";

export type V2MediaType = "image" | "video" | "audio" | "document" | "archive" | "other";

export type V2WorkSort =
  | "recommend" | "latest" | "hot" | "random"
  | "title" | "-title"
  | "item_count" | "-item_count"
  | "item_bytes" | "-item_bytes"
  | "category" | "-category"
  | "id" | "-id";

export type V2ItemSort =
  | "order" | "-order"
  | "name" | "-name"
  | "size" | "-size"
  | "id" | "-id";

export type V2CollectionSort =
  | "title" | "-title"
  | "direct_item_count" | "-direct_item_count"
  | "member_count" | "-member_count"
  | "id" | "-id";

export type V2SubjectSort =
  | "title" | "-title"
  | "work_count" | "-work_count"
  | "id" | "-id";

export type V2SeriesSort =
  | "title" | "-title"
  | "work_count" | "-work_count"
  | "id" | "-id";

export type V2FacetValue = {
  value: string;
  label?: string;
  count: number;
};

export type V2MediaTypeCount = {
  mediaType: V2MediaType;
  itemCount: number;
  itemBytes: number;
};

export type V2SubjectRef = {
  subjectId: string;
  subjectType: string;
  displayName: string;
};

export type V2SeriesRef = {
  seriesId: string;
  title: string;
};

export type V2CollectionRef = {
  collectionId: string;
  kind: string;
  title: string;
};

export type V2WorkRef = {
  workId: string;
  kind: string;
  category: string;
  title: string;
  itemCount: number;
  itemBytes: number;
};

export type V2WorkSummary = {
  workId: string;
  kind: string;
  category: string;
  treeCategory: string;
  title: string;
  itemCount: number;
  itemBytes: number;
  mediaTypes: V2MediaTypeCount[];
  subject?: V2SubjectRef;
  series?: V2SeriesRef;
  collections: V2CollectionRef[];
};

export type V2HomeRule = {
  id: string;
  name: string;
  description: string;
  editorial: boolean;
};

export type V2HomeStats = {
  works: number;
  items: number;
  bytes: number;
};

export type V2HomeWorkProgress = {
  kind: "comic" | "video";
  percent: number;
  finished: boolean;
  updatedAt: string;
  chapterTitle?: string;
  chapterIndex?: number;
  chapterCount?: number;
  globalIndex?: number;
  totalPages?: number;
  itemId?: string;
  positionMs?: number;
  durationMs?: number;
  episodeIndex?: number;
  episodeCount?: number;
};

export type V2HomeWork = V2WorkSummary & {
  favorited: boolean;
  progress?: V2HomeWorkProgress;
};

export type V2RelationMember = {
  workId: string;
  title: string;
  role?: string;
};

export type V2RelationGroup = {
  type: string;
  groupId: string;
  title: string;
  primaryWorkId?: string;
  role?: string;
  members: V2RelationMember[];
};

export type V2WorkOnlineOrigin = {
  sourceId: string;
  itemId: string;
  episodeId: string;
  originUrl?: string;
  author?: { id: string; name: string };
};

export type V2WorkDetail = V2WorkSummary & {
  parent?: V2WorkRef;
  children: V2WorkRef[];
  relationGroups: V2RelationGroup[];
  onlineOrigins?: V2WorkOnlineOrigin[];
};

export type V2LocalLibraryDownloaded = {
  workId: string;
  title: string;
  category: string;
  treeCategory: string;
  itemCount: number;
  itemBytes: number;
  sources: string[];
  episodeCount: number;
  href: string;
  updatedAt?: string;
};

export type V2LocalLibrary = {
  works: number;
  items: number;
  bytes: number;
  downloadedCount: number;
  downloaded: V2LocalLibraryDownloaded[];
};

export type V2WorkItem = {
  itemId: string;
  workId: string;
  mediaType: V2MediaType;
  fileName: string;
  sizeBytes: number;
  order: number;
};

export type V2WorkItemsResult = {
  workId: string;
  items: V2WorkItem[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  mediaTypes: V2MediaTypeCount[];
};

export type V2WorkFacets = {
  categories: V2FacetValue[];
  treeCategories: V2FacetValue[];
  mediaTypes: V2FacetValue[];
  subjects: V2FacetValue[];
  series: V2FacetValue[];
  collections: V2FacetValue[];
};

export type V2WorkListResult = {
  items: V2WorkSummary[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  facets: V2WorkFacets;
};

export type V2CollectionSummary = {
  collectionId: string;
  kind: string;
  category: string;
  treeCategory: string;
  title: string;
  directItemCount: number;
  directItemBytes: number;
  memberCount: number;
  workCount: number;
  collectionCount: number;
  subject?: V2SubjectRef;
};

export type V2CollectionDetail = V2CollectionSummary & {
  directItems: V2WorkItem[];
  members: V2WorkRef[];
};

export type V2CollectionFacets = {
  kinds: V2FacetValue[];
  categories: V2FacetValue[];
  treeCategories: V2FacetValue[];
  subjects: V2FacetValue[];
};

export type V2CollectionListResult = {
  items: V2CollectionSummary[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  facets: V2CollectionFacets;
};

export type V2SubjectSummary = {
  subjectId: string;
  subjectType: string;
  displayName: string;
  topLevelTag: string;
  author: string;
  mainTag: string;
  workCount: number;
  collectionCount: number;
  itemCount: number;
  itemBytes: number;
};

export type V2SubjectDetail = V2SubjectSummary & {
  works: V2WorkRef[];
  collections: V2CollectionRef[];
};

export type V2SubjectFacets = {
  types: V2FacetValue[];
  topLevelTags: V2FacetValue[];
};

export type V2SubjectListResult = {
  items: V2SubjectSummary[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  facets: V2SubjectFacets;
};

export type V2SeriesSummary = {
  seriesId: string;
  title: string;
  baseTitle: string;
  treeCategory: string;
  subject?: V2SubjectRef;
  workCount: number;
  itemCount: number;
  itemBytes: number;
};

export type V2SeriesDetail = V2SeriesSummary & {
  works: V2WorkRef[];
};

export type V2SeriesFacets = {
  treeCategories: V2FacetValue[];
};

export type V2SeriesListResult = {
  items: V2SeriesSummary[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  facets: V2SeriesFacets;
};

export type V2PageParams = {
  page?: number;
  pageSize?: number;
};

export type V2ImageFavorite = {
  itemId: string;
  workId: string;
  workTitle: string;
  fileName: string;
  order: number;
  createdAt: string;
};

export type V2ImageFavoriteListResult = {
  items: V2ImageFavorite[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
};

export type V2ImageFavoriteState = {
  itemId: string;
  workId: string;
  favorited: boolean;
};

export type V2ImageFavoriteParams = V2PageParams;

export type V2WorkFilters = {
  tag?: string;
  duration?: "short" | "medium" | "long" | "unknown";
  quality?: "sd" | "hd" | "fullhd" | "uhd" | "unknown";
  watched?: "yes" | "no";
  favorite?: "yes" | "no";
  source?: "local" | "download";
  seed?: string;
};

export type V2WorkListParams = V2PageParams & V2WorkFilters & {
  q?: string;
  category?: string;
  treeCategory?: string;
  mediaType?: V2MediaType | "";
  subjectId?: string;
  seriesId?: string;
  collectionId?: string;
  sort?: V2WorkSort | "";
  scope?: "all" | "local" | "favorites" | "history" | "";
};

export type V2WorkItemsParams = V2PageParams & {
  mediaType?: V2MediaType | "";
  sort?: V2ItemSort | "";
};

export type V2VideoListSort =
  | "relevance"
  | "recommend" | "random"
  | "title" | "-title"
  | "id" | "-id"
  | "size" | "-size"
  | "duration" | "-duration"
  | "hot" | "latest" | "recent";

export type V2VideoQuality = "sd" | "hd" | "fullhd" | "uhd" | "unknown";

export type V2VideoListParams = V2PageParams & V2WorkFilters & {
  q?: string;
  tag?: string;
  category?: string;
  treeCategory?: string;
  mediaType?: "video" | "";
  subjectId?: string;
  seriesId?: string;
  collectionId?: string;
  sort?: V2VideoListSort | "";
  scope?: "all" | "local" | "favorites" | "history" | "";
};

export type V2VideoFeedKind = "recommend" | "latest" | "list";

export type V2VideoFeedParams = V2WorkFilters & {
  kind?: V2VideoFeedKind;
  q?: string;
  tag?: string;
  category?: string;
  treeCategory?: string;
  mediaType?: "video" | "";
  subjectId?: string;
  seriesId?: string;
  collectionId?: string;
  sort?: V2VideoListSort | "";
  scope?: "all" | "local" | "favorites" | "history" | "";
  count?: number;
  cursor?: number;
  feedToken?: string;
};

export type V2VideoFeedResult = {
  items: V2VideoListItem[];
  total: number;
  totalBytes: number;
  feedToken: string;
  nextCursor: number;
  complete: boolean;
  kind: V2VideoFeedKind | string;
  facets: V2VideoListFacets;
};

export type V2CollectionListParams = V2PageParams & {
  q?: string;
  kind?: string;
  category?: string;
  treeCategory?: string;
  subjectId?: string;
  hasDirectItems?: boolean;
  sort?: V2CollectionSort | "";
};

export type V2SubjectListParams = V2PageParams & {
  q?: string;
  type?: string;
  topLevelTag?: string;
  sort?: V2SubjectSort | "";
};

export type V2SeriesListParams = V2PageParams & {
  q?: string;
  treeCategory?: string;
  sort?: V2SeriesSort | "";
};

function queryString(params: Record<string, string | number | boolean | undefined | null>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null) continue;
    const text = String(value).trim();
    if (text === "") continue;
    search.set(key, text);
  }
  const encoded = search.toString();
  return encoded ? `?${encoded}` : "";
}

function idPath(id: string): string {
  return encodeURIComponent(id.trim());
}

export function createV2Client(http: Transport) {
  return {
    home: () => http.request<V2HomeResult>(`/api/v2/home`),
    works: (params: V2WorkListParams = {}) =>
      http.request<V2WorkListResult>(`/api/works${queryString({ ...params })}`),
    work: (id: string) => http.request<V2WorkDetail>(`/api/works/${idPath(id)}`),
    localLibrary: () => http.request<V2LocalLibrary>(`/api/local-library`),
    workItems: (id: string, params: V2WorkItemsParams = {}) =>
      http.request<V2WorkItemsResult>(`/api/works/${idPath(id)}/items${queryString({ ...params })}`),
    videos: (params: V2VideoListParams = {}) =>
      http.request<V2VideoListResult>(`/api/works/videos${queryString({ ...params })}`),
    videoFeed: (params: V2VideoFeedParams = {}) =>
      http.request<V2VideoFeedResult>(`/api/works/videos/feed${queryString({ ...params })}`),
    videoCoverUrl: (workId: string, itemId: string) =>
      http.apiURL(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/video/cover`),
    videoMeta: (workId: string, itemId: string, signal?: AbortSignal) =>
      http.request<V2VideoItemMeta>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/video/meta`, { signal }),
    videoSubtitles: (workId: string, itemId: string) =>
      http.request<V2VideoSubtitle[]>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/video/subtitles`),
    videoReaction: (workId: string, itemId: string) =>
      http.request<V2VideoReactionState>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/video/reaction`),
    setVideoReaction: (workId: string, itemId: string, reaction: V2VideoReaction) =>
      http.request<V2VideoReactionState>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/video/reaction`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ reaction }),
      }),
    relatedMedia: (workId: string) =>
      http.request<V2RelatedMedia[]>(`/api/works/${idPath(workId)}/related-media`),
    videoRecommendations: (workId: string, limit?: number) =>
      http.request<V2VideoRecommendationsResult>(`/api/works/${idPath(workId)}/recommendations${queryString({ limit })}`),
    shortsFeedback: (feedToken: string, cursor: number, action: "seen" | "complete" | "less" | "reset") =>
      http.request<void>("/api/works/shorts/feedback", {
        method: "PUT",
        body: JSON.stringify({ feedToken, cursor, action }),
      }),

    shortsNext: async (
      feedToken: string,
      cursor: number,
      count: number,
      mode: V2ShortsFeedMode = "recommend",
      options: { signal?: AbortSignal; seen?: string; likedLast?: boolean } = {},
    ): Promise<V2ShortsNextResponse> => {
      let result: V2ShortsNextResponse;
      try {
        result = await http.request<V2ShortsNextResponse>(
          `/api/works/shorts/next${queryString({ cursor, count, mode, feedToken, likedLast: options.likedLast || undefined })}`,
          {
            signal: options.signal,
            headers: options.seen ? { "X-Shorts-Seen": options.seen } : undefined,
          },
        );
      } catch (error) {
        if (error instanceof APIResponseError && error.status === 410) {
          throw new ShortsFeedExpiredError();
        }
        throw error;
      }
      if (
        !result ||
        !Array.isArray(result.items) ||
        !Number.isInteger(result.total) ||
        result.total < 0 ||
        typeof result.feedToken !== "string" ||
        (result.total > 0 && result.feedToken.length === 0) ||
        !Number.isInteger(result.nextCursor) ||
        result.nextCursor < 0 ||
        typeof result.roundComplete !== "boolean" ||
        result.items.some(
          (item) =>
            !Number.isInteger(item.feedCursor) ||
            item.feedCursor < 1 ||
            item.feedCursor > result.nextCursor,
        )
      ) {
        throw new Error("Invalid /api/works/shorts/next response");
      }
      return result;
    },
    setShortsVideoLike: (workId: string, itemId: string, liked: boolean) =>
      http.request<V2ShortsLikeState>(
        `/api/works/${idPath(workId)}/items/${idPath(itemId)}/video/like`,
        { method: liked ? "PUT" : "DELETE" },
      ),
    collections: (params: V2CollectionListParams = {}) =>
      http.request<V2CollectionListResult>(`/api/collections${queryString({ ...params })}`),
    collection: (id: string) => http.request<V2CollectionDetail>(`/api/collections/${idPath(id)}`),
    subjects: (params: V2SubjectListParams = {}) =>
      http.request<V2SubjectListResult>(`/api/subjects${queryString({ ...params })}`),
    subject: (id: string) => http.request<V2SubjectDetail>(`/api/subjects/${idPath(id)}`),
    series: (params: V2SeriesListParams = {}) =>
      http.request<V2SeriesListResult>(`/api/series${queryString({ ...params })}`),
    seriesDetail: (id: string) => http.request<V2SeriesDetail>(`/api/series/${idPath(id)}`),
    workCoverUrl: (workId: string) => http.apiURL(`/api/works/${idPath(workId)}/cover`),
    imageOriginalUrl: (workId: string, itemId: string) =>
      http.apiURL(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/original`),
    imageThumbnailUrl: (workId: string, itemId: string) =>
      http.apiURL(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/thumbnail`),
    imageFavorites: (params: V2ImageFavoriteParams = {}) =>
      http.request<V2ImageFavoriteListResult>(`/api/favorites/images${queryString({ ...params })}`),
    favorites: (params: V2FavoriteListParams = {}) =>
      http.request<V2FavoriteListResult>(`/api/favorites${queryString({ ...params })}`),
    workFavorite: (id: string) => http.request<V2WorkFavorite>(`/api/works/${idPath(id)}/favorite`),
    setWorkFavorite: (id: string) =>
      http.request<V2WorkFavorite>(`/api/works/${idPath(id)}/favorite`, { method: "PUT" }),
    deleteWorkFavorite: (id: string) =>
      http.request<V2WorkFavoriteState>(`/api/works/${idPath(id)}/favorite`, { method: "DELETE" }),
    history: (params: V2HistoryListParams = {}) =>
      http.request<V2HistoryListResult>(`/api/history${queryString({ ...params })}`),
    recordHistory: (input: V2HistoryRecordInput) =>
      http.request<V2HistoryRecordResult>(`/api/history`, { method: "POST", body: JSON.stringify(input) }),
    clearHistory: () => http.request<V2HistoryClearResult>(`/api/history`, { method: "DELETE" }),
    continueList: (params: V2ContinueListParams = {}) =>
      http.request<V2ContinueListResult>(`/api/continue${queryString({ ...params })}`),
    summary: () => http.request<V2UserSummary>(`/api/me/summary`),
    setImageFavorite: (workId: string, itemId: string) =>
      http.request<V2ImageFavorite>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/favorite`, { method: "PUT" }),
    deleteImageFavorite: (workId: string, itemId: string) =>
      http.request<V2ImageFavoriteState>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/favorite`, { method: "DELETE" }),
    comic: (id: string) => http.request<V2Comic>(`/api/works/${idPath(id)}/comic`),
    comicPages: (id: string, params: V2ComicPagesParams = {}) =>
      http.request<V2ComicPagesResult>(`/api/works/${idPath(id)}/comic/pages${queryString({ ...params })}`),
    comicProgress: (id: string) => http.request<V2ComicProgress>(`/api/works/${idPath(id)}/comic/progress`),
    saveComicProgress: (id: string, input: V2ComicProgressInput) =>
      http.request<V2ComicProgress>(`/api/works/${idPath(id)}/comic/progress`, {
        method: "PUT",
        body: JSON.stringify(input),
      }),
    comicProgressList: (params: V2ComicProgressListParams = {}) =>
      http.request<V2ComicProgressListResult>(`/api/comics/progress${queryString({ ...params })}`),
    videoWork: (id: string) => http.request<V2VideoWork>(`/api/works/${idPath(id)}/video`),
    videoProgress: (workId: string, itemId: string) =>
      http.request<V2VideoProgress>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/video/progress`),
    saveVideoProgress: (
      workId: string,
      itemId: string,
      input: V2VideoProgressInput,
      options: V2VideoProgressSaveOptions = {},
    ) =>
      http.request<V2VideoProgress>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/video/progress`, {
        method: "PUT",
        body: JSON.stringify(input),
        headers: options.userId ? { "X-Progress-User": String(options.userId) } : undefined,
        signal: options.signal,
        keepalive: options.keepalive,
      }),
    videoProgressList: (params: V2VideoProgressListParams = {}) =>
      http.request<V2VideoProgressListResult>(`/api/videos/progress${queryString({ ...params })}`),
    videoPlayback: (workId: string, itemId: string, params: V2VideoPlaybackParams = {}) =>
      http.request<V2VideoPlaybackManifest>(
        `/api/works/${idPath(workId)}/items/${idPath(itemId)}/playback${queryString({
          source: params.source,
          prefetch: params.prefetch ? "1" : undefined,
          refresh: params.refresh ? "1" : undefined,
          caps: params.caps || undefined,
          start: typeof params.start === "number" && params.start > 0 ? params.start.toFixed(2) : undefined,
        })}`,
        { signal: params.signal },
      ),
    prepareVideoPlayback: (
      workId: string,
      itemId: string,
      options: V2VideoPrepareOptions = {},
    ) =>
      http.request<V2VideoPlaybackManifest>(
        `/api/works/${idPath(workId)}/items/${idPath(itemId)}/playback/prepare${queryString({
          source: options.source ?? "compat",
          preferCached: options.preferCached ? "1" : undefined,
          refresh: options.refresh ? "1" : undefined,
          caps: options.caps || undefined,
          start: typeof options.start === "number" && options.start > 0 ? options.start.toFixed(2) : undefined,
        })}`,
        { method: "POST", signal: options.signal },
      ),
    cancelVideoPlaybackSession: (cancelUrl: string, options: V2VideoPlaybackCancelOptions = {}) =>
      http.request<void>(http.backendPath(cancelUrl), {
        method: "DELETE",
        keepalive: options.keepalive,
      }),
    videoHover: (workId: string, itemId: string) =>
      http.request<V2VideoHover>(`/api/works/${idPath(workId)}/items/${idPath(itemId)}/hover`),
    videoHoverUrl: (workId: string, itemId: string, version: string) =>
      http.apiURL(`/p/v2/${idPath(workId)}/${idPath(itemId)}/hover?v=${encodeURIComponent(version)}`),
    videoStreamUrl: (workId: string, itemId: string, source?: "original" | "compat") =>
      http.apiURL(`/p/v2/${idPath(workId)}/${idPath(itemId)}${source ? `?source=${source}` : ""}`),
  };
}

export type V2ComicChapter = {
  chapterId: string;
  index: number;
  title: string;
  pageCount: number;
  startPage: number;
  startPageId: string;
};

export type V2Comic = {
  workId: string;
  title: string;
  totalPages: number;
  evidence: string;
  evidenceNote: string;
  chapters: V2ComicChapter[];
};

export type V2ComicPage = {
  pageId: string;
  workId: string;
  chapterId: string;
  pageIndex: number;
  globalIndex: number;
  fileName: string;
};

export type V2ComicPagesResult = {
  workId: string;
  total: number;
  offset: number;
  limit: number;
  pages: V2ComicPage[];
};

export type V2ComicProgress = {
  workId: string;
  chapterId: string;
  pageId: string;
  globalIndex: number;
  pageIndex: number;
  chapterIndex: number;
  totalPages: number;
  percent: number;
  finished: boolean;
  revision: number;
  updatedAt: string;
  saved: boolean;
};

export type V2ComicProgressInput = {
  chapterId: string;
  pageId: string;
  revision: number;
  historyEpoch?: number;
};

export type V2ComicProgressItem = {
  workId: string;
  workTitle: string;
  chapterId: string;
  chapterTitle: string;
  chapterIndex: number;
  chapterCount: number;
  pageId: string;
  globalIndex: number;
  pageIndex: number;
  totalPages: number;
  percent: number;
  finished: boolean;
  revision: number;
  updatedAt: string;
};

export type V2ComicProgressListResult = {
  items: V2ComicProgressItem[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
};

export type V2ComicPagesParams = {
  offset?: number;
  limit?: number;
};

export type V2ComicProgressListParams = V2PageParams;

export type V2VideoListItem = {
  reason?: string;
  itemId: string;
  workId: string;
  workTitle: string;
  fileName: string;
  folder: string;
  category: string;
  treeCategory: string;
  subject?: V2SubjectRef;
  series?: V2SeriesRef;
  sizeBytes: number;
  order: number;
  episodeIndex: number;
  episodeCount: number;
  durationMs: number;
  durationState: "ready" | "pending" | "unavailable" | string;
  quality: V2VideoQuality | string;
  progress: V2VideoProgress;
  likes?: number;
  dislikes?: number;
  reaction?: V2VideoReaction;
};

export type V2VideoListFacets = {
  categories: V2FacetValue[];
  treeCategories: V2FacetValue[];
  tags?: V2FacetValue[];
};

export type V2VideoListResult = {
  items: V2VideoListItem[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  totalBytes: number;
  facets: V2VideoListFacets;
  userId: number;
};

export type V2VideoItemMeta = {
  workId: string;
  itemId: string;
  durationMs: number;
  durationState: "ready" | "pending" | "unavailable" | string;
  quality: V2VideoQuality | string;
};

export type V2VideoSubtitle = {
  name: string;
  label: string;
  language?: string;
  ext: string;
  type: string;
  url: string;
  source: string;
};

export type V2ShortsFeedMode = ShortsFeedMode | "random" | "liked";

export type V2ShortsItem = {
  id: string;
  workId: string;
  itemId: string;
  href: string;
  title: string;
  thumbnail: string;
  poster: string;
  backgroundPoster?: string;
  videoSrc: string;
  playbackUrl: string;
  sourceLabel: string;
  likes: number;
  liked: boolean;
  sizeBytes?: number;
  feedCursor: number;
  category: string;
  treeCategory: string;
  fileName: string;
  folder: string;
  episodeIndex: number;
  episodeCount: number;
};

export type V2ShortsNextResponse = {
  items: V2ShortsItem[];
  total: number;
  feedToken: string;
  nextCursor: number;
  roundComplete: boolean;
};

export type V2ShortsLikeState = {
  itemId: string;
  workId: string;
  likes: number;
  liked: boolean;
};

export type V2VideoReaction = "" | "like" | "dislike";

export type V2VideoReactionState = {
  workId: string;
  itemId: string;
  reaction: V2VideoReaction;
  likes: number;
  dislikes: number;
};

export type V2VideoRecommendation = {
  workId: string;
  itemId: string;
  workTitle: string;
  fileName: string;
  folder: string;
  category: string;
  treeCategory: string;
  sizeBytes: number;
  episodeIndex: number;
  episodeCount: number;
  reason: string;
};

export type V2RelatedMedia = {
  workId: string; title: string; kind: "video" | "image" | "comic"; reason: string;
};

export type V2VideoRecommendationsResult = {
  workId: string;
  items: V2VideoRecommendation[];
  total: number;
};

export type V2VideoProgress = {
  workId: string;
  itemId: string;
  positionMs: number;
  durationMs: number;
  percent: number;
  finished: boolean;
  revision: number;
  updatedAt: string;
  saved: boolean;
};

export type V2VideoEpisode = {
  itemId: string;
  workId: string;
  fileName: string;
  order: number;
  sizeBytes: number;
  progress: V2VideoProgress;
};

export type V2VideoWork = {
  workId: string;
  title: string;
  total: number;
  episodes: V2VideoEpisode[];
};

export type V2PendingVideoWrite = {
  writeId: string;
  itemId: string;
  positionMs: number;
  durationMs: number;
};

export type V2VideoProgressInput = {
  writeId?: string;
  pending?: V2PendingVideoWrite[];
  positionMs: number;
  durationMs: number;
  revision: number;
  historyEpoch?: number;
};

export type V2VideoProgressSaveOptions = {
  userId?: number;
  signal?: AbortSignal;
  keepalive?: boolean;
};

export type V2VideoProgressItem = {
  workId: string;
  workTitle: string;
  itemId: string;
  fileName: string;
  order: number;
  episodeIndex: number;
  episodeCount: number;
  positionMs: number;
  durationMs: number;
  percent: number;
  finished: boolean;
  revision: number;
  updatedAt: string;
};

export type V2VideoProgressListResult = {
  items: V2VideoProgressItem[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
};

export type V2VideoPlaybackSource = {
  id: string;
  label: string;
  kind: string;
  protocol: string;
  status: string;
  url: string;
  resolveUrl: string;
  prepareUrl: string;
  mediaType: string;
  message: string;
  strategy?: string;
  startSeconds?: number;
  durationMs?: number;
  segmentSeconds?: number;
  cancelUrl?: string;
};

export type V2VideoPlaybackManifest = {
  workId: string;
  itemId: string;
  workTitle: string;
  fileName: string;
  mediaType: string;
  sources: V2VideoPlaybackSource[];
  preferred?: string;
  strategy?: string;
  durationMs?: number;
  probeState?: string;
};

export type V2VideoPlaybackParams = {
  prefetch?: boolean;
  signal?: AbortSignal;
  source?: "original" | "compat";
  refresh?: boolean;
  caps?: string;
  start?: number;
};

export type V2VideoPrepareOptions = {
  preferCached?: boolean;
  signal?: AbortSignal;
  source?: "compat";
  refresh?: boolean;
  caps?: string;
  start?: number;
};

export type V2VideoPlaybackCancelOptions = {
  keepalive?: boolean;
};

export type V2VideoHover = {
  workId: string;
  itemId: string;
  status: "ready" | "processing" | "unavailable" | string;
  url: string;
  width: number;
  height: number;
  durationMs: number;
  message: string;
};

export type V2VideoProgressListParams = V2PageParams;


export type V2WorkFavorite = {
  workId: string;
  workTitle: string;
  workCategory: string;
  favorited: boolean;
  createdAt?: string;
};

export type V2WorkFavoriteState = {
  workId: string;
  favorited: boolean;
};

export type V2FavoriteItem = {
  targetType: "work" | "image";
  workId: string;
  workTitle: string;
  workCategory: string;
  itemId?: string;
  fileName?: string;
  order: number;
  createdAt: string;
};

export type V2FavoriteCounts = {
  all: number;
  works: number;
  images: number;
};

export type V2FavoriteListResult = {
  items: V2FavoriteItem[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  counts: V2FavoriteCounts;
};

export type V2FavoriteListParams = V2PageParams & {
  type?: "all" | "work" | "image" | "";
};

export type V2HistoryRecordKind = "view" | "image" | "comic" | "video";

export type V2HistoryRecordInput = {
  workId: string;
  kind: V2HistoryRecordKind;
  itemId?: string;
  historyEpoch?: number;
};

export type V2HistoryRecordResult = {
  recorded: boolean;
  stale: boolean;
  historyEpoch: number;
  activityAt?: string;
};

export type V2HistoryItem = {
  workId: string;
  workTitle: string;
  workCategory: string;
  kind: V2HistoryRecordKind;
  itemId?: string;
  fileName?: string;
  activityAt: string;
  comic?: V2ComicProgressItem;
  video?: V2VideoProgressItem;
};

export type V2HistoryCounts = {
  all: number;
  comic: number;
  video: number;
  image: number;
  view: number;
  browse: number;
};

export type V2HistoryListResult = {
  items: V2HistoryItem[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  counts: V2HistoryCounts;
  historyEpoch: number;
  clearedAt: string;
};

export type V2HistoryListParams = V2PageParams & {
  type?: "all" | "comic" | "video" | "image" | "view" | "browse" | "";
};

export type V2HistoryClearResult = {
  cleared: number;
  historyEpoch: number;
  clearedAt: string;
};

export type V2ContinueItem = {
  kind: "comic" | "video";
  workId: string;
  workTitle: string;
  updatedAt: string;
  comic?: V2ComicProgressItem;
  video?: V2VideoProgressItem;
};

export type V2ContinueCounts = {
  all: number;
  comic: number;
  video: number;
};

export type V2ContinueListResult = {
  items: V2ContinueItem[];
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  counts: V2ContinueCounts;
};

export type V2ContinueListParams = V2PageParams & {
  type?: "all" | "comic" | "video" | "";
};

export type V2HomeResult = {
  userId: number;
  rule: V2HomeRule;
  stats: V2HomeStats;
  features: V2HomeWork[];
  posters: V2HomeWork[];
  rulePicks: V2HomeWork[];
  continue: V2ContinueItem[];
  continueCounts: V2ContinueCounts;
};

export type V2UserSummary = {
  favorites: { total: number; works: number; images: number };
  history: { total: number; comic: number; video: number; image: number; view: number; browse: number };
  continue: { total: number; comic: number; video: number };
  historyEpoch: number;
  clearedAt: string;
};
