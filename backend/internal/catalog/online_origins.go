package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const onlineOriginBackfillSetting = "catalog.online_origins.completed_jobs_backfill.v1"

type OnlineUploadMetadata struct {
	ItemID     string
	OriginURL  string
	AuthorID   string
	AuthorName string
}

type OnlineOrigin struct {
	VideoID    string
	SourceID   string
	ItemID     string
	EpisodeID  string
	OriginURL  string
	AuthorID   string
	AuthorName string
	CreatedAt  time.Time
}

type OnlineDownloadState struct {
	ItemID    string
	EpisodeID string
	VideoID   string
	JobID     string
}

type onlineOriginQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func onlineItemID(sourceID, itemID, episodeID string) string {
	itemID = strings.TrimSpace(itemID)
	if itemID != "" {
		return itemID
	}
	sourceID = strings.TrimSpace(sourceID)
	episodeID = strings.TrimSpace(episodeID)
	if sourceID == "51cg1" {
		if index := strings.IndexByte(episodeID, ':'); index > 0 {
			return episodeID[:index]
		}
	}
	return episodeID
}

func (c *Catalog) GetVideoOnlineOrigins(ctx context.Context, videoID string) ([]OnlineOrigin, error) {
	return listOnlineOrigins(ctx, c.db, strings.TrimSpace(videoID))
}

