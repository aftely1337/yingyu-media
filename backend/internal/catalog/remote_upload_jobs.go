package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	RemoteUploadQueued      = "queued"
	RemoteUploadDownloading = "downloading"
	RemoteUploadValidating  = "validating"
	RemoteUploadSaving      = "saving"
	RemoteUploadCompleted   = "completed"
	RemoteUploadFailed      = "failed"
	RemoteUploadCanceled    = "canceled"
)

var (
	ErrRemoteUploadCanceled          = errors.New("remote upload was canceled")
	ErrRemoteUploadTerminal          = errors.New("remote upload is already finished")
	ErrRemoteUploadInvalidTransition = errors.New("remote upload state changed")
	ErrRemoteUploadRetryUnavailable  = errors.New("remote upload retry is unavailable")
	ErrOnlineDownloadExists          = errors.New("catalog: online download already exists")
)

const RemoteUploadDefaultDestinationSetting = "remote_upload_default_destination"

type RemoteUploadDestination struct {
	DriveID string `json:"driveId"`
	DirID   string `json:"dirId"`
}

func normalizeRemoteUploadDestination(driveID, dirID string) RemoteUploadDestination {
	driveID = strings.TrimSpace(driveID)
	if driveID == "" {
		driveID = "local-upload"
	}
	dirID = strings.TrimSpace(dirID)
	if dirID == "" {
		dirID = "/"
	}
	return RemoteUploadDestination{DriveID: driveID, DirID: dirID}
}

