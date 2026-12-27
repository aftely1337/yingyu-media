package v2

import (
	"context"
	"database/sql"
	"errors"
	"path"
)

// A local work is independent of every manifest resource. Never attach a new
// item to a manifest work (including by a truncated work ID collision).
func ensureIngestWork(ctx context.Context, tx *sql.Tx, file ingestFile) error {
	var target, flags string
	var local, claimed bool
	err := tx.QueryRowContext(ctx, `SELECT target_rel,flags_json,
  EXISTS(SELECT 1 FROM v2_work_items WHERE work_id=w.work_id AND phase=?)
  FROM v2_works w WHERE work_id=?`, ingestPhase, file.workID).Scan(&target, &flags, &local)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if check := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM v2_path_mappings WHERE resource_id=?)`, file.workID).Scan(&claimed); check != nil {
		return check
	}
	if claimed {
		return ErrIngestStale
	}
	if err == nil {
		if !local || target != file.target || flags != "[]" {
			return ErrIngestStale
		}
		return nil
	}
	resource := Resource{ResourceID: file.workID, Sensitivity: "normal", Status: "active", SourceRel: file.target, TargetRel: file.target}
	eligible, err := ComputeEligibility([]Resource{resource}, nil, nil)
	if err != nil {
		return err
	}
	if _, ok := eligible.Eligible[file.workID]; !ok {
		return ErrInvalidParam
	}
	tree := map[string]string{"video_work": "视频", "image_gallery": "图片", "comic": "漫画"}[file.Category]
	_, err = tx.ExecContext(ctx, `INSERT INTO v2_works(work_id,resource_id,kind,category,tree_category,title,sensitivity,status,target_rel)
 VALUES(?,?,'work',?,?,?,'normal','active',?)`, file.workID, file.workID, file.Category, tree, path.Base(file.target), file.target)
	return err
}

func applyIngest(ctx context.Context, tx *sql.Tx, changes []ingestFile) error {
	touched := map[string]string{}
	for _, file := range changes {
		target, exists := touched[file.workID]
		if exists && target != file.target {
			return ErrIngestStale
		}
		if !exists {
			if err := ensureIngestWork(ctx, tx, file); err != nil {
				return err
			}
			touched[file.workID] = file.target
		}
		if file.Update {
			result, err := tx.ExecContext(ctx, `UPDATE v2_work_items SET size_bytes=?,mtime_ns=?,dev=?,inode=?
    WHERE item_id=? AND work_id=? AND phase=? AND path=?`, file.Size, file.Modified, file.Device, file.Inode, file.itemID, file.workID, ingestPhase, file.Path)
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil || n != 1 {
				return ErrIngestStale
			}
		} else {
			_, err := tx.ExecContext(ctx, `INSERT INTO v2_work_items(item_id,work_id,item_key,media_type,file_name,path,size_bytes,mtime_ns,dev,inode,phase,ordinal)
    VALUES(?,?,?,?,?,?,?,?,?,?,?,(SELECT COALESCE(MAX(ordinal),-1)+1 FROM v2_work_items WHERE work_id=?))`,
				file.itemID, file.workID, ItemKey(file.target, file.Path), ClassifyMediaType(file.Path), path.Base(file.Path), file.Path, file.Size, file.Modified, file.Device, file.Inode, ingestPhase, file.workID)
			if err != nil {
				return err
			}
		}
	}
	for id := range touched {
		var category string
		err := tx.QueryRowContext(ctx, `UPDATE v2_works SET (item_count,item_bytes)=(SELECT COUNT(*),SUM(size_bytes) FROM v2_work_items WHERE work_id=?) WHERE work_id=? RETURNING category`, id, id).Scan(&category)
		if err != nil {
			return err
		}
		if category != "comic" {
			continue
		}
		for _, table := range []string{"v2_comic_pages", "v2_comic_chapters"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE work_id=?`, id); err != nil {
				return err
			}
		}
		if err := indexComicWorks(ctx, tx, id); err != nil {
			return err
		}
	}
	return recomputeAdminCounts(ctx, tx)
}
