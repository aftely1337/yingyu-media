package catalog

import (
	"context"
	"errors"
	"strings"
	"time"
)

const (
	PlaybackAssetDirect     = "direct"
	PlaybackAssetProcessing = "processing"
	PlaybackAssetReady      = "ready"
	PlaybackAssetFailed     = "failed"
)

// VideoPlaybackAsset records a browser-compatible playback representation for
// one immutable source signature. It deliberately does not replace the source
// video row, so a generated asset can be discarded and regenerated safely.
type VideoPlaybackAsset struct {
	VideoID         string
	SourceSignature string
	LocalPath       string
	Status          string
	ErrorMessage    string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	CompletedAt     time.Time
}

func (c *Catalog) GetVideoPlaybackAsset(
	ctx context.Context,
	videoID, sourceSignature string,
) (*VideoPlaybackAsset, error) {
	row := c.db.QueryRowContext(ctx, `
SELECT video_id, source_signature, local_path, status, error_message,
       created_at, updated_at, completed_at
  FROM video_playback_assets
 WHERE video_id = ? AND source_signature = ?`,
		strings.TrimSpace(videoID), strings.TrimSpace(sourceSignature))
	return scanVideoPlaybackAsset(row)
}

func (c *Catalog) UpsertVideoPlaybackAsset(
	ctx context.Context,
	asset *VideoPlaybackAsset,
) error {
	if asset == nil {
		return errors.New("catalog: playback asset is nil")
	}
	videoID := strings.TrimSpace(asset.VideoID)
	signature := strings.TrimSpace(asset.SourceSignature)
	status := strings.TrimSpace(asset.Status)
	if videoID == "" || signature == "" || status == "" {
		return errors.New("catalog: playback asset identity and status are required")
	}
	now := time.Now().UnixMilli()
	createdAt := asset.CreatedAt.UnixMilli()
	if asset.CreatedAt.IsZero() {
		createdAt = now
	}
	updatedAt := asset.UpdatedAt.UnixMilli()
	if asset.UpdatedAt.IsZero() {
		updatedAt = now
	}
	completedAt := asset.CompletedAt.UnixMilli()
	_, err := c.db.ExecContext(ctx, `
INSERT INTO video_playback_assets (
  video_id, source_signature, local_path, status, error_message,
  created_at, updated_at, completed_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(video_id, source_signature) DO UPDATE SET
  local_path = excluded.local_path,
  status = excluded.status,
  error_message = excluded.error_message,
  updated_at = excluded.updated_at,
  completed_at = excluded.completed_at`,
		videoID,
		signature,
		strings.TrimSpace(asset.LocalPath),
		status,
		strings.TrimSpace(asset.ErrorMessage),
		createdAt,
		updatedAt,
		completedAt,
	)
	return err
}

func (c *Catalog) DeleteVideoPlaybackAssets(ctx context.Context, videoID string) error {
	_, err := c.db.ExecContext(ctx,
		`DELETE FROM video_playback_assets WHERE video_id = ?`,
		strings.TrimSpace(videoID))
	return err
}

type playbackAssetScanner interface {
	Scan(dest ...any) error
}

func scanVideoPlaybackAsset(row playbackAssetScanner) (*VideoPlaybackAsset, error) {
	asset := &VideoPlaybackAsset{}
	var createdAt, updatedAt, completedAt int64
	if err := row.Scan(
		&asset.VideoID,
		&asset.SourceSignature,
		&asset.LocalPath,
		&asset.Status,
		&asset.ErrorMessage,
		&createdAt,
		&updatedAt,
		&completedAt,
	); err != nil {
		return nil, err
	}
	asset.CreatedAt = playbackAssetTime(createdAt)
	asset.UpdatedAt = playbackAssetTime(updatedAt)
	asset.CompletedAt = playbackAssetTime(completedAt)
	return asset, nil
}

func playbackAssetTime(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(value)
}