func (c *Catalog) GetRemoteUploadDefaultDestination(ctx context.Context) (RemoteUploadDestination, error) {
	raw, err := c.GetSetting(ctx, RemoteUploadDefaultDestinationSetting, "")
	if err != nil {
		return RemoteUploadDestination{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return normalizeRemoteUploadDestination("", ""), nil
	}
	var destination RemoteUploadDestination
	if err := json.Unmarshal([]byte(raw), &destination); err != nil {
		return RemoteUploadDestination{}, fmt.Errorf("catalog: decode remote upload destination: %w", err)
	}
	return normalizeRemoteUploadDestination(destination.DriveID, destination.DirID), nil
}

func (c *Catalog) SetRemoteUploadDefaultDestination(ctx context.Context, destination RemoteUploadDestination) error {
	destination = normalizeRemoteUploadDestination(destination.DriveID, destination.DirID)
	raw, err := json.Marshal(destination)
	if err != nil {
		return err
	}
	return c.SetSetting(ctx, RemoteUploadDefaultDestinationSetting, string(raw))
}

type RemoteUploadJob struct {
	MediaPublish     bool
	MediaIdentity    string
	MediaActor       int64
	MediaChoice      string
	ID               string
	SourceKind       string
	SourcePayload    string
	Stage            string
	RetryCount       int
	ManualRetryCount int
	NextAttempt      int64
	Sequence         int64
	SourceURL        string
	SourceLabel      string
	SourceID         string
	ItemID           string
	EpisodeID        string
	OriginURL        string
	AuthorID         string
	AuthorName       string
	TargetDriveID    string
	TargetDirID      string
	RequestedTitle   string
	ResolvedTitle    string
	Tags             []string
	State            string
	BytesDownloaded  int64
	TotalBytes       int64
	CancelRequested  bool
	ErrorMessage     string
	TempFile         string
	FinalFile        string
	CompletedVideoID string
	CreatedAt        time.Time
	StartedAt        time.Time
	UpdatedAt        time.Time
	FinishedAt       time.Time
}

func (j *RemoteUploadJob) Terminal() bool {
	if j == nil {
		return false
	}
	switch j.State {
	case RemoteUploadCompleted, RemoteUploadFailed, RemoteUploadCanceled:
		return true
	default:
		return false
	}
}

func (j *RemoteUploadJob) CanCancel() bool {
	return j != nil && !j.Terminal() && !j.CancelRequested
}

func (j *RemoteUploadJob) CanRetry() bool {
	return j != nil &&
		j.State == RemoteUploadFailed &&
		j.SourceKind == "online" &&
		strings.TrimSpace(j.SourceID) != "" &&
		strings.TrimSpace(j.EpisodeID) != ""
}

type RemoteUploadQuery struct {
	Limit  int
	Before int64
	State  string
	Search string
}

type RemoteUploadSummary struct {
	Total        int `json:"total"`
	Active       int `json:"active"`
	Completed    int `json:"completed"`
	Failed       int `json:"failed"`
	Canceled     int `json:"canceled"`
	Retryable    int `json:"retryable"`
	RetryWaiting int `json:"retryWaiting"`
}

type RemoteUploadPage struct {
	Jobs       []*RemoteUploadJob  `json:"jobs"`
	Total      int                 `json:"total"`
	NextCursor int64               `json:"nextCursor"`
	Summary    RemoteUploadSummary `json:"summary"`
}

const (
	remoteUploadActiveSQL    = `state IN ('queued', 'downloading', 'validating', 'saving')`
	remoteUploadRetryWaitSQL = `state = 'queued' AND stage = 'retry_wait'`
	// Match strings.TrimSpace in CanRetry and the effective title shown by the API.
	remoteUploadWhitespaceSQL = `char(9,10,11,12,13,32,133,160,5760,8192,8193,8194,8195,8196,8197,8198,8199,8200,8201,8202,8232,8233,8239,8287,12288)`
	remoteUploadRetryableSQL  = `state = 'failed' AND source_kind = 'online'
 AND trim(source_id, ` + remoteUploadWhitespaceSQL + `) <> ''
 AND trim(episode_id, ` + remoteUploadWhitespaceSQL + `) <> ''`
)

type RemoteUploadCleanupRef struct {
	JobID         string
	TempFile      string
	FinalFile     string
	TargetDriveID string
	TargetDirID   string
}

func (c *Catalog) CreateRemoteUploadJob(
	ctx context.Context,
	id, sourceURL, sourceLabel, requestedTitle string,
	tags []string,
) (*RemoteUploadJob, error) {
	return c.CreateRemoteUploadJobWithDestination(
		ctx, id, sourceURL, sourceLabel, requestedTitle, tags, normalizeRemoteUploadDestination("", ""),
	)
}

func (c *Catalog) CreateRemoteUploadJobWithDestination(
	ctx context.Context,
	id, sourceURL, sourceLabel, requestedTitle string,
	tags []string,
	destination RemoteUploadDestination,
) (*RemoteUploadJob, error) {
	return c.CreateMediaURLJob(ctx, id, sourceURL, sourceLabel, requestedTitle, tags, destination, "", 0, "", false)
}

func (c *Catalog) CreateMediaURLJob(ctx context.Context, id, sourceURL, sourceLabel, requestedTitle string, tags []string, destination RemoteUploadDestination, payload string, actor int64, choice string, publish bool) (*RemoteUploadJob, error) {
	tags = uniqueStrings(cleanLabels(tags))
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	destination = normalizeRemoteUploadDestination(destination.DriveID, destination.DirID)
	_, err = c.db.ExecContext(ctx, `
INSERT INTO remote_upload_jobs (
  id, source_url, source_label, target_drive_id, target_dir_id,
  requested_title, tags, state, created_at, updated_at, source_payload,media_actor,media_choice,media_publish
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		id,
		strings.TrimSpace(sourceURL),
		strings.TrimSpace(sourceLabel),
		destination.DriveID,
		destination.DirID,
		strings.TrimSpace(requestedTitle),
		string(tagsJSON),
		RemoteUploadQueued,
		now,
		now, payload, actor, choice, publish,
	)
	if err != nil {
		return nil, err
	}
	job, err := c.GetRemoteUploadJob(ctx, id)
	if err == nil && (job.MediaActor != actor || job.MediaChoice != choice || job.MediaPublish != publish) {
		return nil, ErrRemoteUploadInvalidTransition
	}
	return job, err
}

func (c *Catalog) MediaKeyPath() string { return c.mediaKeyPath }

// CreateOnlineSourceUploadJob queues a download that resolves its media URL at
// execution time. The persistent row deliberately stores only stable source
// and episode identifiers, never expiring upstream URLs or request headers.
func (c *Catalog) CreateOnlineSourceUploadJob(
	ctx context.Context,
	id, sourceID, episodeID, sourceLabel, requestedTitle string,
	tags []string,
) (*RemoteUploadJob, error) {
	return c.CreateOnlineSourceUploadJobWithDestination(
		ctx, id, sourceID, episodeID, sourceLabel, requestedTitle, tags,
		normalizeRemoteUploadDestination("", ""),
	)
}

func (c *Catalog) CreateOnlineSourceUploadJobWithDestination(
	ctx context.Context,
	id, sourceID, episodeID, sourceLabel, requestedTitle string,
	tags []string,
	destination RemoteUploadDestination,
) (*RemoteUploadJob, error) {
	return c.CreateOnlineSourceUploadJobWithOrigin(
		ctx, id, sourceID, episodeID, sourceLabel, requestedTitle, tags,
		OnlineUploadMetadata{}, destination,
	)
}

func (c *Catalog) CreateOnlineSourceUploadJobWithOrigin(
	ctx context.Context,
	id, sourceID, episodeID, sourceLabel, requestedTitle string,
	tags []string,
	metadata OnlineUploadMetadata,
	destination RemoteUploadDestination,
) (*RemoteUploadJob, error) {
	sourceID = strings.TrimSpace(sourceID)
	episodeID = strings.TrimSpace(episodeID)
	metadata.ItemID = onlineItemID(sourceID, metadata.ItemID, episodeID)
	tags = uniqueStrings(cleanLabels(tags))
	tagsJSON, err := json.Marshal(tags)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	destination = normalizeRemoteUploadDestination(destination.DriveID, destination.DirID)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if sourceID != "" && episodeID != "" {
		exists, err := onlineDownloadExistsTx(ctx, tx, sourceID, episodeID)
		if err != nil {
			return nil, err
		}
		if exists {
			return nil, ErrOnlineDownloadExists
		}
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO remote_upload_jobs (
  id, source_kind, source_url, source_label, source_id, item_id, episode_id,
  origin_url, author_id, author_name, target_drive_id, target_dir_id,
  requested_title, tags, state, created_at, updated_at
) VALUES (?, 'online', '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id,
		strings.TrimSpace(sourceLabel),
		sourceID,
		metadata.ItemID,
		episodeID,
		strings.TrimSpace(metadata.OriginURL),
		strings.TrimSpace(metadata.AuthorID),
		strings.TrimSpace(metadata.AuthorName),
		destination.DriveID,
		destination.DirID,
		strings.TrimSpace(requestedTitle),
		string(tagsJSON),
		RemoteUploadQueued,
		now,
		now,
	)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c.GetRemoteUploadJob(ctx, id)
}

func (c *Catalog) GetRemoteUploadJob(ctx context.Context, id string) (*RemoteUploadJob, error) {
	row := c.db.QueryRowContext(ctx, `
SELECT `+remoteUploadJobCols+`
  FROM remote_upload_jobs
 WHERE id = ?`,
		strings.TrimSpace(id))
	return scanRemoteUploadJob(row)
}

func (c *Catalog) ListRemoteUploadJobs(ctx context.Context, limit int) ([]*RemoteUploadJob, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := c.db.QueryContext(ctx, `
SELECT `+remoteUploadJobCols+`
  FROM remote_upload_jobs
 WHERE source_kind IN ('http', 'online')
 ORDER BY sequence DESC
 LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*RemoteUploadJob, 0, limit)
	for rows.Next() {
		job, err := scanRemoteUploadJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, rows.Err()
}

// QueryRemoteUploadJobs reads the global summary, filtered total and keyset page
// from one snapshot. Cursor and filters never narrow the global summary.
func (c *Catalog) QueryRemoteUploadJobs(ctx context.Context, query RemoteUploadQuery) (*RemoteUploadPage, error) {
	if query.Limit <= 0 {
		query.Limit = 20
	}
	where := `source_kind IN ('http', 'online')`
	args := []any{}
	switch query.State {
	case "":
	case "active":
		where += ` AND (` + remoteUploadActiveSQL + `)`
	case "retryable":
		where += ` AND (` + remoteUploadRetryableSQL + `)`
	case "retry_wait":
		where += ` AND (` + remoteUploadRetryWaitSQL + `)`
	case RemoteUploadCompleted, RemoteUploadFailed, RemoteUploadCanceled:
		where += ` AND state = ?`
		args = append(args, query.State)
	default:
		return nil, fmt.Errorf("catalog: unsupported remote upload state %q", query.State)
	}
	if query.Search != "" {
		where += ` AND (
 instr(lower(COALESCE(NULLIF(trim(resolved_title, ` + remoteUploadWhitespaceSQL + `), ''),
                      trim(requested_title, ` + remoteUploadWhitespaceSQL + `))), lower(?)) > 0
 OR instr(lower(source_label), lower(?)) > 0
 OR instr(lower(error_message), lower(?)) > 0)`
		args = append(args, query.Search, query.Search, query.Search)
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	page := &RemoteUploadPage{Jobs: []*RemoteUploadJob{}}
	summary := &page.Summary
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*),
 COUNT(CASE WHEN `+remoteUploadActiveSQL+` THEN 1 END),
 COUNT(CASE WHEN state = 'completed' THEN 1 END),
 COUNT(CASE WHEN state = 'failed' THEN 1 END),
 COUNT(CASE WHEN state = 'canceled' THEN 1 END),
 COUNT(CASE WHEN `+remoteUploadRetryableSQL+` THEN 1 END),
 COUNT(CASE WHEN `+remoteUploadRetryWaitSQL+` THEN 1 END)
 FROM remote_upload_jobs WHERE source_kind IN ('http', 'online')`).Scan(
		&summary.Total, &summary.Active, &summary.Completed, &summary.Failed,
		&summary.Canceled, &summary.Retryable, &summary.RetryWaiting,
	); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM remote_upload_jobs WHERE `+where, args...).Scan(&page.Total); err != nil {
		return nil, err
	}
	if query.Before != 0 {
		where += ` AND sequence < ?`
		args = append(args, query.Before)
	}
	args = append(args, query.Limit)
	rows, err := tx.QueryContext(ctx, `SELECT `+remoteUploadJobCols+`
 FROM remote_upload_jobs WHERE `+where+` ORDER BY sequence DESC LIMIT (? + 1)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		job, err := scanRemoteUploadJob(rows)
		if err != nil {
			return nil, err
		}
		page.Jobs = append(page.Jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(page.Jobs) > query.Limit {
		page.Jobs = page.Jobs[:query.Limit]
		page.NextCursor = page.Jobs[len(page.Jobs)-1].Sequence
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return page, nil
}

// ClaimNextRemoteUploadJob atomically takes the oldest queued job. Only one
// worker is started in production, but the conditional UPDATE also keeps this
// safe if startup code is accidentally invoked twice.
func (c *Catalog) ClaimNextRemoteUploadJob(ctx context.Context) (*RemoteUploadJob, error) {
	return c.ClaimNextImportJob(ctx, true)
}

func (c *Catalog) ClaimNextImportJob(ctx context.Context, allowTelegram bool) (*RemoteUploadJob, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var id string
	err = tx.QueryRowContext(ctx, `
SELECT id
  FROM remote_upload_jobs
 WHERE state = ? AND stage <> 'paused' AND cancel_requested = 0 AND next_attempt <= ?
 AND (source_kind IN ('http', 'online') OR (source_kind = 'telegram' AND ?))
 ORDER BY sequence ASC
 LIMIT 1`, RemoteUploadQueued, time.Now().UnixMilli(), allowTelegram).Scan(&id)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	res, err := tx.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = ?,
       bytes_downloaded = CASE WHEN source_kind='http' AND source_payload LIKE '{%' THEN bytes_downloaded ELSE 0 END,
       total_bytes = CASE WHEN source_kind='http' AND source_payload LIKE '{%' THEN total_bytes ELSE 0 END,
       error_message = '',
       temp_file = '',
       final_file = '',
       completed_video_id = '',
       started_at = ?,
       updated_at = ?
 WHERE id = ? AND state = ? AND cancel_requested = 0`,
		RemoteUploadDownloading, now, now, id, RemoteUploadQueued)
	if err != nil {
		return nil, err
	}
	if affected, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if affected != 1 {
		return nil, ErrRemoteUploadInvalidTransition
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c.GetRemoteUploadJob(ctx, id)
}

func (c *Catalog) SetRemoteUploadTempFile(ctx context.Context, id, tempFile string) error {
	return c.updateActiveRemoteUpload(ctx, id, `
temp_file = ?, updated_at = ?`, filepathBaseOnly(tempFile), time.Now().UnixMilli())
}

func (c *Catalog) UpdateRemoteUploadProgress(ctx context.Context, id string, downloaded, total int64) error {
	if downloaded < 0 {
		downloaded = 0
	}
	if total < 0 {
		total = 0
	}
	return c.updateActiveRemoteUpload(ctx, id, `
bytes_downloaded = ?, total_bytes = ?, updated_at = ?`,
		downloaded, total, time.Now().UnixMilli())
}

func (c *Catalog) TransitionRemoteUploadJob(ctx context.Context, id, from, to string) error {
	now := time.Now().UnixMilli()
	res, err := c.db.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = ?, updated_at = ?
 WHERE id = ? AND state = ? AND stage <> 'paused' AND cancel_requested = 0`,
		to, now, id, from)
	if err != nil {
		return err
	}
	if affected, err := res.RowsAffected(); err != nil {
		return err
	} else if affected == 1 {
		return nil
	}
	return c.remoteUploadTransitionError(ctx, id)
}

func (c *Catalog) PrepareRemoteUploadSaving(
	ctx context.Context,
	id, tempFile, finalFile, videoID, resolvedTitle string,
) error {
	return c.updateActiveRemoteUpload(ctx, id, `
temp_file = ?, final_file = ?, completed_video_id = ?,
resolved_title = ?, updated_at = ?`,
		filepathBaseOnly(tempFile),
		filepathBaseOnly(finalFile),
		strings.TrimSpace(videoID),
		strings.TrimSpace(resolvedTitle),
		time.Now().UnixMilli(),
	)
}

// FinalizeRemoteUpload atomically publishes an acquired video, its tags, and
// the completed job. The caller has already made its source file durable.
func (c *Catalog) FinalizeRemoteUpload(
	ctx context.Context,
	jobID string,
	video *Video,
	manualTags []string,
	autoTags []TagAssignment,
) error {
	return c.FinalizeMediaDownload(ctx, jobID, video, manualTags, autoTags, "")
}

func (c *Catalog) FinalizeMediaDownload(ctx context.Context, jobID string, video *Video, manualTags []string, autoTags []TagAssignment, identity string) error {
	if video == nil {
		return errors.New("catalog: remote upload video is nil")
	}
	manualTags = uniqueStrings(cleanLabels(manualTags))

	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var state, sourceKind, sourceID, itemID, episodeID, originURL, authorID, authorName string
	var cancelRequested int
	if err := tx.QueryRowContext(ctx, `
SELECT state, cancel_requested, source_kind, source_id, item_id, episode_id,
       origin_url, author_id, author_name
  FROM remote_upload_jobs
 WHERE id = ?`, jobID).Scan(
		&state, &cancelRequested, &sourceKind, &sourceID, &itemID, &episodeID,
		&originURL, &authorID, &authorName,
	); err != nil {
		return err
	}
	if cancelRequested != 0 {
		return ErrRemoteUploadCanceled
	}
	if state != RemoteUploadSaving {
		return ErrRemoteUploadInvalidTransition
	}

	if video.DriveID == TelegramLocalDriveID {
		var owner, directory string
		if err := tx.QueryRowContext(ctx, `SELECT job_id,directory FROM telegram_local_files WHERE file_id=?`, video.FileID).Scan(&owner, &directory); err != nil {
			return err
		}
		if owner != jobID || sourceKind != "telegram" {
			return errors.New("catalog: TG file belongs to another import")
		}
		if directory == "" {
			directory = TelegramLibraryRootID
		}
		video.ParentID, video.DirName = directory, directory
	}
	type assignment struct {
		tagID    int64
		label    string
		source   string
		evidence string
	}
	assignments := make([]assignment, 0, len(manualTags)+len(autoTags))
	seen := make(map[string]struct{})
	if sourceKind == "telegram" {
		tag, err := ensureTelegramTagTx(ctx, tx)
		if err != nil {
			return err
		}
		seen[strings.ToLower(tag.Label)] = struct{}{}
		assignments = append(assignments, assignment{
			tagID: tag.ID, label: tag.Label, source: "telegram", evidence: "Telegram 视频导入",
		})
	}
	if len(manualTags) > 0 {
		for _, label := range manualTags {
			tag, err := getTagByLabelTxRaw(ctx, tx, label)
			if err != nil {
				return err
			}
			key := strings.ToLower(tag.Label)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			assignments = append(assignments, assignment{
				tagID:  tag.ID,
				label:  tag.Label,
				source: "manual",
			})
		}
	} else {
		for _, item := range autoTags {
			label := cleanTagLabel(item.Label)
			if label == "" {
				continue
			}
			tag, err := getTagByLabelTxRaw(ctx, tx, label)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			key := strings.ToLower(tag.Label)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			assignments = append(assignments, assignment{
				tagID:    tag.ID,
				label:    tag.Label,
				source:   normalizeVideoTagSource(item.Source),
				evidence: item.Evidence,
			})
		}
	}

	labels := make([]string, 0, len(assignments))
	for _, item := range assignments {
		labels = append(labels, item.label)
	}
	tagsJSON, err := json.Marshal(labels)
	if err != nil {
		return err
	}

	now := time.Now()
	if video.CreatedAt.IsZero() {
		video.CreatedAt = now
	}
	if video.PublishedAt.IsZero() {
		video.PublishedAt = now
	}
	video.UpdatedAt = now
	manual := 0
	if len(manualTags) > 0 {
		manual = 1
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO videos (
  id, drive_id, file_id, file_name, parent_id, dir_name, fingerprint_status,
  title, author, tags, size_bytes, ext,
  thumbnail_status, preview_status, tags_manual,
  published_at, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?, ?, 'pending', 'pending', ?, ?, ?, ?)`,
		video.ID,
		video.DriveID,
		video.FileID,
		video.FileName,
		video.ParentID,
		video.DirName,
		video.Title,
		video.Author,
		string(tagsJSON),
		video.Size,
		video.Ext,
		manual,
		video.PublishedAt.UnixMilli(),
		video.CreatedAt.UnixMilli(),
		video.UpdatedAt.UnixMilli(),
	)
	if err != nil {
		return err
	}
	if sourceKind == "online" && strings.TrimSpace(sourceID) != "" && strings.TrimSpace(episodeID) != "" {
		if err := insertVideoOnlineOriginTx(ctx, tx, OnlineOrigin{
			VideoID:    video.ID,
			SourceID:   strings.TrimSpace(sourceID),
			ItemID:     onlineItemID(sourceID, itemID, episodeID),
			EpisodeID:  strings.TrimSpace(episodeID),
			OriginURL:  strings.TrimSpace(originURL),
			AuthorID:   strings.TrimSpace(authorID),
			AuthorName: strings.TrimSpace(authorName),
			CreatedAt:  now,
		}); err != nil {
			return err
		}
	}
	for _, item := range assignments {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO video_tags (video_id, tag_id, source, evidence, created_at)
VALUES (?, ?, ?, ?, ?)`,
			video.ID, item.tagID, item.source, item.evidence, now.UnixMilli()); err != nil {
			return err
		}
	}

	res, err := tx.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = ?,
       source_url = '',
       source_payload = CASE WHEN source_kind='http' THEN '' ELSE source_payload END,
       resolved_title = ?, media_identity=?, stage=CASE WHEN media_publish=1 THEN 'library_pending' ELSE stage END,
       bytes_downloaded = ?,
       total_bytes = CASE WHEN total_bytes > 0 THEN total_bytes ELSE ? END,
       cancel_requested = 0,
       error_message = '',
       temp_file = '',
       final_file = '',
       completed_video_id = ?,
       updated_at = ?,
       finished_at = ?
 WHERE id = ? AND state = ? AND cancel_requested = 0`,
		RemoteUploadCompleted,
		video.Title, identity,
		video.Size,
		video.Size,
		video.ID,
		now.UnixMilli(),
		now.UnixMilli(),
		jobID,
		RemoteUploadSaving,
	)
	if err != nil {
		return err
	}
	if affected, err := res.RowsAffected(); err != nil {
		return err
	} else if affected != 1 {
		return ErrRemoteUploadInvalidTransition
	}
	if _, err := tx.ExecContext(ctx, `UPDATE telegram_files SET video_id = ? WHERE job_id = ?`, video.ID, jobID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	video.Tags = labels
	return nil
}

func (c *Catalog) FailRemoteUploadJob(ctx context.Context, id, message string) error {
	return c.finishRemoteUploadJob(ctx, id, RemoteUploadFailed, message)
}

func (c *Catalog) MarkRemoteUploadCanceled(ctx context.Context, id string) error {
	return c.finishRemoteUploadJob(ctx, id, RemoteUploadCanceled, "")
}

func (c *Catalog) finishRemoteUploadJob(ctx context.Context, id, state, message string) error {
	now := time.Now().UnixMilli()
	res, err := c.db.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = CASE WHEN cancel_requested = 1 THEN ? ELSE ? END,
       stage = CASE WHEN source_kind='http' AND stage='paused' THEN '' ELSE stage END,
       source_url = '',
       source_payload = CASE WHEN source_kind='http' THEN '' ELSE source_payload END,
       cancel_requested = 0,
       error_message = CASE WHEN cancel_requested = 1 THEN '' ELSE ? END,
       temp_file = '',
       final_file = '',
       completed_video_id = '',
       updated_at = ?,
       finished_at = ?
 WHERE id = ? AND state NOT IN (?, ?, ?)`,
		RemoteUploadCanceled,
		state,
		strings.TrimSpace(message),
		now,
		now,
		id,
		RemoteUploadCompleted,
		RemoteUploadFailed,
		RemoteUploadCanceled,
	)
	if err != nil {
		return err
	}
	if affected, err := res.RowsAffected(); err != nil {
		return err
	} else if affected == 1 {
		return nil
	}
	return ErrRemoteUploadTerminal
}

// CancelRemoteUploadJob immediately cancels queued work. Running work records
// cancel_requested first; the manager then aborts the request, cleans files,
// and turns it into the terminal canceled state.
func (c *Catalog) CancelRemoteUploadJob(ctx context.Context, id string) (*RemoteUploadJob, error) {
	now := time.Now().UnixMilli()
	res, err := c.db.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = CASE WHEN state = ? THEN ? ELSE state END,
       stage = CASE WHEN state='queued' AND source_kind='http' AND stage='paused' THEN '' ELSE stage END,
       source_url = CASE WHEN state = ? THEN '' ELSE source_url END,
 source_payload=CASE WHEN state='queued' AND source_kind='http' THEN '' ELSE source_payload END,
       cancel_requested = CASE WHEN state = ? THEN 0 ELSE 1 END,
       error_message = CASE WHEN state = ? THEN '' ELSE error_message END,
       temp_file = CASE WHEN state = ? THEN '' ELSE temp_file END,
       final_file = CASE WHEN state = ? THEN '' ELSE final_file END,
       completed_video_id = CASE WHEN state = ? THEN '' ELSE completed_video_id END,
       updated_at = ?,
       finished_at = CASE WHEN state = ? THEN ? ELSE finished_at END
 WHERE id = ? AND state NOT IN (?, ?, ?)`,
		RemoteUploadQueued, RemoteUploadCanceled,
		RemoteUploadQueued,
		RemoteUploadQueued,
		RemoteUploadQueued,
		RemoteUploadQueued,
		RemoteUploadQueued,
		RemoteUploadQueued,
		now,
		RemoteUploadQueued, now,
		strings.TrimSpace(id),
		RemoteUploadCompleted, RemoteUploadFailed, RemoteUploadCanceled,
	)
	if err != nil {
		return nil, err
	}
	if affected, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if affected != 1 {
		job, getErr := c.GetRemoteUploadJob(ctx, id)
		if getErr != nil {
			return nil, getErr
		}
		if job.Terminal() {
			return nil, ErrRemoteUploadTerminal
		}
		return nil, ErrRemoteUploadInvalidTransition
	}
	return c.GetRemoteUploadJob(ctx, id)
}

// RetryRemoteUploadJob requeues a failed online-source job in place. The
// stable source and episode identifiers remain; transient playback URLs,
// headers, and old artifacts are never restored.
func (c *Catalog) RetryRemoteUploadJob(ctx context.Context, id string) (*RemoteUploadJob, error) {
	id = strings.TrimSpace(id)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var sourceID, episodeID string
	err = tx.QueryRowContext(ctx, `
SELECT source_id, episode_id
  FROM remote_upload_jobs
 WHERE id = ? AND (`+remoteUploadRetryableSQL+`)`,
		id,
	).Scan(&sourceID, &episodeID)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if lookupErr := tx.QueryRowContext(ctx, `SELECT 1 FROM remote_upload_jobs WHERE id = ?`, id).Scan(&exists); lookupErr != nil {
			return nil, lookupErr
		}
		return nil, ErrRemoteUploadRetryUnavailable
	}
	if err != nil {
		return nil, err
	}
	duplicate, err := onlineDownloadExistsTx(ctx, tx, sourceID, episodeID)
	if err != nil {
		return nil, err
	}
	if duplicate {
		return nil, ErrOnlineDownloadExists
	}

	now := time.Now().UnixMilli()
	res, err := tx.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = ?,
       source_url = '',
       resolved_title = '',
       bytes_downloaded = 0,
       total_bytes = 0,
       cancel_requested = 0,
       error_message = '',
       temp_file = '',
       final_file = '',
       completed_video_id = '',
       stage = '',
       retry_count = 0,
       manual_retry_count = manual_retry_count + 1,
       next_attempt = 0,
       started_at = 0,
       updated_at = ?,
       finished_at = 0
 WHERE id = ? AND (`+remoteUploadRetryableSQL+`)`,
		RemoteUploadQueued,
		now,
		id,
	)
	if err != nil {
		return nil, err
	}
	if affected, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if affected != 1 {
		return nil, ErrRemoteUploadRetryUnavailable
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return c.GetRemoteUploadJob(ctx, id)
}

// ListInterruptedRemoteUploadArtifacts is intentionally read-only. Startup
// removes these files before RecoverRemoteUploadJobs clears their names, so a
// permission failure never loses the only durable cleanup reference.
func (c *Catalog) ListInterruptedRemoteUploadArtifacts(ctx context.Context) ([]RemoteUploadCleanupRef, error) {
	rows, err := c.db.QueryContext(ctx, `
SELECT id, temp_file, final_file, target_drive_id, target_dir_id
  FROM remote_upload_jobs
 WHERE state IN (?, ?, ?)`,
		RemoteUploadDownloading, RemoteUploadValidating, RemoteUploadSaving)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []RemoteUploadCleanupRef
	for rows.Next() {
		var ref RemoteUploadCleanupRef
		if err := rows.Scan(&ref.JobID, &ref.TempFile, &ref.FinalFile, &ref.TargetDriveID, &ref.TargetDirID); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return refs, nil
}

// RecoverRemoteUploadJobs runs after interrupted artifacts were cleaned.
// HTTP jobs can retain a verified checkpoint. Jobs whose cancellation was already
// requested become terminal canceled records.
func (c *Catalog) RecoverRemoteUploadJobs(ctx context.Context) ([]RemoteUploadCleanupRef, error) {
	refs, err := c.ListInterruptedRemoteUploadArtifacts(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = ?,
       stage = CASE WHEN source_kind='http' AND stage='paused' THEN '' ELSE stage END,
       source_url = '',
       source_payload = CASE WHEN source_kind='http' THEN '' ELSE source_payload END,
       cancel_requested = 0,
       error_message = '',
       temp_file = '',
       final_file = '',
       completed_video_id = '',
       updated_at = ?,
       finished_at = ?
 WHERE state IN (?, ?, ?) AND cancel_requested = 1`,
		RemoteUploadCanceled,
		now,
		now,
		RemoteUploadDownloading,
		RemoteUploadValidating,
		RemoteUploadSaving,
	); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = ?,
       bytes_downloaded = CASE WHEN source_kind='http' AND source_payload LIKE '{%' THEN bytes_downloaded ELSE 0 END,
       total_bytes = CASE WHEN source_kind='http' AND source_payload LIKE '{%' THEN total_bytes ELSE 0 END,
       cancel_requested = 0,
       error_message = '',
       temp_file = '',
       final_file = '',
       completed_video_id = '',
       started_at = 0,
       updated_at = ?,
       finished_at = 0
 WHERE state IN (?, ?, ?)`,
		RemoteUploadQueued,
		now,
		RemoteUploadDownloading,
		RemoteUploadValidating,
		RemoteUploadSaving,
	); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return refs, nil
}

func (c *Catalog) RequeueRemoteUploadOnShutdown(ctx context.Context, id string) error {
	now := time.Now().UnixMilli()
	_, err := c.db.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET state = CASE WHEN cancel_requested = 1 THEN ? ELSE ? END,
       stage = CASE WHEN cancel_requested=1 AND source_kind='http' AND stage='paused' THEN '' ELSE stage END,
       source_url = CASE WHEN cancel_requested = 1 THEN '' ELSE source_url END,
 source_payload=CASE WHEN cancel_requested=1 AND source_kind='http' THEN '' ELSE source_payload END,
       bytes_downloaded = CASE WHEN source_kind='http' AND source_payload LIKE '{%' THEN bytes_downloaded ELSE 0 END,
       total_bytes = CASE WHEN source_kind='http' AND source_payload LIKE '{%' THEN total_bytes ELSE 0 END,
       cancel_requested = 0,
       error_message = '',
       temp_file = '',
       final_file = '',
       completed_video_id = '',
       started_at = 0,
       updated_at = ?,
       finished_at = CASE WHEN cancel_requested = 1 THEN ? ELSE 0 END
 WHERE id = ? AND state IN (?, ?, ?)`,
		RemoteUploadCanceled,
		RemoteUploadQueued,
		now,
		now,
		id,
		RemoteUploadDownloading,
		RemoteUploadValidating,
		RemoteUploadSaving,
	)
	return err
}

