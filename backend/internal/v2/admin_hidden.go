package v2

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// AdminHiddenEntry describes one read-side visibility hold. ItemID is empty
// for a whole-work hold and otherwise names one hidden video item.
type AdminHiddenEntry struct {
	WorkID    string `json:"workId"`
	ItemID    string `json:"itemId"`
	WorkTitle string `json:"workTitle"`
	FileName  string `json:"fileName"`
	Reason    string `json:"reason"`
	HiddenAt  string `json:"hiddenAt"`
	HiddenBy  string `json:"hiddenBy"`
}

// AdminHiddenResult is returned by hide/restore mutations.
type AdminHiddenResult struct {
	WorkID string `json:"workId"`
	ItemID string `json:"itemId"`
	Hidden bool   `json:"hidden"`
}

func normalizeHiddenReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if !utf8.ValidString(reason) {
		reason = ""
	}
	if utf8.RuneCountInString(reason) > 200 {
		runes := []rune(reason)
		reason = string(runes[:200])
	}
	return reason
}

func (a *AdminStore) validateHiddenWork(ctx context.Context, workID string) error {
	var exists int
	err := a.db.QueryRowContext(ctx, `
SELECT 1 FROM v2_works WHERE work_id = ? AND kind = 'work'`, workID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (a *AdminStore) validateHiddenVideoItem(ctx context.Context, workID, itemID string) error {
	var exists int
	err := a.db.QueryRowContext(ctx, `
SELECT 1 FROM v2_work_items
WHERE work_id = ? AND item_id = ? AND media_type = 'video'`, workID, itemID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (a *AdminStore) upsertHiddenHold(ctx context.Context, workID, itemID, reason, actor string) error {
	db, err := a.requireDB()
	if err != nil {
		return err
	}
	now := nowRFC3339Nano()
	_, err = db.ExecContext(ctx, `
INSERT INTO v2_admin_hidden (work_id, item_id, reason, hidden_at, hidden_by)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(work_id, item_id) DO UPDATE SET
    reason = excluded.reason,
    hidden_at = excluded.hidden_at,
    hidden_by = excluded.hidden_by`, workID, itemID, normalizeHiddenReason(reason), now, strings.TrimSpace(actor))
	return err
}

// HideWork places a read-side hold on one whole work. The work, its items,
// progress rows and media files are untouched; every public read path simply
// treats the work as unknown until RestoreWork removes the hold.
func (a *AdminStore) HideWork(ctx context.Context, workID, reason, actor string) (*AdminHiddenResult, error) {
	if _, err := a.requireDB(); err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	if err := a.validateHiddenWork(ctx, workID); err != nil {
		return nil, err
	}
	if err := a.upsertHiddenHold(ctx, workID, "", reason, actor); err != nil {
		return nil, err
	}
	return &AdminHiddenResult{WorkID: workID, Hidden: true}, nil
}

// RestoreWork removes a whole-work visibility hold without touching any other
// state for the work.
func (a *AdminStore) RestoreWork(ctx context.Context, workID string) (*AdminHiddenResult, error) {
	db, err := a.requireDB()
	if err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	if err := a.validateHiddenWork(ctx, workID); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `
DELETE FROM v2_admin_hidden WHERE work_id = ? AND item_id = ''`, workID); err != nil {
		return nil, err
	}
	return &AdminHiddenResult{WorkID: workID, Hidden: false}, nil
}

// HideVideoItem places a read-side hold on one video item of a work.
func (a *AdminStore) HideVideoItem(ctx context.Context, workID, itemID, reason, actor string) (*AdminHiddenResult, error) {
	_, err := a.requireDB()
	if err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	validatedItem, err := validateItemID(itemID)
	if err != nil {
		return nil, ErrNotFound
	}
	if err := a.validateHiddenVideoItem(ctx, workID, validatedItem); err != nil {
		return nil, err
	}
	if err := a.upsertHiddenHold(ctx, workID, validatedItem, reason, actor); err != nil {
		return nil, err
	}
	return &AdminHiddenResult{WorkID: workID, ItemID: validatedItem, Hidden: true}, nil
}

// RestoreVideoItem removes one item-level visibility hold.
func (a *AdminStore) RestoreVideoItem(ctx context.Context, workID, itemID string) (*AdminHiddenResult, error) {
	db, err := a.requireDB()
	if err != nil {
		return nil, err
	}
	workID, ok := validWorkID(workID)
	if !ok {
		return nil, ErrNotFound
	}
	validatedItem, err := validateItemID(itemID)
	if err != nil {
		return nil, ErrNotFound
	}
	if err := a.validateHiddenVideoItem(ctx, workID, validatedItem); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `
DELETE FROM v2_admin_hidden WHERE work_id = ? AND item_id = ?`, workID, validatedItem); err != nil {
		return nil, err
	}
	return &AdminHiddenResult{WorkID: workID, ItemID: validatedItem, Hidden: false}, nil
}

// ListHidden returns every active visibility hold, newest first, with display
// titles resolved from the current display tables when still present.
func (a *AdminStore) ListHidden(ctx context.Context) ([]AdminHiddenEntry, error) {
	db, err := a.requireDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT h.work_id, h.item_id, h.reason, h.hidden_at, h.hidden_by,
       COALESCE(w.title, ''), COALESCE(wi.file_name, '')
FROM v2_admin_hidden h
LEFT JOIN v2_works w ON w.work_id = h.work_id
LEFT JOIN v2_work_items wi
       ON h.item_id <> '' AND wi.item_id = h.item_id AND wi.work_id = h.work_id
WHERE h.item_id <> '!download'
ORDER BY h.hidden_at DESC, h.work_id ASC, h.item_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list hidden holds: %w", err)
	}
	defer rows.Close()
	out := []AdminHiddenEntry{}
	for rows.Next() {
		var entry AdminHiddenEntry
		if err := rows.Scan(
			&entry.WorkID, &entry.ItemID, &entry.Reason, &entry.HiddenAt, &entry.HiddenBy,
			&entry.WorkTitle, &entry.FileName,
		); err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
