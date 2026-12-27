package v2

// DTOs in this file are the read-only API wire contract. Every field is an
// explicit allowlist: paths, legacy mapping ids, raw manifest relations and
// internal metadata never appear here.

type FacetValue struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
	Count int    `json:"count"`
}

type MediaTypeCount struct {
	MediaType string `json:"mediaType"`
	ItemCount int    `json:"itemCount"`
	ItemBytes int64  `json:"itemBytes"`
}

type SubjectRef struct {
	SubjectID   string `json:"subjectId"`
	SubjectType string `json:"subjectType"`
	DisplayName string `json:"displayName"`
}

type SeriesRef struct {
	SeriesID string `json:"seriesId"`
	Title    string `json:"title"`
}

type CollectionRef struct {
	CollectionID string `json:"collectionId"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
}

type WorkRef struct {
	WorkID    string `json:"workId"`
	Kind      string `json:"kind"`
	Category  string `json:"category"`
	Title     string `json:"title"`
	ItemCount int    `json:"itemCount"`
	ItemBytes int64  `json:"itemBytes"`
}

type WorkSummary struct {
	WorkID       string           `json:"workId"`
	Kind         string           `json:"kind"`
	Category     string           `json:"category"`
	TreeCategory string           `json:"treeCategory"`
	Title        string           `json:"title"`
	ItemCount    int              `json:"itemCount"`
	ItemBytes    int64            `json:"itemBytes"`
	MediaTypes   []MediaTypeCount `json:"mediaTypes"`
	Subject      *SubjectRef      `json:"subject,omitempty"`
	Series       *SeriesRef       `json:"series,omitempty"`
	Collections  []CollectionRef  `json:"collections"`
}

type RelationMember struct {
	WorkID string `json:"workId"`
	Title  string `json:"title"`
	Role   string `json:"role,omitempty"`
}

type RelationGroup struct {
	Type          string           `json:"type"`
	GroupID       string           `json:"groupId"`
	Title         string           `json:"title"`
	PrimaryWorkID string           `json:"primaryWorkId,omitempty"`
	Role          string           `json:"role,omitempty"`
	Members       []RelationMember `json:"members"`
}

type WorkDetail struct {
	WorkSummary
	Parent         *WorkRef        `json:"parent,omitempty"`
	Children       []WorkRef       `json:"children"`
	RelationGroups []RelationGroup `json:"relationGroups"`
}

type WorkItemDTO struct {
	ItemID    string `json:"itemId"`
	WorkID    string `json:"workId"`
	MediaType string `json:"mediaType"`
	FileName  string `json:"fileName"`
	SizeBytes int64  `json:"sizeBytes"`
	Order     int    `json:"order"`
}

type WorkItemsResult struct {
	WorkID     string           `json:"workId"`
	Items      []WorkItemDTO    `json:"items"`
	Total      int              `json:"total"`
	Page       int              `json:"page"`
	PageSize   int              `json:"pageSize"`
	TotalPages int              `json:"totalPages"`
	MediaTypes []MediaTypeCount `json:"mediaTypes"`
}

type WorkFacets struct {
	Categories     []FacetValue `json:"categories"`
	TreeCategories []FacetValue `json:"treeCategories"`
	MediaTypes     []FacetValue `json:"mediaTypes"`
	Subjects       []FacetValue `json:"subjects"`
	Series         []FacetValue `json:"series"`
	Collections    []FacetValue `json:"collections"`
}

type WorkListResult struct {
	Items      []WorkSummary `json:"items"`
	Total      int           `json:"total"`
	Page       int           `json:"page"`
	PageSize   int           `json:"pageSize"`
	TotalPages int           `json:"totalPages"`
	Facets     WorkFacets    `json:"facets"`
}

type CollectionSummary struct {
	CollectionID    string      `json:"collectionId"`
	Kind            string      `json:"kind"`
	Category        string      `json:"category"`
	TreeCategory    string      `json:"treeCategory"`
	Title           string      `json:"title"`
	DirectItemCount int         `json:"directItemCount"`
	DirectItemBytes int64       `json:"directItemBytes"`
	MemberCount     int         `json:"memberCount"`
	WorkCount       int         `json:"workCount"`
	CollectionCount int         `json:"collectionCount"`
	Subject         *SubjectRef `json:"subject,omitempty"`
}

type CollectionDetail struct {
	CollectionSummary
	DirectItems []WorkItemDTO `json:"directItems"`
	Members     []WorkRef     `json:"members"`
}

type CollectionFacets struct {
	Kinds          []FacetValue `json:"kinds"`
	Categories     []FacetValue `json:"categories"`
	TreeCategories []FacetValue `json:"treeCategories"`
	Subjects       []FacetValue `json:"subjects"`
}

type CollectionListResult struct {
	Items      []CollectionSummary `json:"items"`
	Total      int                 `json:"total"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"pageSize"`
	TotalPages int                 `json:"totalPages"`
	Facets     CollectionFacets    `json:"facets"`
}

type SubjectSummary struct {
	SubjectID       string `json:"subjectId"`
	SubjectType     string `json:"subjectType"`
	DisplayName     string `json:"displayName"`
	TopLevelTag     string `json:"topLevelTag"`
	Author          string `json:"author"`
	MainTag         string `json:"mainTag"`
	WorkCount       int    `json:"workCount"`
	CollectionCount int    `json:"collectionCount"`
	ItemCount       int    `json:"itemCount"`
	ItemBytes       int64  `json:"itemBytes"`
}

type SubjectDetail struct {
	SubjectSummary
	Works       []WorkRef       `json:"works"`
	Collections []CollectionRef `json:"collections"`
}

type SubjectFacets struct {
	Types        []FacetValue `json:"types"`
	TopLevelTags []FacetValue `json:"topLevelTags"`
}

type SubjectListResult struct {
	Items      []SubjectSummary `json:"items"`
	Total      int              `json:"total"`
	Page       int              `json:"page"`
	PageSize   int              `json:"pageSize"`
	TotalPages int              `json:"totalPages"`
	Facets     SubjectFacets    `json:"facets"`
}

type SeriesSummary struct {
	SeriesID     string      `json:"seriesId"`
	Title        string      `json:"title"`
	BaseTitle    string      `json:"baseTitle"`
	TreeCategory string      `json:"treeCategory"`
	Subject      *SubjectRef `json:"subject,omitempty"`
	WorkCount    int         `json:"workCount"`
	ItemCount    int         `json:"itemCount"`
	ItemBytes    int64       `json:"itemBytes"`
}

type SeriesDetail struct {
	SeriesSummary
	Works []WorkRef `json:"works"`
}

type SeriesFacets struct {
	TreeCategories []FacetValue `json:"treeCategories"`
}

type SeriesListResult struct {
	Items      []SeriesSummary `json:"items"`
	Total      int             `json:"total"`
	Page       int             `json:"page"`
	PageSize   int             `json:"pageSize"`
	TotalPages int             `json:"totalPages"`
	Facets     SeriesFacets    `json:"facets"`
}

// ImageFavoriteDTO is a visible image item favorited by the current user.
// Hidden, removed, or non-image items are filtered out by the store join.
type ImageFavoriteDTO struct {
	ItemID    string `json:"itemId"`
	WorkID    string `json:"workId"`
	WorkTitle string `json:"workTitle"`
	FileName  string `json:"fileName"`
	Order     int    `json:"order"`
	CreatedAt string `json:"createdAt"`
}

type ImageFavoriteListResult struct {
	Items      []ImageFavoriteDTO `json:"items"`
	Total      int                `json:"total"`
	Page       int                `json:"page"`
	PageSize   int                `json:"pageSize"`
	TotalPages int                `json:"totalPages"`
}

type ImageFavoriteState struct {
	ItemID    string `json:"itemId"`
	WorkID    string `json:"workId"`
	Favorited bool   `json:"favorited"`
}

// ComicChapterDTO describes one verified chapter (or the single volume) of a
// comic work. StartPage is a zero-based global page index.
type ComicChapterDTO struct {
	ChapterID   string `json:"chapterId"`
	Index       int    `json:"index"`
	Title       string `json:"title"`
	PageCount   int    `json:"pageCount"`
	StartPage   int    `json:"startPage"`
	StartPageID string `json:"startPageId"`
}

// ComicDTO is the reader structure of one visible comic work.
type ComicDTO struct {
	WorkID       string            `json:"workId"`
	Title        string            `json:"title"`
	TotalPages   int               `json:"totalPages"`
	Evidence     string            `json:"evidence"`
	EvidenceNote string            `json:"evidenceNote"`
	Chapters     []ComicChapterDTO `json:"chapters"`
}

// ComicPageDTO is one visible image page in reading order.
type ComicPageDTO struct {
	PageID      string `json:"pageId"`
	WorkID      string `json:"workId"`
	ChapterID   string `json:"chapterId"`
	PageIndex   int    `json:"pageIndex"`
	GlobalIndex int    `json:"globalIndex"`
	FileName    string `json:"fileName"`
}

// ComicPagesResult is one bounded page window of a comic work.
type ComicPagesResult struct {
	WorkID string         `json:"workId"`
	Total  int            `json:"total"`
	Offset int            `json:"offset"`
	Limit  int            `json:"limit"`
	Pages  []ComicPageDTO `json:"pages"`
}

// ComicProgressDTO is the current user's saved position in one comic work.
// Saved is false when no current row joins the visible reader index; Revision
// still carries the stored revision so the next write can advance it.
type ComicProgressDTO struct {
	WorkID       string `json:"workId"`
	ChapterID    string `json:"chapterId"`
	PageID       string `json:"pageId"`
	GlobalIndex  int    `json:"globalIndex"`
	PageIndex    int    `json:"pageIndex"`
	ChapterIndex int    `json:"chapterIndex"`
	TotalPages   int    `json:"totalPages"`
	Percent      int    `json:"percent"`
	Finished     bool   `json:"finished"`
	Revision     int64  `json:"revision"`
	UpdatedAt    string `json:"updatedAt"`
	Saved        bool   `json:"saved"`
}

// ComicProgressInput advances a comic position with a strictly increasing
// per-user, per-work revision so delayed writes cannot overwrite newer ones.
type ComicProgressInput struct {
	ChapterID    string `json:"chapterId"`
	PageID       string `json:"pageId"`
	Revision     int64  `json:"revision"`
	HistoryEpoch int64  `json:"historyEpoch,omitempty"`
}

// ComicProgressItemDTO is one visible comic reading-history entry.
type ComicProgressItemDTO struct {
	WorkID       string `json:"workId"`
	WorkTitle    string `json:"workTitle"`
	ChapterID    string `json:"chapterId"`
	ChapterTitle string `json:"chapterTitle"`
	ChapterIndex int    `json:"chapterIndex"`
	ChapterCount int    `json:"chapterCount"`
	PageID       string `json:"pageId"`
	GlobalIndex  int    `json:"globalIndex"`
	PageIndex    int    `json:"pageIndex"`
	TotalPages   int    `json:"totalPages"`
	Percent      int    `json:"percent"`
	Finished     bool   `json:"finished"`
	Revision     int64  `json:"revision"`
	UpdatedAt    string `json:"updatedAt"`
}

// ComicProgressListResult is the current user's visible reading history.
type ComicProgressListResult struct {
	Items      []ComicProgressItemDTO `json:"items"`
	Total      int                    `json:"total"`
	Page       int                    `json:"page"`
	PageSize   int                    `json:"pageSize"`
	TotalPages int                    `json:"totalPages"`
}

// VideoProgressDTO is the current user's saved position in one visible video
// episode. Saved is false when the episode has no progress row; Revision then
// carries the work's revision clock so the next write can advance it.
type VideoProgressDTO struct {
	WorkID     string `json:"workId"`
	ItemID     string `json:"itemId"`
	PositionMs int64  `json:"positionMs"`
	DurationMs int64  `json:"durationMs"`
	Percent    int    `json:"percent"`
	Finished   bool   `json:"finished"`
	Revision   int64  `json:"revision"`
	UpdatedAt  string `json:"updatedAt"`
	Saved      bool   `json:"saved"`
}

// VideoEpisodeDTO is one visible video item with the current user's progress.
type VideoEpisodeDTO struct {
	ItemID    string           `json:"itemId"`
	WorkID    string           `json:"workId"`
	FileName  string           `json:"fileName"`
	Order     int              `json:"order"`
	SizeBytes int64            `json:"sizeBytes"`
	Progress  VideoProgressDTO `json:"progress"`
}

// VideoWorkDTO is the ordered episode list and per-episode progress for one
// visible work that contains at least one video item.
type VideoWorkDTO struct {
	WorkID   string            `json:"workId"`
	Title    string            `json:"title"`
	Total    int               `json:"total"`
	Episodes []VideoEpisodeDTO `json:"episodes"`
}

// PendingVideoWrite carries one unacknowledged predecessor of a final save.
// Its revision and scope are derived from the enclosing operation.
type PendingVideoWrite struct {
	WriteID    string `json:"writeId"`
	ItemID     string `json:"itemId"`
	PositionMs int64  `json:"positionMs"`
	DurationMs int64  `json:"durationMs"`
}

// VideoProgressInput advances one episode's position with a strictly
// increasing per-user, per-work revision shared across episodes.
type VideoProgressInput struct {
	PositionMs   int64               `json:"positionMs"`
	DurationMs   int64               `json:"durationMs"`
	Revision     int64               `json:"revision"`
	HistoryEpoch int64               `json:"historyEpoch,omitempty"`
	WriteID      string              `json:"writeId,omitempty"`
	Pending      []PendingVideoWrite `json:"pending,omitempty"`
}

// VideoProgressItemDTO is one visible video watch-history entry.
type VideoProgressItemDTO struct {
	WorkID       string `json:"workId"`
	WorkTitle    string `json:"workTitle"`
	ItemID       string `json:"itemId"`
	FileName     string `json:"fileName"`
	Order        int    `json:"order"`
	EpisodeIndex int    `json:"episodeIndex"`
	EpisodeCount int    `json:"episodeCount"`
	PositionMs   int64  `json:"positionMs"`
	DurationMs   int64  `json:"durationMs"`
	Percent      int    `json:"percent"`
	Finished     bool   `json:"finished"`
	Revision     int64  `json:"revision"`
	UpdatedAt    string `json:"updatedAt"`
}

// VideoProgressListResult is the current user's visible video watch history.
type VideoProgressListResult struct {
	Items      []VideoProgressItemDTO `json:"items"`
	Total      int                    `json:"total"`
	Page       int                    `json:"page"`
	PageSize   int                    `json:"pageSize"`
	TotalPages int                    `json:"totalPages"`
}

// VideoListItemDTO is one visible local video file in the flat video grid.
// ItemID is the stable identifier derived from the manifest resource and the
// original relative path; it is unique across works and folders.
type VideoListItemDTO struct {
	Reason        string           `json:"reason,omitempty"`
	ItemID        string           `json:"itemId"`
	WorkID        string           `json:"workId"`
	WorkTitle     string           `json:"workTitle"`
	FileName      string           `json:"fileName"`
	Folder        string           `json:"folder"`
	Category      string           `json:"category"`
	TreeCategory  string           `json:"treeCategory"`
	Subject       *SubjectRef      `json:"subject,omitempty"`
	Series        *SeriesRef       `json:"series,omitempty"`
	SizeBytes     int64            `json:"sizeBytes"`
	Order         int              `json:"order"`
	EpisodeIndex  int              `json:"episodeIndex"`
	EpisodeCount  int              `json:"episodeCount"`
	DurationMs    int64            `json:"durationMs"`
	DurationState string           `json:"durationState"`
	Quality       string           `json:"quality"`
	Progress      VideoProgressDTO `json:"progress"`
	Likes         int              `json:"likes"`
	Dislikes      int              `json:"dislikes"`
	Reaction      string           `json:"reaction"`

	// Internal file signature and path used only to look up cached duration and
	// quality metadata. None of these fields are serialized; the stored path is
	// never carried in an HTTP response.
	mtimeNS int64
	inode   int64
	relPath string
}

// VideoListFacets are the category filters available for the current query.
type VideoListFacets struct {
	Categories     []FacetValue `json:"categories"`
	TreeCategories []FacetValue `json:"treeCategories"`
	Tags           []FacetValue `json:"tags"`
}

// VideoListResult is one page of visible local video files plus the exact
// total for the same filter. Every video file of every visible work appears
// exactly once, including mixed works and works with several folders.
type VideoListResult struct {
	Items      []VideoListItemDTO `json:"items"`
	Total      int                `json:"total"`
	Page       int                `json:"page"`
	PageSize   int                `json:"pageSize"`
	TotalPages int                `json:"totalPages"`
	TotalBytes int64              `json:"totalBytes"`
	Facets     VideoListFacets    `json:"facets"`
	UserID     int64              `json:"userId"`
}

// VideoItemMetaDTO is the on-demand duration and quality state of one visible
// video file. Quality is derived only from cached or newly probed dimensions
// and stays "unknown" when they are unavailable.
type VideoItemMetaDTO struct {
	WorkID        string `json:"workId"`
	ItemID        string `json:"itemId"`
	DurationMs    int64  `json:"durationMs"`
	DurationState string `json:"durationState"`
	Quality       string `json:"quality"`
}

// VideoPlaybackSourceDTO is one browser playback source for a stable video
// item. URLs always point back at this service; stored paths are never echoed.
type VideoPlaybackSourceDTO struct {
	ID             string  `json:"id"`
	Label          string  `json:"label"`
	Kind           string  `json:"kind"`
	Protocol       string  `json:"protocol"`
	Status         string  `json:"status"`
	URL            string  `json:"url"`
	ResolveURL     string  `json:"resolveUrl"`
	PrepareURL     string  `json:"prepareUrl"`
	MediaType      string  `json:"mediaType"`
	Message        string  `json:"message"`
	Strategy       string  `json:"strategy,omitempty"`
	StartSeconds   float64 `json:"startSeconds,omitempty"`
	DurationMs     int64   `json:"durationMs,omitempty"`
	SegmentSeconds int     `json:"segmentSeconds,omitempty"`
	CancelURL      string  `json:"cancelUrl,omitempty"`
}

// VideoPlaybackManifestDTO lists the original and compatibility sources for a
// visible video item.
type VideoPlaybackManifestDTO struct {
	WorkID     string                   `json:"workId"`
	ItemID     string                   `json:"itemId"`
	WorkTitle  string                   `json:"workTitle"`
	FileName   string                   `json:"fileName"`
	MediaType  string                   `json:"mediaType"`
	Sources    []VideoPlaybackSourceDTO `json:"sources"`
	Preferred  string                   `json:"preferred,omitempty"`
	Strategy   string                   `json:"strategy,omitempty"`
	DurationMs int64                    `json:"durationMs,omitempty"`
	ProbeState string                   `json:"probeState,omitempty"`
}

// WorkFavoriteDTO is the current user's favorite state for one visible work.
type WorkFavoriteDTO struct {
	WorkID       string `json:"workId"`
	WorkTitle    string `json:"workTitle"`
	WorkCategory string `json:"workCategory"`
	Favorited    bool   `json:"favorited"`
	CreatedAt    string `json:"createdAt,omitempty"`
}

// WorkFavoriteState is returned when a work favorite is removed.
type WorkFavoriteState struct {
	WorkID    string `json:"workId"`
	Favorited bool   `json:"favorited"`
}

// FavoriteItemDTO is one unified favorite entry: either a work-level favorite
// or a visible image favorite. Work favorites are stored as sentinel rows in
// v2_image_favorites so the existing image favorite source stays authoritative.
type FavoriteItemDTO struct {
	TargetType   string `json:"targetType"`
	WorkID       string `json:"workId"`
	WorkTitle    string `json:"workTitle"`
	WorkCategory string `json:"workCategory"`
	ItemID       string `json:"itemId,omitempty"`
	FileName     string `json:"fileName,omitempty"`
	Order        int    `json:"order"`
	CreatedAt    string `json:"createdAt"`
}

// FavoriteCounts are visible-only favorite totals for the current user.
type FavoriteCounts struct {
	All    int `json:"all"`
	Works  int `json:"works"`
	Images int `json:"images"`
}

// FavoriteListResult is the unified, paginated favorites list.
type FavoriteListResult struct {
	Items      []FavoriteItemDTO `json:"items"`
	Total      int               `json:"total"`
	Page       int               `json:"page"`
	PageSize   int               `json:"pageSize"`
	TotalPages int               `json:"totalPages"`
	Counts     FavoriteCounts    `json:"counts"`
}

// HistoryRecordInput records one activity for the current user. HistoryEpoch
// is optional for direct new activity; when set to an older epoch the write is
// ignored so cleared history cannot be recreated by an in-flight request.
type HistoryRecordInput struct {
	WorkID       string `json:"workId"`
	Kind         string `json:"kind"`
	ItemID       string `json:"itemId,omitempty"`
	HistoryEpoch int64  `json:"historyEpoch,omitempty"`
}

// HistoryRecordResult reports whether an activity was recorded and the current
// history epoch so a stale client can refresh before its next new action.
type HistoryRecordResult struct {
	Recorded     bool   `json:"recorded"`
	Stale        bool   `json:"stale"`
	HistoryEpoch int64  `json:"historyEpoch"`
	ActivityAt   string `json:"activityAt,omitempty"`
}

// HistoryItemDTO is one visible work activity. Kind is the latest explicit
// activity; comic/video progress are joined from the existing progress tables
// and remain available even after history is cleared.
type HistoryItemDTO struct {
	WorkID       string                `json:"workId"`
	WorkTitle    string                `json:"workTitle"`
	WorkCategory string                `json:"workCategory"`
	Kind         string                `json:"kind"`
	ItemID       string                `json:"itemId,omitempty"`
	FileName     string                `json:"fileName,omitempty"`
	ActivityAt   string                `json:"activityAt"`
	Comic        *ComicProgressItemDTO `json:"comic,omitempty"`
	Video        *VideoProgressItemDTO `json:"video,omitempty"`
}

// HistoryCounts are visible-only history totals by activity kind.
type HistoryCounts struct {
	All    int `json:"all"`
	Comic  int `json:"comic"`
	Video  int `json:"video"`
	Image  int `json:"image"`
	View   int `json:"view"`
	Browse int `json:"browse"`
}

// HistoryListResult is the unified, paginated activity history.
type HistoryListResult struct {
	Items        []HistoryItemDTO `json:"items"`
	Total        int              `json:"total"`
	Page         int              `json:"page"`
	PageSize     int              `json:"pageSize"`
	TotalPages   int              `json:"totalPages"`
	Counts       HistoryCounts    `json:"counts"`
	HistoryEpoch int64            `json:"historyEpoch"`
	ClearedAt    string           `json:"clearedAt"`
}

// HistoryClearResult reports how many of the current user's history rows were
// removed and the new epoch. Favorites and progress are never modified.
type HistoryClearResult struct {
	Cleared      int    `json:"cleared"`
	HistoryEpoch int64  `json:"historyEpoch"`
	ClearedAt    string `json:"clearedAt"`
}

// ContinueItemDTO is one unified continue-reading/watching entry derived
// directly from v2_comic_progress or v2_video_progress.
type ContinueItemDTO struct {
	Kind      string                `json:"kind"`
	WorkID    string                `json:"workId"`
	WorkTitle string                `json:"workTitle"`
	UpdatedAt string                `json:"updatedAt"`
	Comic     *ComicProgressItemDTO `json:"comic,omitempty"`
	Video     *VideoProgressItemDTO `json:"video,omitempty"`
}

// ContinueCounts are visible-only continue totals derived from progress.
type ContinueCounts struct {
	All   int `json:"all"`
	Comic int `json:"comic"`
	Video int `json:"video"`
}

// ContinueListResult is the unified, paginated continue list.
type ContinueListResult struct {
	Items      []ContinueItemDTO `json:"items"`
	Total      int               `json:"total"`
	Page       int               `json:"page"`
	PageSize   int               `json:"pageSize"`
	TotalPages int               `json:"totalPages"`
	Counts     ContinueCounts    `json:"counts"`
}

// UserSummaryFavorites are visible favorite counts for the current user.
type UserSummaryFavorites struct {
	Total  int `json:"total"`
	Works  int `json:"works"`
	Images int `json:"images"`
}

// UserSummaryHistory are visible history counts for the current user.
type UserSummaryHistory struct {
	Total  int `json:"total"`
	Comic  int `json:"comic"`
	Video  int `json:"video"`
	Image  int `json:"image"`
	View   int `json:"view"`
	Browse int `json:"browse"`
}

// UserSummaryContinue are visible continue counts derived from progress.
type UserSummaryContinue struct {
	Total int `json:"total"`
	Comic int `json:"comic"`
	Video int `json:"video"`
}

// UserSummaryDTO feeds navigation counts and history epoch synchronization.
// Every count is filtered by strict admission for the current user.
type UserSummaryDTO struct {
	Favorites    UserSummaryFavorites `json:"favorites"`
	History      UserSummaryHistory   `json:"history"`
	Continue     UserSummaryContinue  `json:"continue"`
	HistoryEpoch int64                `json:"historyEpoch"`
	ClearedAt    string               `json:"clearedAt"`
}

// HomeRuleDTO explains the deterministic rule used for the V2 home page.
// The home page has no editorial configuration table, so the response states
// explicitly that its picks are rule-generated rather than human-curated.
type HomeRuleDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Editorial   bool   `json:"editorial"`
}

// HomeStatsDTO contains visible-only library totals for the home hero.
type HomeStatsDTO struct {
	Works int   `json:"works"`
	Items int   `json:"items"`
	Bytes int64 `json:"bytes"`
}

// HomeWorkProgressDTO is the current user's resume state for one recommended
// work. It reuses the comic/video progress source of truth without exposing
// hidden works or paths.
type HomeWorkProgressDTO struct {
	Kind         string `json:"kind"`
	Percent      int    `json:"percent"`
	Finished     bool   `json:"finished"`
	UpdatedAt    string `json:"updatedAt"`
	ChapterTitle string `json:"chapterTitle,omitempty"`
	ChapterIndex int    `json:"chapterIndex,omitempty"`
	ChapterCount int    `json:"chapterCount,omitempty"`
	GlobalIndex  int    `json:"globalIndex,omitempty"`
	TotalPages   int    `json:"totalPages,omitempty"`
	ItemID       string `json:"itemId,omitempty"`
	PositionMs   int64  `json:"positionMs,omitempty"`
	DurationMs   int64  `json:"durationMs,omitempty"`
	EpisodeIndex int    `json:"episodeIndex,omitempty"`
	EpisodeCount int    `json:"episodeCount,omitempty"`
}

// HomeWorkDTO is one recommended visible work with the current user's
// favorite and resume state resolved in the same response, so the home page
// never needs per-card metadata requests.
type HomeWorkDTO struct {
	WorkSummary
	Favorited bool                 `json:"favorited"`
	Progress  *HomeWorkProgressDTO `json:"progress,omitempty"`
}

// HomeDTO is the V2 home payload. Features, posters and rulePicks are
// disjoint deterministic rule selections; continue is the current user's two
// newest visible comic/video progress entries. UserID lets the client detect
// an account change before rendering another user's personal state.
type HomeDTO struct {
	UserID         int64             `json:"userId"`
	Rule           HomeRuleDTO       `json:"rule"`
	Stats          HomeStatsDTO      `json:"stats"`
	Features       []HomeWorkDTO     `json:"features"`
	Posters        []HomeWorkDTO     `json:"posters"`
	RulePicks      []HomeWorkDTO     `json:"rulePicks"`
	Continue       []ContinueItemDTO `json:"continue"`
	ContinueCounts ContinueCounts    `json:"continueCounts"`
}
