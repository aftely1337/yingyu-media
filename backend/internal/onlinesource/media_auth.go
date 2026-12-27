package onlinesource

import (
	"errors"
	"net/url"
	"path"
	"strings"
)

// MediaAuth applies source-owned query credentials only within one media tree.
type MediaAuth struct {
	Origin     string            `json:"origin"`
	PathPrefix string            `json:"path_prefix"`
	Query      map[string]string `json:"query"`
}

func validateMediaAuth(auth *MediaAuth, target *url.URL, kind string) (*MediaAuth, error) {
	if auth == nil {
		return nil, nil
	}
	invalid := errors.New("在线源媒体鉴权范围无效")
	origin, err := url.Parse(auth.Origin)
	if err != nil || validateRelayURL(origin) != nil || origin.RawQuery != "" ||
		origin.Fragment != "" || (origin.Path != "" && origin.Path != "/") ||
		kind != "hls" || len(auth.Query) == 0 || len(auth.Query) > 8 {
		return nil, invalid
	}
	prefix := auth.PathPrefix
	if !strings.HasPrefix(prefix, "/") || !strings.HasSuffix(prefix, "/") ||
		strings.ContainsAny(prefix, "\\%?#") ||
		(path.Clean(prefix) != strings.TrimSuffix(prefix, "/") && prefix != "/") {
		return nil, invalid
	}
	copy := &MediaAuth{
		Origin:     strings.ToLower(origin.Scheme) + "://" + strings.ToLower(origin.Host),
		PathPrefix: prefix,
		Query:      make(map[string]string, len(auth.Query)),
	}
	total := 0
	for key, value := range auth.Query {
		if key == "" || len(key) > 64 || value == "" || len(value) > 8192 {
			return nil, invalid
		}
		for _, char := range key {
			if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
				char >= '0' && char <= '9' || char == '_' || char == '-') {
				return nil, invalid
			}
		}
		total += len(key) + len(value)
		copy.Query[key] = value
	}
	if total > 32768 || !copy.contains(target) {
		return nil, invalid
	}
	return copy, nil
}

func (a *MediaAuth) contains(target *url.URL) bool {
	if a == nil || target == nil {
		return false
	}
	origin := strings.ToLower(target.Scheme) + "://" + strings.ToLower(target.Host)
	escaped := strings.ToLower(target.EscapedPath())
	for _, ambiguous := range []string{"%2f", "%5c", "%2e", "%25"} {
		if strings.Contains(escaped, ambiguous) {
			return false
		}
	}
	if strings.Contains(target.Path, "\\") {
		return false
	}
	for _, segment := range strings.Split(target.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return origin == a.Origin && strings.HasPrefix(path.Clean(target.Path), a.PathPrefix)
}

func (a *MediaAuth) strip(raw string) string {
	if a == nil {
		return raw
	}
	target, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	a.stripQuery(target)
	return target.String()
}

func (a *MediaAuth) stripQuery(target *url.URL) {
	if a == nil || target == nil {
		return
	}
	// Retain unrelated query bytes: another parameter may itself be signed.
	parts := strings.Split(target.RawQuery, "&")
	kept := parts[:0]
	for _, part := range parts {
		key, _, _ := strings.Cut(part, "=")
		decoded, err := url.QueryUnescape(key)
		if _, owned := a.Query[decoded]; err == nil && owned {
			continue
		}
		kept = append(kept, part)
	}
	target.RawQuery = strings.Join(kept, "&")
}

func (a *MediaAuth) apply(target *url.URL) {
	if a == nil {
		return
	}
	a.stripQuery(target)
	if !a.contains(target) {
		return
	}
	query := url.Values{}
	for key, value := range a.Query {
		query.Set(key, value)
	}
	if target.RawQuery != "" {
		target.RawQuery += "&"
	}
	target.RawQuery += query.Encode()
}

type mediaAuthContextKey struct{}
