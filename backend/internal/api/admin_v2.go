package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/nianzhibai/91/backend/internal/auth"
	"github.com/nianzhibai/91/backend/internal/v2"
)

func (a *AdminServer) v2Admin(w http.ResponseWriter, r *http.Request) (*v2.AdminStore, bool) {
	if a == nil || a.V2Admin == nil {
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("v2 media library management is not configured"))
		return nil, false
	}
	return a.V2Admin, true
}

// adminActor resolves a human-readable audit actor from the authenticated
// admin session without exposing credentials or session tokens.
func (a *AdminServer) adminActor(ctx context.Context) string {
	userID, ok := auth.UserIDFromContext(ctx)
	if !ok {
		return ""
	}
	if a.Catalog != nil {
		if user, err := a.Catalog.GetUserByID(ctx, userID); err == nil && user != nil && strings.TrimSpace(user.Username) != "" {
			return user.Username
		}
	}
	return fmt.Sprintf("admin#%d", userID)
}

func decodeAdminV2JSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			writeErr(w, r, http.StatusBadRequest, errors.New("请求体不能为空"))
			return false
		}
		writeErr(w, r, http.StatusBadRequest, errors.New("请求体格式无效"))
		return false
	}
	return true
}

func decodeAdminV2OptionalJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, r, http.StatusBadRequest, errors.New("请求体格式无效"))
		return false
	}
	return true
}

func parseAdminV2Page(q url.Values) (int, int, error) {
	page, err := parseQueryInt(q, "page", 1)
	if err != nil {
		return 0, 0, err
	}
	pageSize, err := parseQueryInt(q, "pageSize", 20)
	if err != nil {
		return 0, 0, err
	}
	return page, pageSize, nil
}

func parseAdminV2RunID(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(chi.URLParam(r, "runId"))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%w: 扫描记录 ID 无效", v2.ErrInvalidParam)
	}
	return id, nil
}

// ---------------------------------------------------------------------------
// Overview
// ---------------------------------------------------------------------------