func (c *Catalog) updateActiveRemoteUpload(ctx context.Context, id, setSQL string, args ...any) error {
	args = append(args,
		id,
		RemoteUploadDownloading,
		RemoteUploadValidating,
		RemoteUploadSaving,
	)
	res, err := c.db.ExecContext(ctx, `
UPDATE remote_upload_jobs
   SET `+setSQL+`
 WHERE id = ?
   AND state IN (?, ?, ?)
   AND cancel_requested = 0`, args...)
	if err != nil {
		return err
	}
	if affected, err := res.RowsAffected(); err != nil {
		return err
	} else if affected == 1 {
		return nil
	}
	return c.remoteUploadTransitionError(ctx, id)
}

func (c *Catalog) remoteUploadTransitionError(ctx context.Context, id string) error {
	job, err := c.GetRemoteUploadJob(ctx, id)
	if err != nil {
		return err
	}
	if job.CancelRequested || job.State == RemoteUploadCanceled {
		return ErrRemoteUploadCanceled
	}
	if job.Terminal() {
		return ErrRemoteUploadTerminal
	}
	return ErrRemoteUploadInvalidTransition
}

func filepathBaseOnly(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = strings.ReplaceAll(value, `\`, "/")
	parts := strings.Split(value, "/")
	return parts[len(parts)-1]
}

const remoteUploadJobCols = `
id, source_url, source_label, source_id, item_id, episode_id, origin_url, author_id, author_name,
target_drive_id, target_dir_id,
requested_title, resolved_title, tags, state,
bytes_downloaded, total_bytes, cancel_requested, error_message,
temp_file, final_file, completed_video_id,
created_at, started_at, updated_at, finished_at, source_kind, source_payload, stage, retry_count, manual_retry_count, next_attempt, sequence,media_actor,media_choice,media_publish,media_identity`

func scanRemoteUploadJob(row rowScanner) (*RemoteUploadJob, error) {
	var job RemoteUploadJob
	var tagsJSON string
	var cancelRequested int
	var createdAt, startedAt, updatedAt, finishedAt int64
	if err := row.Scan(
		&job.ID,
		&job.SourceURL,
		&job.SourceLabel,
		&job.SourceID,
		&job.ItemID,
		&job.EpisodeID,
		&job.OriginURL,
		&job.AuthorID,
		&job.AuthorName,
		&job.TargetDriveID,
		&job.TargetDirID,
		&job.RequestedTitle,
		&job.ResolvedTitle,
		&tagsJSON,
		&job.State,
		&job.BytesDownloaded,
		&job.TotalBytes,
		&cancelRequested,
		&job.ErrorMessage,
		&job.TempFile,
		&job.FinalFile,
		&job.CompletedVideoID,
		&createdAt,
		&startedAt,
		&updatedAt,
		&finishedAt,
		&job.SourceKind, &job.SourcePayload, &job.Stage, &job.RetryCount, &job.ManualRetryCount, &job.NextAttempt, &job.Sequence, &job.MediaActor, &job.MediaChoice, &job.MediaPublish, &job.MediaIdentity,
	); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(tagsJSON), &job.Tags); err != nil {
		return nil, fmt.Errorf("catalog: decode remote upload tags: %w", err)
	}
	if job.Tags == nil {
		job.Tags = []string{}
	}
	job.CancelRequested = cancelRequested != 0
	job.CreatedAt = unixMilliTime(createdAt)
	job.StartedAt = unixMilliTime(startedAt)
	job.UpdatedAt = unixMilliTime(updatedAt)
	job.FinishedAt = unixMilliTime(finishedAt)
	return &job, nil
}

func unixMilliTime(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(value)
}

// HTTP checkpoints live only while the job can still consume the partial file.
func (c *Catalog) SaveHTTPCheckpoint(ctx context.Context, id, payload string, done, total int64) error {
	return c.updateActiveRemoteUpload(ctx, id, `source_payload=?, bytes_downloaded=?, total_bytes=?, updated_at=?`, payload, done, total, time.Now().UnixMilli())
}

func (c *Catalog) HTTPCheckpoints(ctx context.Context) ([]RemoteUploadJob, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT id,source_payload FROM remote_upload_jobs WHERE source_kind='http' AND state IN ('queued','downloading') AND cancel_requested=0 AND source_payload LIKE '{%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []RemoteUploadJob
	for rows.Next() {
		var job RemoteUploadJob
		if err := rows.Scan(&job.ID, &job.SourcePayload); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (c *Catalog) SetHTTPPaused(ctx context.Context, id string, paused bool) error {
	stage, states := "paused", "state IN ('queued','downloading') AND stage <> 'paused'"
	if !paused {
		stage, states = "", "state='queued' AND stage='paused'"
	}
	result, err := c.db.ExecContext(ctx, `UPDATE remote_upload_jobs SET stage=?,updated_at=? WHERE id=? AND source_kind='http' AND source_payload <> 'hls' AND cancel_requested=0 AND `+states, stage, time.Now().UnixMilli(), id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrRemoteUploadInvalidTransition
	}
	return nil
}

func (c *Catalog) PauseInterruptedHTTP(ctx context.Context, id string) error {
	return c.updateActiveRemoteUpload(ctx, id, `state='queued', stage='paused', error_message='连接中断，已保留下载进度，请继续下载', temp_file='', updated_at=?`, time.Now().UnixMilli())
}

// Upgrade legacy direct links before any worker or history reader starts.
// Keep publication proof names intact for interrupted saves.
func (c *Catalog) ProtectHTTPJobs(ctx context.Context, protect func(id, source, payload string) (string, string, error)) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE remote_upload_jobs SET cancel_requested=0,stage='',source_url='',source_payload='' WHERE state='canceled' AND error_message='恢复时已取消' AND (cancel_requested<>0 OR stage<>'' OR source_url<>'' OR source_payload<>'')`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE remote_upload_jobs SET stage='',cancel_requested=0 WHERE source_kind='http' AND state IN ('failed','canceled') AND stage='paused'`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE remote_upload_jobs SET source_label='视频直链',requested_title='授权视频',resolved_title=CASE WHEN resolved_title='' THEN '' ELSE '授权视频' END WHERE source_kind='http' AND (instr(source_label,'/')>0 OR instr(source_label,'?')>0)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE remote_upload_jobs SET source_url='',source_payload='' WHERE source_kind='http' AND state IN ('completed','failed','canceled') AND (source_url<>'' OR source_payload<>'')`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,source_url,source_payload FROM remote_upload_jobs WHERE source_kind='http' AND source_url<>'' AND source_url NOT LIKE 'media1:%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var updates []RemoteUploadJob
	for rows.Next() {
		var job RemoteUploadJob
		if err := rows.Scan(&job.ID, &job.SourceURL, &job.SourcePayload); err != nil {
			return err
		}
		updates = append(updates, job)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, job := range updates {
		source, payload, err := protect(job.ID, job.SourceURL, job.SourcePayload)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE remote_upload_jobs SET source_url=?,source_payload=?,requested_title=CASE WHEN requested_title='' THEN '授权视频' ELSE requested_title END WHERE id=?`, source, payload, job.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (c *Catalog) MarkMediaIngested(ctx context.Context, id string, actor int64, previous, proof string) error {
	result, err := c.db.ExecContext(ctx, `UPDATE remote_upload_jobs SET stage='library_ready',updated_at=?,media_identity=? WHERE id=? AND state='completed' AND source_kind='http' AND media_publish=1 AND media_actor=? AND media_identity=? AND stage IN ('library_pending','library_ready','library_reauthorize')`, time.Now().UnixMilli(), proof, id, actor, previous)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrRemoteUploadInvalidTransition
	}
	return nil
}
func (c *Catalog) LibraryDownloads(ctx context.Context) ([]*RemoteUploadJob, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT `+remoteUploadJobCols+` FROM remote_upload_jobs WHERE source_kind='http' AND media_publish=1 AND state='completed' AND stage IN ('library_ready','library_reauthorize')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []*RemoteUploadJob
	for rows.Next() {
		job, err := scanRemoteUploadJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (c *Catalog) RequireMediaApproval(ctx context.Context, job *RemoteUploadJob) error {
	_, err := c.db.ExecContext(ctx, `UPDATE remote_upload_jobs SET stage='library_reauthorize',updated_at=? WHERE id=? AND stage='library_ready' AND media_identity=? AND state='completed' AND media_publish=1`, time.Now().UnixMilli(), job.ID, job.MediaIdentity)
	return err
}
