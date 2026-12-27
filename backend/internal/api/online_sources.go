package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/nianzhibai/91/backend/internal/onlinesource"
)

const (
	maxOnlineSourceSearchFilters   = 32
	maxOnlineSourceFilterKeySize   = 64
	maxOnlineSourceFilterValueSize = 256
)

// OnlineSourceDTO describes one configured source for the source picker.
type OnlineSourceDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// OnlineCategoryDTO is one browse entry on a source home screen.
type OnlineCategoryDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type OnlineSearchFilterOptionDTO struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type OnlineSearchFilterDTO struct {
	Key     string                         `json:"key"`
	Label   string                         `json:"label"`
	Type    string                         `json:"type"`
	Options *[]OnlineSearchFilterOptionDTO `json:"options,omitempty"`
	Value   *string                        `json:"value,omitempty"`
}

// OnlineAuthorDTO identifies a source-owned author directory. Sources that do
// not expose authors simply omit this optional field.
type OnlineAuthorDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// OnlineItemDTO is one card in a category or search result.
type OnlineItemDTO struct {
	ID               string           `json:"id"`
	Title            string           `json:"title"`
	Cover            string           `json:"cover,omitempty"`
	PreviewSrc       string           `json:"previewSrc,omitempty"`
	DurationSeconds  int              `json:"durationSeconds,omitempty"`
	Badges           []string         `json:"badges,omitempty"`
	Remark           string           `json:"remark,omitempty"`
	Author           *OnlineAuthorDTO `json:"author,omitempty"`
	DownloadedCount  int              `json:"downloadedCount,omitempty"`
	DownloadingCount int              `json:"downloadingCount,omitempty"`
	DownloadedHref   string           `json:"downloadedHref,omitempty"`
}

// OnlineListDTO is a paged category or search response.
type OnlineListDTO struct {
	Page      int `json:"page"`
	PageCount int `json:"pageCount"`
	// False means PageCount is a lower bound, not a known total.
	PageCountExact *bool `json:"pageCountExact,omitempty"`
	// HasMore tells whether a page follows the one that was served. A
	// source that does not report it leaves the field out, and the reader
	// falls back to the page count.
	HasMore        *bool                    `json:"hasMore,omitempty"`
	SearchProgress *OnlineSearchProgressDTO `json:"searchProgress,omitempty"`
	SearchCatalog  *OnlineSearchCatalogDTO  `json:"searchCatalog,omitempty"`
	Items          []OnlineItemDTO          `json:"items"`
}

// OnlineSearchCatalogDTO describes a durable local catalog, not pending results.
type OnlineSearchCatalogDTO struct {
	CoverageComplete  bool                          `json:"coverageComplete"`
	MaintenanceNeeded bool                          `json:"maintenanceNeeded"`
	IndexedItems      int                           `json:"indexedItems"`
	Boards            []OnlineSearchCatalogBoardDTO `json:"boards"`
}

type OnlineSearchCatalogBoardDTO struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	IndexedPages int     `json:"indexedPages"`
	TotalPages   int     `json:"totalPages"`
	Complete     bool    `json:"complete"`
	CheckedAt    float64 `json:"checkedAt"`
	ReviewedAt   float64 `json:"reviewedAt"`
	Phase        string  `json:"phase"`
	NextPage     int     `json:"nextPage"`
	Error        string  `json:"error"`
}

// OnlineSearchProgressDTO marks a requested page that is still being searched.
type OnlineSearchProgressDTO struct {
	ScannedPages int `json:"scannedPages"`
	TotalPages   int `json:"totalPages,omitempty"`
}

// OnlineEpisodeDTO is one playable entry inside a line.
type OnlineEpisodeDTO struct {
	ID       string                    `json:"id"`
	Name     string                    `json:"name"`
	Download *OnlineEpisodeDownloadDTO `json:"download,omitempty"`
}

type OnlineEpisodeDownloadDTO struct {
	State     string `json:"state"`
	VideoHref string `json:"videoHref,omitempty"`
}

// OnlineLineDTO groups episodes the way the source presents them.
type OnlineLineDTO struct {
	Name     string             `json:"name"`
	Episodes []OnlineEpisodeDTO `json:"episodes"`
}