func (a *AdminServer) handleAdminV2Overview(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.Overview(r.Context())
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// ---------------------------------------------------------------------------
// Works
// ---------------------------------------------------------------------------

func (a *AdminServer) handleAdminV2Works(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseAdminV2Page(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListAdminWorks(r.Context(), v2.AdminWorkListParams{
		Query: q.Get("q"), Category: q.Get("category"), TreeCategory: q.Get("treeCategory"),
		SubjectID: q.Get("subjectId"), SeriesID: q.Get("seriesId"), CollectionID: q.Get("collectionId"),
		NotInCollection: q.Get("notInCollection"), Edited: q.Get("edited"), Sort: q.Get("sort"),
		Page: page, PageSize: pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2WorkDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.GetAdminWork(r.Context(), chi.URLParam(r, "workId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2UpdateWork(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var body v2.AdminWorkUpdate
	if !decodeAdminV2JSON(w, r, &body) {
		return
	}
	result, err := store.UpdateAdminWork(r.Context(), chi.URLParam(r, "workId"), body, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2SetWorkCover(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var body struct {
		ItemID string `json:"itemId"`
	}
	if !decodeAdminV2JSON(w, r, &body) {
		return
	}
	result, err := store.SetAdminWorkCover(r.Context(), chi.URLParam(r, "workId"), body.ItemID, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2ClearWorkCover(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.SetAdminWorkCover(r.Context(), chi.URLParam(r, "workId"), "", a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2ResetWork(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.ResetAdminWorkOverrides(r.Context(), chi.URLParam(r, "workId"), a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2WorkItems(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseAdminV2Page(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListAdminWorkItems(r.Context(), chi.URLParam(r, "workId"), q.Get("mediaType"), q.Get("q"), q.Get("sort"), page, pageSize)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// ---------------------------------------------------------------------------
// Collections
// ---------------------------------------------------------------------------

func (a *AdminServer) handleAdminV2Collections(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseAdminV2Page(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListAdminCollections(r.Context(), v2.AdminCollectionListParams{
		Query: q.Get("q"), Kind: q.Get("kind"), Category: q.Get("category"),
		TreeCategory: q.Get("treeCategory"), Edited: q.Get("edited"), Sort: q.Get("sort"),
		Page: page, PageSize: pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2CollectionDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.GetAdminCollection(r.Context(), chi.URLParam(r, "collectionId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2UpdateCollection(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var body v2.AdminCollectionUpdate
	if !decodeAdminV2JSON(w, r, &body) {
		return
	}
	result, err := store.UpdateAdminCollection(r.Context(), chi.URLParam(r, "collectionId"), body, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2ResetCollection(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	// Resetting fields restores base field values while keeping any manual
	// member ordering intact.
	body := v2.AdminCollectionUpdate{ResetFields: []string{"title", "category", "treeCategory"}}
	result, err := store.UpdateAdminCollection(r.Context(), chi.URLParam(r, "collectionId"), body, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2SetCollectionMembers(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var body v2.AdminCollectionMembersUpdate
	if !decodeAdminV2JSON(w, r, &body) {
		return
	}
	if body.WorkIDs == nil {
		writeErr(w, r, http.StatusBadRequest, errors.New("workIds 不能为空"))
		return
	}
	result, err := store.SetAdminCollectionMembers(r.Context(), chi.URLParam(r, "collectionId"), body.WorkIDs, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2ResetCollectionMembers(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.ResetAdminCollectionMembers(r.Context(), chi.URLParam(r, "collectionId"), a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// ---------------------------------------------------------------------------
// Subjects and series options
// ---------------------------------------------------------------------------

func (a *AdminServer) handleAdminV2Subjects(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseAdminV2Page(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListAdminSubjects(r.Context(), v2.AdminSubjectListParams{
		Query: q.Get("q"), Type: q.Get("type"), TopLevelTag: q.Get("topLevelTag"),
		Edited: q.Get("edited"), Sort: q.Get("sort"), Page: page, PageSize: pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2CreateSubject(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var body v2.AdminSubjectInput
	if !decodeAdminV2JSON(w, r, &body) {
		return
	}
	result, err := store.CreateAdminSubject(r.Context(), body, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (a *AdminServer) handleAdminV2SubjectDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.GetAdminSubject(r.Context(), chi.URLParam(r, "subjectId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2UpdateSubject(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var body v2.AdminSubjectUpdate
	if !decodeAdminV2JSON(w, r, &body) {
		return
	}
	result, err := store.UpdateAdminSubject(r.Context(), chi.URLParam(r, "subjectId"), body, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2SeriesOptions(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	items, err := store.ListAdminSeries(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// ---------------------------------------------------------------------------
// Scans
// ---------------------------------------------------------------------------

func (a *AdminServer) handleAdminV2StartScan(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if !decodeAdminV2OptionalJSON(w, r, &body) {
		return
	}
	result, err := store.StartAdminScan(r.Context(), body.Mode, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (a *AdminServer) handleAdminV2Scans(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseAdminV2Page(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListAdminScans(r.Context(), page, pageSize)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2LatestScan(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.LatestAdminScan(r.Context())
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	if result == nil {
		writeJSON(w, http.StatusOK, map[string]any{"scan": nil})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2ScanDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	runID, err := parseAdminV2RunID(r)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.GetAdminScan(r.Context(), runID)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// ---------------------------------------------------------------------------
// Anomalies
// ---------------------------------------------------------------------------

func (a *AdminServer) handleAdminV2Anomalies(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	page, pageSize, err := parseAdminV2Page(q)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	result, err := store.ListAdminAnomalies(r.Context(), v2.AdminAnomalyListParams{
		Status: q.Get("status"), Kind: q.Get("kind"), WorkID: q.Get("workId"),
		CollectionID: q.Get("collectionId"), Query: q.Get("q"), Sort: q.Get("sort"),
		Page: page, PageSize: pageSize,
	})
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2AnomalyDetail(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.GetAdminAnomaly(r.Context(), chi.URLParam(r, "anomalyId"))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2RecheckAnomaly(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.RecheckAdminAnomaly(r.Context(), chi.URLParam(r, "anomalyId"), a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2IgnoreAnomaly(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	if !decodeAdminV2OptionalJSON(w, r, &body) {
		return
	}
	result, err := store.IgnoreAdminAnomaly(r.Context(), chi.URLParam(r, "anomalyId"), body.Note, a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleAdminV2ReopenAnomaly(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	result, err := store.ReopenAdminAnomaly(r.Context(), chi.URLParam(r, "anomalyId"), a.adminActor(r.Context()))
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *AdminServer) handleQualityBatch(w http.ResponseWriter, r *http.Request) {
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, err := parseQueryInt(q, "limit", 12)
	if err != nil {
		writeV2Error(w, r, v2.ErrInvalidParam)
		return
	}
	result, err := store.CheckQuality(r.Context(), q.Get("after"), limit, q.Get("compare") == "1")
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
func DuplicateSpaceAvailable(dir string) bool {
	stats, err := localDiskStats(dir)
	return err == nil && stats.AvailableBytes >= (1<<30)+(16<<20)
}
func (a *AdminServer) handleDuplicates(w http.ResponseWriter, r *http.Request) {
	if a.GetIsolatedPreview == nil || a.GetIsolatedPreview() {
		http.NotFound(w, r)
		return
	}
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var in v2.DuplicateRequest
	if !decodeAdminV2JSON(w, r, &in) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	out, err := store.Duplicates(r.Context(), in)
	if err != nil {
		writeV2Error(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