// ListVideoOnlineOrigins returns every stored online download origin. Callers
// must still apply source enablement and local admission before exposing a
// target; this method only reads the durable origin table.
func (c *Catalog) ListVideoOnlineOrigins(ctx context.Context) ([]OnlineOrigin, error) {
	rows, err := c.db.QueryContext(ctx, `
SELECT o.video_id, o.source_id, o.item_id, o.episode_id, o.origin_url,
       o.author_id, o.author_name, o.created_at
  FROM video_online_origins o
  JOIN videos v ON v.id = o.video_id
 ORDER BY o.video_id, o.source_id, o.item_id, o.episode_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	origins := make([]OnlineOrigin, 0)
	for rows.Next() {
		var origin OnlineOrigin
		var createdAt int64
		if err := rows.Scan(
			&origin.VideoID, &origin.SourceID, &origin.ItemID, &origin.EpisodeID,
			&origin.OriginURL, &origin.AuthorID, &origin.AuthorName, &createdAt,
		); err != nil {
			return nil, err
		}
		origin.CreatedAt = unixMilliTime(createdAt)
		origins = append(origins, origin)
	}
	return origins, rows.Err()
}

func listOnlineOrigins(ctx context.Context, query onlineOriginQueryer, videoID string) ([]OnlineOrigin, error) {
	rows, err := query.QueryContext(ctx, `
SELECT o.video_id, o.source_id, o.item_id, o.episode_id, o.origin_url,
       o.author_id, o.author_name, o.created_at
  FROM video_online_origins o
  JOIN videos v ON v.id = o.video_id
 WHERE o.video_id = ?
 ORDER BY o.source_id, o.item_id, o.episode_id`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	origins := make([]OnlineOrigin, 0)
	for rows.Next() {
		var origin OnlineOrigin
		var createdAt int64
		if err := rows.Scan(
			&origin.VideoID, &origin.SourceID, &origin.ItemID, &origin.EpisodeID,
			&origin.OriginURL, &origin.AuthorID, &origin.AuthorName, &createdAt,
		); err != nil {
			return nil, err
		}
		origin.CreatedAt = unixMilliTime(createdAt)
		origins = append(origins, origin)
	}
	return origins, rows.Err()
}

func (c *Catalog) ListOnlineDownloadStates(
	ctx context.Context,
	sourceID string,
	itemIDs []string,
) ([]OnlineDownloadState, error) {
	sourceID = strings.TrimSpace(sourceID)
	uniqueItemIDs := make([]string, 0, len(itemIDs))
	seen := make(map[string]struct{}, len(itemIDs))
	for _, itemID := range itemIDs {
		itemID = strings.TrimSpace(itemID)
		if itemID == "" {
			continue
		}
		if _, exists := seen[itemID]; exists {
			continue
		}
		seen[itemID] = struct{}{}
		uniqueItemIDs = append(uniqueItemIDs, itemID)
	}
	if sourceID == "" || len(uniqueItemIDs) == 0 {
		return []OnlineDownloadState{}, nil
	}

	placeholders := strings.TrimRight(strings.Repeat("?,", len(uniqueItemIDs)), ",")
	jobItemID := `CASE
    WHEN COALESCE(j.item_id, '') != '' THEN j.item_id
    WHEN j.source_id = '51cg1' AND instr(j.episode_id, ':') > 0
      THEN substr(j.episode_id, 1, instr(j.episode_id, ':') - 1)
    ELSE j.episode_id
  END`
	query := fmt.Sprintf(`
SELECT item_id, episode_id, video_id, job_id
  FROM (
    SELECT o.item_id AS item_id, o.episode_id AS episode_id,
           o.video_id AS video_id, '' AS job_id
      FROM video_online_origins o
      JOIN videos v ON v.id = o.video_id
     WHERE o.source_id = ? AND o.item_id IN (%s)
    UNION ALL
    SELECT %s AS item_id, j.episode_id AS episode_id,
           '' AS video_id, j.id AS job_id
      FROM remote_upload_jobs j
     WHERE j.source_kind = 'online'
       AND j.source_id = ?
       AND %s IN (%s)
       AND j.state IN ('queued', 'downloading', 'validating', 'saving')
       AND j.cancel_requested = 0
       AND NOT EXISTS (
         SELECT 1
           FROM video_online_origins o
           JOIN videos v ON v.id = o.video_id
          WHERE o.source_id = j.source_id AND o.episode_id = j.episode_id
       )
  )
 ORDER BY item_id, episode_id, video_id, job_id`,
		placeholders, jobItemID, jobItemID, placeholders)
	args := make([]any, 0, len(uniqueItemIDs)*2+2)
	args = append(args, sourceID)
	for _, itemID := range uniqueItemIDs {
		args = append(args, itemID)
	}
	args = append(args, sourceID)
	for _, itemID := range uniqueItemIDs {
		args = append(args, itemID)
	}
	rows, err := c.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make([]OnlineDownloadState, 0)
	for rows.Next() {
		var state OnlineDownloadState
		if err := rows.Scan(&state.ItemID, &state.EpisodeID, &state.VideoID, &state.JobID); err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, rows.Err()
}

func onlineDownloadExistsTx(ctx context.Context, tx *sql.Tx, sourceID, episodeID string) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx, `
SELECT EXISTS (
         SELECT 1
           FROM video_online_origins o
           JOIN videos v ON v.id = o.video_id
          WHERE o.source_id = ? AND o.episode_id = ?
       )
    OR EXISTS (
         SELECT 1
           FROM remote_upload_jobs
          WHERE source_kind = 'online'
            AND source_id = ? AND episode_id = ?
            AND state IN ('queued', 'downloading', 'validating', 'saving')
            AND cancel_requested = 0
       )
    OR EXISTS (
         SELECT 1
           FROM remote_upload_jobs j
           JOIN videos v ON v.id = j.completed_video_id
          WHERE j.source_kind = 'online'
            AND j.source_id = ? AND j.episode_id = ?
            AND j.state = 'completed'
       )`,
		sourceID, episodeID,
		sourceID, episodeID,
		sourceID, episodeID,
	).Scan(&exists)
	return exists, err
}

func insertVideoOnlineOriginTx(ctx context.Context, tx *sql.Tx, origin OnlineOrigin) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO video_online_origins (
  video_id, source_id, item_id, episode_id, origin_url,
  author_id, author_name, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(video_id, source_id, episode_id) DO UPDATE SET
  item_id = CASE WHEN video_online_origins.item_id = '' THEN excluded.item_id ELSE video_online_origins.item_id END,
  origin_url = CASE WHEN video_online_origins.origin_url = '' THEN excluded.origin_url ELSE video_online_origins.origin_url END,
  author_id = CASE WHEN video_online_origins.author_id = '' THEN excluded.author_id ELSE video_online_origins.author_id END,
  author_name = CASE WHEN video_online_origins.author_name = '' THEN excluded.author_name ELSE video_online_origins.author_name END,
  created_at = MIN(video_online_origins.created_at, excluded.created_at)`,
		origin.VideoID, origin.SourceID, origin.ItemID, origin.EpisodeID,
		origin.OriginURL, origin.AuthorID, origin.AuthorName, origin.CreatedAt.UnixMilli(),
	)
	return err
}

