package mediaimport

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/catalog"
)

type httpCheckpoint struct {
	File, Resource, ETag, Digest string
	Offset, Total                int64
}

var strongETag = regexp.MustCompile(`^"[!#-~\x80-\xff]*"$`)

func checkpointFor(job *catalog.RemoteUploadJob) httpCheckpoint {
	var cp httpCheckpoint
	if json.Unmarshal([]byte(job.SourcePayload), &cp) != nil || !strings.HasPrefix(cp.File, ".remote-"+job.ID+"-") || !strings.HasSuffix(cp.File, ".part") || strings.ContainsAny(cp.File, `/\`) || strings.Contains(cp.File, "-proof-") || cp.Offset <= 0 || cp.Offset >= cp.Total || (!strings.HasPrefix(cp.ETag, sealedPrefix) && !strongETag.MatchString(cp.ETag)) {
		return httpCheckpoint{}
	}
	return cp
}

func (m *Manager) removeCheckpoint(job *catalog.RemoteUploadJob) {
	if name := checkpointFor(job).File; name != "" {
		_ = os.Remove(filepath.Join(m.uploadDir, name))
	}
}

func (m *Manager) openPart(job *catalog.RemoteUploadJob) (*os.File, error) {
	if job.SourceKind == "http" {
		if cp := checkpointFor(job); cp.File != "" {
			if f := openCheckpointFile(m.uploadDir, cp, os.O_RDWR); f != nil {
				return f, nil
			}
			m.removeCheckpoint(job)
		}
	}
	return os.CreateTemp(m.uploadDir, ".remote-"+job.ID+"-*.part")
}

func resourceID(source string, req *http.Request) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(source+"\n"+req.URL.String())))
}

func (cp httpCheckpoint) matches(source string, resp *http.Response) bool {
	expected := fmt.Sprintf("bytes %d-%d/%d", cp.Offset, cp.Total-1, cp.Total)
	return resp.StatusCode == http.StatusPartialContent && resourceID(source, resp.Request) == cp.Resource &&
		len(resp.Header.Values("ETag")) == 1 && resp.Header.Get("ETag") == cp.ETag &&
		resp.ContentLength == cp.Total-cp.Offset && len(resp.Header.Values("Content-Range")) == 1 &&
		resp.Header.Get("Content-Range") == expected && identityResponse(resp) &&
		!strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "multipart/")
}

func identityResponse(resp *http.Response) bool {
	enc := resp.Header.Values("Content-Encoding")
	return !resp.Uncompressed && (len(enc) == 0 || (len(enc) == 1 && strings.EqualFold(enc[0], "identity")))
}

func (m *Manager) beginHTTP(req *http.Request, job *catalog.RemoteUploadJob, dst *os.File, h hash.Hash) (*http.Response, int64, error) {
	if job.SourceKind == "http" {
		cp := checkpointFor(job)
		if strings.HasPrefix(cp.ETag, sealedPrefix) {
			cp.ETag, _ = m.unseal("etag:"+job.ID, cp.ETag)
		}
		if cp.File == filepath.Base(dst.Name()) && strongETag.MatchString(cp.ETag) {
			if _, err := dst.Seek(0, 0); err != nil {
				return nil, 0, err
			}
			if _, err := io.CopyN(h, dst, cp.Offset); err == nil && fmt.Sprintf("%x", h.Sum(nil)) == cp.Digest {
				ranged := req.Clone(req.Context())
				ranged.Header.Set("Range", fmt.Sprintf("bytes=%d-", cp.Offset))
				ranged.Header.Set("If-Range", cp.ETag)
				// Do not send an entity validator through a different origin.
				client := *m.client
				client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
					if !sameOrigin(req.URL, next.URL) {
						return http.ErrUseLastResponse
					}
					if m.client.CheckRedirect != nil {
						return m.client.CheckRedirect(next, via)
					}
					return http.ErrUseLastResponse
				}
				resp, err := client.Do(ranged)
				if err != nil {
					return nil, 0, err
				}
				if cp.matches(job.SourceURL, resp) {
					if err := dst.Truncate(cp.Offset); err != nil {
						resp.Body.Close()
						return nil, 0, err
					}
					return resp, cp.Offset, nil
				}
				resp.Body.Close()
			}
		}
		h.Reset()
		if err := dst.Truncate(0); err != nil {
			return nil, 0, err
		}
		if _, err := dst.Seek(0, 0); err != nil {
			return nil, 0, err
		}
		if job.SourcePayload != "" {
			if err := m.catalog.SaveHTTPCheckpoint(req.Context(), job.ID, "", 0, 0); err != nil {
				return nil, 0, err
			}
			job.SourcePayload = ""
		}
	}
	resp, err := m.client.Do(req)
	return resp, 0, err
}

func (m *Manager) saveCheckpoint(ctx context.Context, job *catalog.RemoteUploadJob, dst *os.File, cp httpCheckpoint, h hash.Hash) error {
	if cp.Offset <= 0 || cp.Offset >= cp.Total || cp.ETag == "" {
		return nil
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	cp.Digest = fmt.Sprintf("%x", h.Sum(nil))
	cp.ETag = m.seal("etag:"+job.ID, cp.ETag)
	data, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := m.catalog.SaveHTTPCheckpoint(saveCtx, job.ID, string(data), cp.Offset, cp.Total); err != nil {
		return err
	}
	job.SourcePayload = string(data)
	return nil
}

func (m *Manager) SetPaused(ctx context.Context, id string, paused bool) error {
	if err := m.catalog.SetHTTPPaused(ctx, id, paused); err != nil {
		return err
	}
	if paused {
		m.currentMu.Lock()
		if m.currentID == id && m.currentCancel != nil {
			m.currentCancel()
		}
		m.currentMu.Unlock()
	} else {
		m.signal()
	}
	return nil
}

// OpenPausedPrefix opens only a local checkpoint owned by this job. The
// caller must copy exactly offset bytes and verify their digest before use.
func OpenPausedPrefix(root string, job *catalog.RemoteUploadJob) (file *os.File, offset int64, digest string) {
	cp := checkpointFor(job)
	if cp.File == "" || len(cp.Digest) != 64 || len(cp.Resource) != 64 {
		return nil, 0, ""
	}
	return openCheckpointFile(root, cp, os.O_RDONLY), cp.Offset, cp.Digest
}

func openCheckpointFile(root string, cp httpCheckpoint, flags int) *os.File {
	dir, err := os.Lstat(root)
	if err != nil || !dir.IsDir() {
		return nil
	}
	name := filepath.Join(root, cp.File)
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() < cp.Offset {
		return nil
	}
	f, err := os.OpenFile(name, flags, 0)
	if err != nil {
		return nil
	}
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) || !singleLink(f) {
		f.Close()
		return nil
	}
	return f
}