// OnlineContentRunDTO is plain article text with an optional source-owned link.
type OnlineContentRunDTO struct {
	Text   string `json:"text"`
	PostID string `json:"postId,omitempty"`
	URL    string `json:"url,omitempty"`
}

// OnlineContentBlockDTO preserves the order of a source's article content.
type OnlineContentBlockDTO struct {
	Type      string                `json:"type"`
	Runs      []OnlineContentRunDTO `json:"runs,omitempty"`
	URL       string                `json:"url,omitempty"`
	Alt       string                `json:"alt,omitempty"`
	PostID    string                `json:"postId,omitempty"`
	EpisodeID string                `json:"episodeId,omitempty"`
}

// OnlineDetailDTO is the detail screen payload.
type OnlineDetailDTO struct {
	ID              string                   `json:"id"`
	Title           string                   `json:"title"`
	Cover           string                   `json:"cover,omitempty"`
	Description     string                   `json:"description,omitempty"`
	OriginURL       string                   `json:"originUrl,omitempty"`
	Author          *OnlineAuthorDTO         `json:"author,omitempty"`
	Groups          []OnlineLineDTO          `json:"groups"`
	ContentBlocks   *[]OnlineContentBlockDTO `json:"contentBlocks,omitempty"`
	Recommendations []OnlineItemDTO          `json:"recommendations,omitempty"`
	Similar         []OnlineItemDTO          `json:"similar,omitempty"`
}

// OnlinePlayDTO is the resolved playback target. The URL always points back at
// this server so upstream credentials never reach the browser.
type OnlinePlayDTO struct {
	SourceID  string `json:"sourceId"`
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expiresAt"`
	Title     string `json:"title,omitempty"`
	// DownloadURL 预留给「下载到 91」，未实现时为空。
	DownloadURL string `json:"downloadUrl,omitempty"`
}

// handleListOnlineSources returns the mounted sources. It never fails when
// none are configured: the frontend hides the entry point instead.
func (s *Server) handleListOnlineSources(w http.ResponseWriter, r *http.Request) {
	out := make([]OnlineSourceDTO, 0)
	for _, source := range s.OnlineSources.Sources() {
		out = append(out, OnlineSourceDTO{ID: source.ID(), Name: source.Name()})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"sources": out})
}

