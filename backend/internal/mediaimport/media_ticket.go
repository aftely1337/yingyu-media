package mediaimport

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nianzhibai/91/backend/internal/catalog"
)

const sealedPrefix = "media1:"

// The key lives beside the private catalog, outside the upload directory.
// Publish a complete key once, including when two managers start together.
func mediaCipher(path string) (cipher.AEAD, error) {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		tmp, err := os.CreateTemp(filepath.Dir(path), ".media-key-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		key := make([]byte, 32)
		rand.Read(key)
		if _, err = tmp.Write(key); err != nil {
			return nil, err
		}
		if err = tmp.Sync(); err != nil {
			return nil, err
		}
		if err = os.Link(tmp.Name(), path); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	stat, err := os.Lstat(path)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != 32 || stat.Mode().Perm()&0077 != 0 {
		return nil, errors.New("invalid private media key")
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (m *Manager) seal(scope, value string) string {
	return sealedPrefix + base64.RawURLEncoding.EncodeToString(m.mediaCipher.Seal(nil, nil, []byte(value), []byte(scope)))
}
func (m *Manager) unseal(scope, encoded string) (string, error) {
	data, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(encoded, sealedPrefix))
	if err == nil && strings.HasPrefix(encoded, sealedPrefix) {
		if plain, e := m.mediaCipher.Open(nil, nil, data, []byte(scope)); e == nil {
			return string(plain), nil
		}
	}
	return "", validationError("链接凭据不可用，请重新解析")
}

type mediaTicket struct {
	Publish         bool
	ID, URL, Choice string
	Actor, Expires  int64
}

// All options on one inspection share a job ID. The first insert wins and
// retries can recover its result even after expiry or an upstream outage.
func (m *Manager) ResolveMedia(ctx context.Context, actor int64, raw, token string, confirm, publish bool) (MediaPreview, *catalog.RemoteUploadJob, error) {
	invalid := validationError("预览已失效或选项不匹配，请重新解析")
	if actor <= 0 || (confirm && token == "") {
		return MediaPreview{}, nil, invalid
	}
	raw = strings.TrimSpace(raw)
	ticket := mediaTicket{ID: "remote-" + rand.Text(), URL: raw, Actor: actor, Expires: time.Now().Add(15 * time.Minute).Unix()}
	if token != "" {
		text, err := m.unseal("preview", token)
		if err != nil || json.Unmarshal([]byte(text), &ticket) != nil || ticket.Actor != actor || (raw != "" && raw != ticket.URL) {
			return MediaPreview{}, nil, invalid
		}
		if confirm {
			job, err := m.catalog.GetRemoteUploadJob(ctx, ticket.ID)
			if err == nil {
				if job.MediaActor != actor || job.MediaChoice != ticket.Choice || job.MediaPublish != publish {
					return MediaPreview{}, nil, invalid
				}
				return MediaPreview{}, job, nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return MediaPreview{}, nil, err
			}
		}
		if time.Now().Unix() > ticket.Expires {
			return MediaPreview{}, nil, invalid
		}
	}
	ticket.Publish = confirm && publish
	result, job, err := m.resolveSelection(ctx, ticket, confirm)
	if err != nil || confirm {
		return MediaPreview{}, job, err
	}
	if m.checkDownloadDir != nil && !m.libraryAvailable(ctx) {
		result.LibraryWarning = "当前保存位置与新版授权目录未匹配。请将保存目录只读映射到 v2.media_root 下的 v2.ingest_root，并确认新版数据库可用后重启。现在选择加入新版将先下载，待配置后再重试入库。"
	}
	for i := range result.Choices {
		option := &result.Choices[i]
		selected := option.ID == ticket.Choice || len(result.Choices) == 1
		claim := ticket
		claim.Choice = option.ID
		data, err := json.Marshal(claim)
		if err != nil {
			return MediaPreview{}, nil, err
		}
		option.ID = m.seal("preview", string(data))
		if selected {
			result.Selected = option.ID
		}
	}
	return result, nil, nil
}

func (m *Manager) protectLegacy(id, source, payload string) (string, string, error) {
	if payload != "" && payload != "hls" {
		var cp httpCheckpoint
		if err := json.Unmarshal([]byte(payload), &cp); err != nil {
			return m.seal("url:"+id, source), "", nil
		}
		cp.ETag = m.seal("etag:"+id, cp.ETag)
		data, err := json.Marshal(cp)
		if err != nil {
			return "", "", err
		}
		payload = string(data)
	}
	return m.seal("url:"+id, source), payload, nil
}
