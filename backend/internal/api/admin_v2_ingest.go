package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync/atomic"

	"github.com/nianzhibai/91/backend/internal/auth"
	"github.com/nianzhibai/91/backend/internal/v2"
)

// Keyword feed tokens are process-local. Expire their frozen membership
// when an administrator changes the labels used to select videos.
var folderRevision atomic.Uint64

func (a *AdminServer) handleAdminV2Ingest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	store, ok := a.v2Admin(w, r)
	if !ok {
		return
	}
	var request v2.IngestRequest
	if !decodeAdminV2JSON(w, r, &request) {
		return
	}
	isolated := a.GetIsolatedPreview == nil || a.GetIsolatedPreview()
	id, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		writeErr(w, r, http.StatusUnauthorized, errors.New("请重新登录"))
		return
	}
	result, err := store.Ingest(r.Context(), a.V2IngestRoot, isolated, strconv.FormatInt(id, 10), request)
	switch {
	case err == nil:
		if result.LabelChanges > 0 {
			folderRevision.Add(1)
		}
		writeJSON(w, http.StatusOK, result)
	case errors.Is(err, v2.ErrIngestBusy), errors.Is(err, v2.ErrIngestStale):
		writeErr(w, r, http.StatusConflict, err)
	case errors.Is(err, v2.ErrInvalidParam), errors.Is(err, v2.ErrIngestLimit):
		writeErr(w, r, http.StatusBadRequest, err)
	case errors.Is(err, v2.ErrIngestUnavailable):
		writeErr(w, r, http.StatusServiceUnavailable, err)
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, r, http.StatusGatewayTimeout, errors.New("目录操作超时，请缩小范围后重新试扫"))
	default:
		writeErr(w, r, http.StatusServiceUnavailable, errors.New("目录或数据库不可访问，请检查挂载与权限后重新试扫"))
	}
}
