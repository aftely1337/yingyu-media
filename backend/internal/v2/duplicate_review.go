package v2

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"os"

	"github.com/nianzhibai/91/backend/internal/mediasim"
)

type DuplicateRequest struct {
	Action string   `json:"action"`
	After  string   `json:"after"`
	Tokens []string `json:"tokens"`
}

type DuplicatePage struct {
	DuplicateStatus
	Items  []duplicateMatch `json:"items"`
	Count  int              `json:"count"`
	Resume string           `json:"resume"`
	Next   string           `json:"next"`
}

type duplicateMatch struct {
	decision   string
	Reviewable bool              `json:"reviewable"`
	Token      string            `json:"token"`
	Kind       string            `json:"kind"`
	Evidence   string            `json:"evidence"`
	Review     string            `json:"review"`
	Pair       [2]duplicateMedia `json:"pair"`
}

type duplicateMedia struct {
	qualityMediaInfo
	Cover string `json:"cover"`
}

// Use a sampled frame instead of opening a separate playback or preview route.
func duplicateCover(sample qualitySample) string {
	if sample.frames == nil {
		return ""
	}
	const side = mediasim.FrameSignatureGridSize
	img := image.Gray{Pix: sample.frames.Frames[3], Stride: side, Rect: image.Rect(0, 0, side, side)}
	var buf bytes.Buffer
	if jpeg.Encode(&buf, &img, nil) != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func (s *AdminStore) loadMatch(ctx context.Context, tx *sql.Tx, root *os.Root, token string) (duplicateMatch, error) {
	m := duplicateMatch{Token: token}
	var ids, hashes [2]string
	err := tx.QueryRowContext(ctx, "SELECT a,b,kind,evidence FROM matches WHERE token=?", token).Scan(&ids[0], &ids[1], &m.Kind, &m.Evidence)
	archived := errors.Is(err, sql.ErrNoRows)
	if archived {
		err = s.duplicates.decisions.QueryRowContext(ctx, `SELECT a,b FROM reviewed_pairs JOIN decisions USING(key) WHERE key=? AND review<>''`, token).Scan(&ids[0], &ids[1])
		m.Kind = "人工复核记录"
		m.Evidence = "两项全文摘要均与复核时一致"
	}
	if err != nil {
		return m, err
	}
	for i, id := range ids {
		source, err := s.duplicateSource(ctx, root, id)
		if err != nil {
			return m, err
		}
		if source.stamp == "" {
			return m, sql.ErrNoRows
		}
		var meta, frames []byte
		if err = tx.QueryRowContext(ctx, "SELECT metadata,frames,COALESCE(fullhash,'') FROM samples WHERE id=? AND stamp=?", id, source.stamp).Scan(&meta, &frames, &hashes[i]); err != nil {
			return m, err
		}
		sample, err := unpackDuplicate(meta, frames)
		if err != nil {
			return m, err
		}
		sample.ItemID = id
		sample.WorkID = source.work
		sample.Name = source.name
		sample.Revision = ""
		m.Pair[i] = duplicateMedia{sample.qualityMediaInfo, duplicateCover(sample)}
	}
	m.decision = decisionKey(ids[0], ids[1], hashes[0], hashes[1])
	if archived && token != m.decision {
		return m, sql.ErrNoRows
	}
	if m.decision != "" {
		m.Reviewable = true
		err = s.duplicates.decisions.QueryRowContext(ctx, "SELECT review FROM decisions WHERE key=?", m.decision).Scan(&m.Review)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return m, err
		}
		if hashes[0] == hashes[1] && m.Pair[0].Size == m.Pair[1].Size {
			m.Kind = "文件相同"
			m.Evidence = "大小及全文 SHA-256 一致"
		} else if !archived && (m.Pair[0].Cover == "" || m.Pair[1].Cover == "") {
			return m, sql.ErrNoRows
		}
	}
	return m, nil
}