func mergeVideoOnlineOriginsTx(ctx context.Context, tx *sql.Tx, duplicateID, canonicalID string) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO video_online_origins (
  video_id, source_id, item_id, episode_id, origin_url,
  author_id, author_name, created_at
)
SELECT ?, source_id, item_id, episode_id, origin_url,
       author_id, author_name, created_at
  FROM video_online_origins
 WHERE video_id = ?
ON CONFLICT(video_id, source_id, episode_id) DO UPDATE SET
  item_id = CASE WHEN video_online_origins.item_id = '' THEN excluded.item_id ELSE video_online_origins.item_id END,
  origin_url = CASE WHEN video_online_origins.origin_url = '' THEN excluded.origin_url ELSE video_online_origins.origin_url END,
  author_id = CASE WHEN video_online_origins.author_id = '' THEN excluded.author_id ELSE video_online_origins.author_id END,
  author_name = CASE WHEN video_online_origins.author_name = '' THEN excluded.author_name ELSE video_online_origins.author_name END,
  created_at = MIN(video_online_origins.created_at, excluded.created_at)`,
		canonicalID, duplicateID)
	return err
}

func restoreOnlineOriginsTx(ctx context.Context, tx *sql.Tx, videoID string, origins []OnlineOrigin) error {
	for _, origin := range origins {
		origin.VideoID = videoID
		if err := insertVideoOnlineOriginTx(ctx, tx, origin); err != nil {
			return err
		}
	}
	return nil
}

func (c *Catalog) migrateOnlineOrigins(ctx context.Context) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var marker string
	err = tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, onlineOriginBackfillSetting).Scan(&marker)
	if err == nil {
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	rows, err := tx.QueryContext(ctx, `
SELECT id, source_id, episode_id
  FROM remote_upload_jobs
 WHERE source_kind = 'online'
   AND COALESCE(item_id, '') = ''
   AND COALESCE(source_id, '') != ''
   AND COALESCE(episode_id, '') != ''`)
	if err != nil {
		return err
	}
	type missingItemID struct {
		jobID     string
		sourceID  string
		episodeID string
	}
	var missing []missingItemID
	for rows.Next() {
		var item missingItemID
		if err := rows.Scan(&item.jobID, &item.sourceID, &item.episodeID); err != nil {
			rows.Close()
			return err
		}
		missing = append(missing, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range missing {
		_, err := tx.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET item_id = ?
 WHERE id = ? AND COALESCE(item_id, '') = ''`,
			onlineItemID(item.sourceID, "", item.episodeID), item.jobID)
		if err != nil {
			return err
		}
	}

	_, err = tx.ExecContext(ctx, `
INSERT OR IGNORE INTO video_online_origins (
  video_id, source_id, item_id, episode_id, origin_url,
  author_id, author_name, created_at
)
SELECT j.completed_video_id, j.source_id,
       CASE
         WHEN COALESCE(j.item_id, '') != '' THEN j.item_id
         WHEN j.source_id = '51cg1' AND instr(j.episode_id, ':') > 0
           THEN substr(j.episode_id, 1, instr(j.episode_id, ':') - 1)
         ELSE j.episode_id
       END,
       j.episode_id, '', '', '',
       CASE
         WHEN j.finished_at > 0 THEN j.finished_at
         WHEN j.updated_at > 0 THEN j.updated_at
         ELSE j.created_at
       END
  FROM remote_upload_jobs j
  JOIN videos v ON v.id = j.completed_video_id
 WHERE j.source_kind = 'online'
   AND j.state = 'completed'
   AND COALESCE(j.source_id, '') != ''
   AND COALESCE(j.episode_id, '') != ''
   AND COALESCE(j.completed_video_id, '') != ''`)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO settings(key, value, updated_at) VALUES(?, '1', ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		onlineOriginBackfillSetting, time.Now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// SearchDownloadSources reads only identifiers. Keep disabled, hidden and
// orphaned downloads distinct from files with no download record.
func (c *Catalog) SearchDownloadSources(ctx context.Context) (map[string][]string, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT DISTINCT o.video_id, CASE WHEN v.id IS NOT NULL AND COALESCE(v.hidden,0)=0 THEN o.source_id ELSE '' END FROM video_online_origins o LEFT JOIN videos v ON v.id=o.video_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, source string
		if err := rows.Scan(&id, &source); err != nil {
			return nil, err
		}
		out[id] = append(out[id], source)
	}
	return out, rows.Err()
}
