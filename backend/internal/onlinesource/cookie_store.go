package onlinesource

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MaxCookieBytes matches the login-source and management-input limit.
const MaxCookieBytes = 32 << 10

type CookieStatus struct {
	Configured bool   `json:"configured"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
	CheckedAt  string `json:"checkedAt,omitempty"`
	Validation string `json:"validation"`
}

type cookieRecord struct {
	Cookie     string `json:"cookie"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
	CheckedAt  string `json:"checkedAt,omitempty"`
	Validation string `json:"validation"`
}

type cookieEntry struct {
	record   cookieRecord
	revision uint64
	loaded   bool
}

// CookieStore persists online-source credentials outside application config
// and exposes snapshots so validation can happen without holding its lock.
type CookieStore struct {
	root string

	mu      sync.Mutex
	entries map[string]*cookieEntry
	nextRev uint64
}

func NewCookieStore(dataDir string) (*CookieStore, error) {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return nil, errors.New("在线源凭据目录未配置")
	}
	root := filepath.Join(dataDir, "online-source-credentials")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("创建在线源凭据目录失败: %w", err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("检查在线源凭据目录失败: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("在线源凭据目录必须是普通目录")
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return nil, fmt.Errorf("保护在线源凭据目录失败: %w", err)
	}
	return &CookieStore{root: root, entries: make(map[string]*cookieEntry)}, nil
}

func (s *CookieStore) Status(id string) (CookieStatus, error) {
	if s == nil {
		return CookieStatus{}, errors.New("在线源凭据存储不可用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, err := s.loadLocked(id)
	if err != nil {
		return CookieStatus{}, err
	}
	return cookieStatus(entry.record), nil
}

// Set replaces a stored cookie and resets its validation state. Empty input is
// deliberately a no-op; clearing must use Clear.
func (s *CookieStore) Set(id, cookie string) (CookieStatus, error) {
	if s == nil {
		return CookieStatus{}, errors.New("在线源凭据存储不可用")
	}
	if strings.TrimSpace(cookie) == "" {
		return s.Status(id)
	}
	if len(cookie) > MaxCookieBytes || strings.ContainsAny(cookie, "\x00\r\n") {
		return CookieStatus{}, errors.New("Cookie 格式无效或超过大小限制")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, err := s.loadLocked(id)
	if err != nil {
		return CookieStatus{}, err
	}
	next := cookieRecord{
		Cookie:     cookie,
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		Validation: "unchecked",
	}
	if err := s.writeRecordLocked(id, next); err != nil {
		return CookieStatus{}, err
	}
	*entry = cookieEntry{record: next, revision: s.newRevisionLocked(), loaded: true}
	return cookieStatus(next), nil
}

func (s *CookieStore) Clear(id string) (CookieStatus, error) {
	if s == nil {
		return CookieStatus{}, errors.New("在线源凭据存储不可用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, err := s.loadLocked(id)
	if err != nil {
		return CookieStatus{}, err
	}
	if err := os.Remove(s.filePath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return CookieStatus{}, err
	}
	record := cookieRecord{Validation: "unchecked"}
	*entry = cookieEntry{record: record, revision: s.newRevisionLocked(), loaded: true}
	return cookieStatus(record), nil
}

func (s *CookieStore) Cookie(id string) (string, bool, error) {
	if s == nil {
		return "", false, errors.New("在线源凭据存储不可用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, err := s.loadLocked(id)
	if err != nil {
		return "", false, err
	}
	return entry.record.Cookie, entry.record.Cookie != "", nil
}

// BeginValidation snapshots the current cookie. The caller performs network
// I/O after this method returns and later commits only if the snapshot is still
// current.
func (s *CookieStore) BeginValidation(id string) (string, uint64, CookieStatus, error) {
	if s == nil {
		return "", 0, CookieStatus{}, errors.New("在线源凭据存储不可用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, err := s.loadLocked(id)
	if err != nil {
		return "", 0, CookieStatus{}, err
	}
	return entry.record.Cookie, entry.revision, cookieStatus(entry.record), nil
}

// CompleteValidation discards results for a cookie that changed or was
// cleared while validation was in flight.
func (s *CookieStore) CompleteValidation(id string, revision uint64, valid bool) (CookieStatus, bool, error) {
	if s == nil {
		return CookieStatus{}, false, errors.New("在线源凭据存储不可用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, err := s.loadLocked(id)
	if err != nil {
		return CookieStatus{}, false, err
	}
	if entry.revision != revision || entry.record.Cookie == "" {
		return cookieStatus(entry.record), false, nil
	}
	next := entry.record
	next.CheckedAt = time.Now().UTC().Format(time.RFC3339Nano)
	next.Validation = "failed"
	if valid {
		next.Validation = "valid"
	}
	if err := s.writeRecordLocked(id, next); err != nil {
		return CookieStatus{}, false, err
	}
	*entry = cookieEntry{record: next, revision: s.newRevisionLocked(), loaded: true}
	return cookieStatus(next), true, nil
}

func (s *CookieStore) loadLocked(id string) (*cookieEntry, error) {
	if id == "" || !validSourceID(id) {
		return nil, errors.New("在线源 id 无效")
	}
	if entry, ok := s.entries[id]; ok && entry.loaded {
		return entry, nil
	}
	entry := &cookieEntry{record: cookieRecord{Validation: "unchecked"}, loaded: true}
	path := s.filePath(id)
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("在线源凭据文件必须是普通文件")
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &entry.record); err != nil {
			return nil, errors.New("在线源凭据文件格式无效")
		}
		if entry.record.Validation == "" {
			entry.record.Validation = "unchecked"
		}
		switch entry.record.Validation {
		case "unchecked", "valid", "failed":
		default:
			return nil, errors.New("在线源凭据验证状态无效")
		}
		if len(entry.record.Cookie) > MaxCookieBytes || strings.ContainsAny(entry.record.Cookie, "\x00\r\n") {
			return nil, errors.New("在线源凭据文件中的 Cookie 无效")
		}
	}
	entry.revision = s.newRevisionLocked()
	s.entries[id] = entry
	return entry, nil
}

func (s *CookieStore) writeRecordLocked(id string, record cookieRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(s.root, ".cookie-")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, s.filePath(id)); err != nil {
		return err
	}
	return nil
}

func (s *CookieStore) filePath(id string) string {
	return filepath.Join(s.root, id+".json")
}

func (s *CookieStore) newRevisionLocked() uint64 {
	s.nextRev++
	return s.nextRev
}

func cookieStatus(record cookieRecord) CookieStatus {
	if record.Validation == "" {
		record.Validation = "unchecked"
	}
	return CookieStatus{
		Configured: record.Cookie != "",
		UpdatedAt:  record.UpdatedAt,
		CheckedAt:  record.CheckedAt,
		Validation: record.Validation,
	}
}
