package onlinesource

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"sort"
	"strings"
)

type ownerContextKey struct{}

// WithOwner binds an authenticated server-side user ID, never a source parameter.
// A nonpositive owner deliberately disables cross-call reuse.
func WithOwner(ctx context.Context, owner int64) context.Context {
	return context.WithValue(ctx, ownerContextKey{}, owner)
}

func (s *Source) callScope(ctx context.Context) (string, error) {
	owner, _ := ctx.Value(ownerContextKey{}).(int64)
	nonce := ""
	if owner <= 0 {
		var random [32]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", err
		}
		nonce = hex.EncodeToString(random[:])
		owner = 0
	}
	script, err := os.ReadFile(s.def.ScriptPath)
	if err != nil {
		return "", err
	}
	// Include inherited egress settings as well as the explicit source proxy.
	var egress []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "NJAV_FS_SOCKET":
			egress = append(egress, entry)
		}
	}
	sort.Strings(egress)
	encoded, err := json.Marshal(struct {
		Version  int
		Owner    int64
		Nonce    string
		Source   Definition
		Revision [32]byte
		Egress   []string
	}{1, owner, nonce, s.def, sha256.Sum256(script), egress})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}
