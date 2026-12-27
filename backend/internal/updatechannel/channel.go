// Package updatechannel verifies operator-configured release metadata and archives.
package updatechannel

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const platform = runtime.GOOS + "/" + runtime.GOARCH
const maxArchive = 512 << 20

type Release struct {
	Product  string
	Platform string
	Version  string
	Notes    string
	SHA256   string
	Size     int64
	base     *url.URL
}

func (r Release) Newer(current string) bool {
	installed := "v" + strings.TrimPrefix(current, "v")
	return semver.IsValid(installed) && semver.Compare("v"+r.Version, installed) > 0
}

func get(ctx context.Context, address *url.URL, timeout time.Duration) (io.ReadCloser, error) {
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("update channel unavailable")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("update channel HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

// Check never contacts a server unless both the base URL and trust anchor are set.
func Check(ctx context.Context) (Release, error) {
	address := strings.TrimSpace(os.Getenv("YINGYU_UPDATE_URL"))
	key := strings.TrimSpace(os.Getenv("YINGYU_UPDATE_KEY"))
	if address == "" && key == "" {
		return Release{}, nil
	}
	public, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(public) != ed25519.PublicKeySize {
		return Release{}, errors.New("invalid update public key")
	}
	base, err := url.Parse(address)
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" ||
		(base.Scheme != "https" && !(base.Scheme == "http" && base.Hostname() == "127.0.0.1")) {
		return Release{}, errors.New("invalid update channel URL")
	}
	body, err := get(ctx, base.JoinPath(runtime.GOOS+"-"+runtime.GOARCH+".json"), 10*time.Second)
	if err != nil {
		return Release{}, err
	}
	defer body.Close()
	const limit = 128 << 10
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	var envelope struct{ Payload, Signature []byte }
	if err != nil || len(data) > limit || json.Unmarshal(data, &envelope) != nil || !ed25519.Verify(public, envelope.Payload, envelope.Signature) {
		return Release{}, errors.New("untrusted update manifest")
	}
	var r Release
	if json.Unmarshal(envelope.Payload, &r) != nil || r.Product != "yingyu-media" || r.Platform != platform ||
		r.Size <= 0 || r.Size > maxArchive || semver.Canonical("v"+r.Version) != "v"+r.Version {
		return Release{}, errors.New("incompatible update manifest")
	}
	if digest, err := hex.DecodeString(r.SHA256); err != nil || len(digest) != sha256.Size {
		return Release{}, errors.New("invalid release digest")
	}
	r.base = base
	return r, nil
}

// Download writes only a new file. A failed transfer never leaves an installable archive.
func (r Release) Download(ctx context.Context, current, confirmed, path string) error {
	if r.base == nil || !r.Newer(current) || confirmed != r.Version {
		return errors.New("confirm a newer signed version")
	}
	name := "yingyu-media-" + r.Version + "-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
	body, err := get(ctx, r.base.JoinPath(name), 5*time.Minute)
	if err != nil {
		return err
	}
	defer body.Close()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(body, r.Size+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || size != r.Size || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), r.SHA256) {
		os.Remove(path)
		return errors.New("release archive incomplete or digest mismatch")
	}
	return nil
}
