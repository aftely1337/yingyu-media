-- Video playback progress, revision clock and generated compatibility assets.
-- Progress and asset rows intentionally declare no foreign keys: v2import
-- rebuilds display tables, while per-user progress and reusable playback
-- copies survive reimports and are filtered against currently visible video
-- items when read or served.
CREATE TABLE v2_video_progress (
    user_id INTEGER NOT NULL CHECK (user_id > 0),
    work_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    position_ms INTEGER NOT NULL CHECK (position_ms >= 0),
    duration_ms INTEGER NOT NULL CHECK (duration_ms >= 0),
    finished INTEGER NOT NULL DEFAULT 0 CHECK (finished IN (0, 1)),
    revision INTEGER NOT NULL CHECK (revision > 0),
    updated_at TEXT NOT NULL,
    PRIMARY KEY (user_id, item_id)
);
CREATE INDEX idx_v2_video_progress_user_updated ON v2_video_progress(user_id, updated_at DESC);
CREATE INDEX idx_v2_video_progress_work ON v2_video_progress(user_id, work_id);

-- One monotonic revision per user and work. Episode switches advance the same
-- clock, so a delayed request from an earlier episode cannot overwrite or
-- reorder newer progress after a rapid switch.
CREATE TABLE v2_video_progress_clock (
    user_id INTEGER NOT NULL CHECK (user_id > 0),
    work_id TEXT NOT NULL,
    last_revision INTEGER NOT NULL CHECK (last_revision > 0),
    updated_at TEXT NOT NULL,
    PRIMARY KEY (user_id, work_id)
);

CREATE TABLE v2_video_assets (
    item_id TEXT NOT NULL,
    source_signature TEXT NOT NULL,
    status TEXT NOT NULL,
    local_path TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    completed_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (item_id, source_signature)
);
CREATE INDEX idx_v2_video_assets_status ON v2_video_assets(status, updated_at);
