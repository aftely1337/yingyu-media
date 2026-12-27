package api

import (
	_ "embed"
	"net/http"
	"regexp"
	"strings"
)

// One method/path policy for the application and the preview entry proxy.
// Keep the patterns compatible with both Go regexp and nginx PCRE.
//
//go:embed isolated_preview.routes
var previewRoutes string

var previewAllowed = compilePreviewRoutes()

func compilePreviewRoutes() *regexp.Regexp {
	var rules []string
	for line := range strings.Lines(previewRoutes) {
		methods, path, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || !strings.HasPrefix(path, "/") {
			panic("invalid isolated preview route")
		}
		rules = append(rules, "(?:"+methods+") "+path)
	}
	return regexp.MustCompile("^(?:" + strings.Join(rules, "|") + ")$")
}

// IsolatedPreviewPolicy precedes CORS, auth, media handlers and SPA fallback.
// Match the original spelling so escaped separators cannot change routing.
func IsolatedPreviewPolicy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !previewAllowed.MatchString(r.Method + " " + r.URL.EscapedPath()) {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusForbidden, map[string]string{"code": "preview_policy", "error": "隔离预览未开放此操作"})
			return
		}
		next.ServeHTTP(w, r)
	})
}