// handleOnlineSourceHome returns the category list for one source.
func (s *Server) handleOnlineSourceHome(w http.ResponseWriter, r *http.Request) {
	source, ok := s.onlineSource(w, r)
	if !ok {
		return
	}
	raw, err := source.Call(s.onlineSourceOwnerContext(r), "home", map[string]any{})
	if err != nil {
		writeOnlineSourceError(w, r, err)
		return
	}
	var payload struct {
		Categories    []OnlineCategoryDTO      `json:"categories"`
		SearchFilters *[]OnlineSearchFilterDTO `json:"searchFilters,omitempty"`
		AuthorLookup  *bool                    `json:"authorLookup,omitempty"`
		SearchEnabled *bool                    `json:"searchEnabled,omitempty"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeErr(w, r, http.StatusBadGateway, errors.New("在线源返回的分类数据无法解析"))
		return
	}
	if payload.Categories == nil {
		payload.Categories = []OnlineCategoryDTO{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, payload)
}

// handleOnlineSourceList serves both `category` and `search`.
func (s *Server) handleOnlineSourceList(w http.ResponseWriter, r *http.Request) {
	source, ok := s.onlineSource(w, r)
	if !ok {
		return
	}
	action := strings.TrimSpace(chi.URLParam(r, "action"))
	params := map[string]any{}

	switch action {
	case "category":
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			writeErr(w, r, http.StatusBadRequest, errors.New("缺少分类 id"))
			return
		}
		params["id"] = id
	case "author":
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			writeErr(w, r, http.StatusBadRequest, errors.New("缺少作者 id"))
			return
		}
		params["id"] = id
	case "search":
		keyword := strings.TrimSpace(r.URL.Query().Get("wd"))
		if keyword == "" {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, OnlineListDTO{Page: 1, PageCount: 1, Items: []OnlineItemDTO{}})
			return
		}
		params["wd"] = keyword
		filters, err := onlineSourceSearchFilters(r)
		if err != nil {
			writeErr(w, r, http.StatusBadRequest, err)
			return
		}
		if len(filters) > 0 {
			params["filters"] = filters
		}
		// A normal catalog search is local-only; maintenance is opt-in.
		params["refresh"] = r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	default:
		writeErr(w, r, http.StatusNotFound, errors.New("未知的在线源动作"))
		return
	}
	params["page"] = pageParam(r)

	raw, err := source.Call(s.onlineSourceOwnerContext(r), action, params)
	if err != nil {
		writeOnlineSourceError(w, r, err)
		return
	}
	var payload OnlineListDTO
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeErr(w, r, http.StatusBadGateway, errors.New("在线源返回的列表数据无法解析"))
		return
	}
	if payload.Items == nil {
		payload.Items = []OnlineItemDTO{}
	}
	if payload.Page <= 0 {
		payload.Page = 1
	}
	if payload.PageCount <= 0 {
		// A source that does not report a page count is assumed to have the
		// page it served, so the reader is not told that the list ends here.
		payload.PageCount = payload.Page
	}
	resetOnlineDownloadMarkers(payload.Items)
	itemIDs := onlineItemIDs(payload.Items)
	downloads, err := s.onlineDownloadIndex(r.Context(), source.ID(), itemIDs)
	if err != nil {
		writeServiceUnavailable(w, r, "load online source downloads", err)
		return
	}
	markOnlineItems(payload.Items, downloads)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, payload)
}

// handleOnlineSourceDetail returns the detail screen payload.
func (s *Server) handleOnlineSourceDetail(w http.ResponseWriter, r *http.Request) {
	source, ok := s.onlineSource(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("缺少详情 id"))
		return
	}
	raw, err := source.Call(s.onlineSourceOwnerContext(r), "detail", map[string]any{"id": id})
	if err != nil {
		writeOnlineSourceError(w, r, err)
		return
	}
	var payload OnlineDetailDTO
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeErr(w, r, http.StatusBadGateway, errors.New("在线源返回的详情数据无法解析"))
		return
	}
	if err := s.decorateOnlineDetail(r.Context(), source.ID(), &payload); err != nil {
		writeServiceUnavailable(w, r, "load online source downloads", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) decorateOnlineDetail(ctx context.Context, sourceID string, payload *OnlineDetailDTO) error {
	if payload.Groups == nil {
		payload.Groups = []OnlineLineDTO{}
	}
	resetOnlineDownloadMarkers(payload.Recommendations)
	resetOnlineDownloadMarkers(payload.Similar)
	for i := range payload.Groups {
		for j := range payload.Groups[i].Episodes {
			payload.Groups[i].Episodes[j].Download = nil
		}
	}
	itemIDs := append(onlineItemIDs(payload.Recommendations), onlineItemIDs(payload.Similar)...)
	itemIDs = append(itemIDs, payload.ID)
	downloads, err := s.onlineDownloadIndex(ctx, sourceID, itemIDs)
	if err != nil {
		return err
	}
	markOnlineItems(payload.Recommendations, downloads)
	markOnlineItems(payload.Similar, downloads)
	for i := range payload.Groups {
		for j := range payload.Groups[i].Episodes {
			episode := &payload.Groups[i].Episodes[j]
			if marker, ok := downloads[payload.ID][episode.ID]; ok {
				copy := marker
				episode.Download = &copy
			}
		}
	}
	return nil
}

func onlineItemIDs(items []OnlineItemDTO) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if item.ID != "" {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func (s *Server) onlineDownloadIndex(ctx context.Context, sourceID string, itemIDs []string) (map[string]map[string]OnlineEpisodeDownloadDTO, error) {
	index := make(map[string]map[string]OnlineEpisodeDownloadDTO)
	if s.Catalog == nil || len(itemIDs) == 0 {
		return index, nil
	}
	states, err := s.Catalog.ListOnlineDownloadStates(ctx, sourceID, itemIDs)
	if err != nil {
		return nil, err
	}
	for _, state := range states {
		episodes := index[state.ItemID]
		if episodes == nil {
			episodes = make(map[string]OnlineEpisodeDownloadDTO)
			index[state.ItemID] = episodes
		}
		if state.VideoID != "" {
			association, ok := s.resolveOnlineLocalAssociation(ctx, state.VideoID)
			if !ok {
				continue
			}
			episodes[state.EpisodeID] = OnlineEpisodeDownloadDTO{
				State: "downloaded", VideoHref: association.Href,
			}
		} else if state.JobID != "" && episodes[state.EpisodeID].State != "downloaded" {
			episodes[state.EpisodeID] = OnlineEpisodeDownloadDTO{State: "downloading"}
		}
	}
	return index, nil
}

func resetOnlineDownloadMarkers(items []OnlineItemDTO) {
	for i := range items {
		items[i].DownloadedCount = 0
		items[i].DownloadingCount = 0
		items[i].DownloadedHref = ""
	}
}

func markOnlineItems(items []OnlineItemDTO, downloads map[string]map[string]OnlineEpisodeDownloadDTO) {
	for i := range items {
		markers := downloads[items[i].ID]
		episodeIDs := make([]string, 0, len(markers))
		for episodeID := range markers {
			episodeIDs = append(episodeIDs, episodeID)
		}
		sort.Strings(episodeIDs)
		for _, episodeID := range episodeIDs {
			marker := markers[episodeID]
			switch marker.State {
			case "downloaded":
				items[i].DownloadedCount++
				if items[i].DownloadedHref == "" && marker.VideoHref != "" {
					items[i].DownloadedHref = marker.VideoHref
				}
			case "downloading":
				items[i].DownloadingCount++
			}
		}
	}
}

// handleOnlineSourceImage resolves one source-owned image. The source script
// returns decoded image bytes for an ordinary same-origin <img> request.
func (s *Server) handleOnlineSourceImage(w http.ResponseWriter, r *http.Request) {
	source, ok := s.onlineSource(w, r)
	if !ok {
		return
	}
	target, err := decodeTarget(r.URL.Query().Get("u"))
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, errors.New("图片地址无效"))
		return
	}
	raw, err := source.Call(r.Context(), "image", map[string]any{"url": target})
	if err != nil {
		writeOnlineSourceError(w, r, err)
		return
	}
	var payload struct {
		ContentType string `json:"contentType"`
		Body        string `json:"body"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeErr(w, r, http.StatusBadGateway, errors.New("在线源返回的图片数据无法解析"))
		return
	}
	body, err := base64.StdEncoding.DecodeString(payload.Body)
	if err != nil || len(body) == 0 {
		writeErr(w, r, http.StatusBadGateway, errors.New("在线源返回的图片内容无效"))
		return
	}
	contentType := strings.TrimSpace(payload.ContentType)
	if !strings.HasPrefix(contentType, "image/") {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// handleOnlineSourcePlay resolves one episode into a relay session.
func (s *Server) handleOnlineSourcePlay(w http.ResponseWriter, r *http.Request) {
	source, ok := s.onlineSource(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("缺少播放 id"))
		return
	}
	result, err := source.ResolvePlay(s.onlineSourceOwnerContext(r), id)
	if err != nil {
		writeOnlineSourceError(w, r, err)
		return
	}
	owner := currentSessionUserID(r.Context(), s.Catalog, r)
	session, err := s.OnlineSessions.PutForOwner(source.ID(), owner, result)
	if err != nil {
		writeErr(w, r, http.StatusBadGateway, err)
		return
	}

	redirect := s.OnlineRelay.DirectURL(session)
	if session.Kind == "hls" {
		redirect = s.OnlineRelay.ManifestURL(session)
	}
	payload := OnlinePlayDTO{
		SourceID:  source.ID(),
		SessionID: session.ID,
		Kind:      session.Kind,
		URL:       redirect,
		ExpiresAt: session.ExpiresAt.Unix(),
		Title:     result.Title,
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, payload)
}

// handleOnlineSourceManifest serves a rewritten HLS playlist.
func (s *Server) handleOnlineSourceManifest(w http.ResponseWriter, r *http.Request) {
	session, ok := s.onlineSession(w, r)
	if !ok {
		return
	}
	s.OnlineRelay.ServeManifest(w, r, session)
}

// handleOnlineSourceMedia proxies segments, AES keys and whole files.
func (s *Server) handleOnlineSourceMedia(w http.ResponseWriter, r *http.Request) {
	session, ok := s.onlineSession(w, r)
	if !ok {
		return
	}
	target, err := decodeTarget(r.URL.Query().Get("u"))
	if err != nil {
		writeErr(w, r, http.StatusBadRequest, errors.New("媒体地址无效"))
		return
	}
	s.OnlineRelay.ServeMedia(w, r, session, target, r.URL.Query().Get("s"))
}

func (s *Server) onlineSourceOwnerContext(r *http.Request) context.Context {
	return onlinesource.WithOwner(r.Context(), currentSessionUserID(r.Context(), s.Catalog, r))
}

func (s *Server) onlineSource(w http.ResponseWriter, r *http.Request) (*onlinesource.Source, bool) {
	if s.OnlineSources == nil || s.OnlineSources.Len() == 0 {
		writeErr(w, r, http.StatusNotFound, errors.New("没有配置在线源"))
		return nil, false
	}
	id := strings.TrimSpace(chi.URLParam(r, "sourceID"))
	source, ok := s.OnlineSources.Get(id)
	if !ok {
		writeErr(w, r, http.StatusNotFound, errors.New("在线源不存在"))
		return nil, false
	}
	return source, true
}

func (s *Server) onlineSession(w http.ResponseWriter, r *http.Request) (*onlinesource.Session, bool) {
	if s.OnlineSessions == nil {
		writeErr(w, r, http.StatusNotFound, errors.New("在线源会话不可用"))
		return nil, false
	}
	id := strings.TrimSpace(r.URL.Query().Get("session"))
	if id == "" {
		writeErr(w, r, http.StatusBadRequest, errors.New("缺少会话 id"))
		return nil, false
	}
	session, ok := s.OnlineSessions.Get(id)
	if !ok {
		writeErr(w, r, http.StatusGone, errors.New("播放会话已过期，请重新播放"))
		return nil, false
	}
	if session.Owner != currentSessionUserID(r.Context(), s.Catalog, r) {
		writeErr(w, r, http.StatusNotFound, errors.New("播放会话不存在或已过期"))
		return nil, false
	}
	if s.OnlineSources == nil {
		writeErr(w, r, http.StatusNotFound, errors.New("在线源不存在"))
		return nil, false
	}
	if _, enabled := s.OnlineSources.Get(session.SourceID); !enabled {
		writeErr(w, r, http.StatusNotFound, errors.New("在线源不存在"))
		return nil, false
	}
	if sourceID := strings.TrimSpace(chi.URLParam(r, "sourceID")); sourceID != "" && sourceID != session.SourceID {
		writeErr(w, r, http.StatusNotFound, errors.New("播放会话不属于该在线源"))
		return nil, false
	}
	return session, true
}

func writeOnlineSourceError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusBadGateway
	if errors.Is(err, context.Canceled) {
		status = http.StatusRequestTimeout
	}
	writeErr(w, r, status, err)
}

func pageParam(r *http.Request) int {
	value, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	if err != nil || value < 1 {
		return 1
	}
	return value
}

func onlineSourceSearchFilters(r *http.Request) (map[string]string, error) {
	filters := map[string]string{}
	for name, values := range r.URL.Query() {
		if !strings.HasPrefix(name, "f.") {
			continue
		}
		key := strings.TrimPrefix(name, "f.")
		if key == "" || len(key) > maxOnlineSourceFilterKeySize {
			return nil, errors.New("搜索筛选参数无效")
		}
		if len(filters) >= maxOnlineSourceSearchFilters || len(values) != 1 || len(values[0]) > maxOnlineSourceFilterValueSize {
			return nil, errors.New("搜索筛选参数无效")
		}
		filters[key] = values[0]
	}
	return filters, nil
}

func decodeTarget(encoded string) (string, error) {
	if strings.TrimSpace(encoded) == "" {
		return "", errors.New("empty target")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	target := strings.TrimSpace(string(decoded))
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		return "", errors.New("unsupported scheme")
	}
	return target, nil
}