func (s *AdminStore) Duplicates(ctx context.Context, in DuplicateRequest) (DuplicatePage, error) {
	page := DuplicatePage{Items: []duplicateMatch{}}
	if len(in.After) > 64 || len(in.Tokens) > 12 {
		return page, ErrInvalidParam
	}
	review := in.Action == "confirm" || in.Action == "ignore" || in.Action == "undo"
	if review != (len(in.Tokens) > 0) {
		return page, ErrInvalidParam
	}
	action := in.Action
	if review || action == "list" || action == "reviewed" {
		action = "status"
	}
	status, err := s.DuplicateJob(action)
	if err != nil {
		return page, err
	}
	page.DuplicateStatus = status
	if !review && in.Action != "list" && in.Action != "reviewed" {
		return page, nil
	}
	d := &s.duplicates
	d.mu.Lock()
	db := d.db
	d.mu.Unlock()
	if db == nil {
		if review {
			return page, ErrAdminConflict
		}
		return page, nil
	}
	root, err := os.OpenRoot(s.mediaRoot)
	if err != nil {
		if review {
			return page, ErrAdminConflict
		}
		page.State = "offline"
		return page, nil
	}
	defer root.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return page, ErrAdminUnavailable
	}
	defer tx.Rollback()
	if review {
		if !d.space(d.decisionDir) {
			return page, ErrAdminUnavailable
		}
		value := in.Action
		if value == "undo" {
			value = ""
		}
		selected := make([]duplicateMatch, 0, len(in.Tokens))
		for _, token := range in.Tokens {
			if len(token) != 64 {
				return page, ErrInvalidParam
			}
			match, err := s.loadMatch(ctx, tx, root, token)
			if err != nil || !match.Reviewable {
				return page, ErrAdminConflict
			}
			selected = append(selected, match)
		}
		writer, err := d.decisions.BeginTx(ctx, nil)
		if err != nil {
			return page, ErrAdminUnavailable
		}
		defer writer.Rollback()
		for _, match := range selected {
			key := match.decision
			if _, err = writer.ExecContext(ctx, "INSERT OR REPLACE INTO decisions VALUES(?,?)", key, value); err != nil {
				return page, ErrAdminUnavailable
			}
			if value != "" {
				if _, err = writer.ExecContext(ctx, "INSERT INTO reviewed_pairs VALUES(?,?,?)", key, match.Pair[0].ItemID, match.Pair[1].ItemID); err != nil {
					return page, ErrAdminUnavailable
				}
			}
		}
		if writer.Commit() != nil {
			return page, ErrAdminUnavailable
		}
		return page, nil
	}
	if in.Action == "reviewed" {
		err = s.listReviewed(ctx, tx, root, in.After, &page)
	} else {
		err = s.listMatches(ctx, tx, root, in.After, &page)
	}
	if err != nil {
		return DuplicatePage{}, ErrAdminUnavailable
	}
	page.Count = len(page.Items)
	return page, nil
}

// Seek past unavailable pairs in one request, caching one visibility check per
// source. A continuation signals work remaining, never an unverified next page.
func (s *AdminStore) listMatches(ctx context.Context, tx *sql.Tx, root *os.Root, after string, page *DuplicatePage) error {
	const maxRows = 8192
	const maxSources = 256
	const pageSize = 12
	rows, err := tx.QueryContext(ctx, `SELECT m.token,m.a,m.b,x.stamp,y.stamp FROM matches m
 JOIN samples x ON x.id=m.a JOIN samples y ON y.id=m.b
 WHERE m.token>? ORDER BY m.token LIMIT ?`, after, maxRows+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	checked := map[string]bool{}
	for n := 0; rows.Next(); n++ {
		var token string
		var ids, stamps [2]string
		if err = rows.Scan(&token, &ids[0], &ids[1], &stamps[0], &stamps[1]); err != nil {
			return err
		}
		if n == maxRows || len(checked) >= maxSources-1 {
			page.Resume = after
			return nil
		}
		after = token
		valid := true
		for i, id := range ids {
			online, known := checked[id]
			if !known {
				source, err := s.duplicateSource(ctx, root, id)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				online = err == nil && source.stamp != "" && source.stamp == stamps[i]
				checked[id] = online
			}
			if !online {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}
		match, err := s.loadMatch(ctx, tx, root, token)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if len(page.Items) == pageSize {
			page.Next = page.Items[pageSize-1].Token
			return nil
		}
		page.Items = append(page.Items, match)
	}
	return rows.Err()
}

// Reviewed pairs remain accessible after a rebuild even if the automatic
// comparison window did not reach them this time. Revalidate every identity.
func (s *AdminStore) listReviewed(ctx context.Context, tx *sql.Tx, root *os.Root, after string, page *DuplicatePage) error {
	const batch = 128
	rows, err := s.duplicates.decisions.QueryContext(ctx, `SELECT key FROM reviewed_pairs WHERE key>? ORDER BY key LIMIT ?`, after, batch+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			return err
		}
		keys = append(keys, key)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i, key := range keys {
		if i == batch {
			page.Resume = keys[i-1]
			break
		}
		m, err := s.loadMatch(ctx, tx, root, key)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if len(page.Items) == 12 {
			page.Next = page.Items[11].Token
			break
		}
		page.Items = append(page.Items, m)
	}
	return nil
}
