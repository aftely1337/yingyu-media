-- Unified per-user activity history and clear-history epochs.
-- Like favorites and progress, history lives beside the display dataset with
-- no foreign keys so v2import can replace works/items without dropping user
-- state. Reads join against currently visible rows and filter hidden entries.
-- Progress tables remain the source of truth for continue watching/reading;
-- history is an activity feed and clearing it never touches progress.
CREATE TABLE v2_user_history (
    user_id INTEGER NOT NULL CHECK (user_id > 0),
    work_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('view', 'image', 'comic', 'video')),
    item_id TEXT NOT NULL DEFAULT '',
    activity_at TEXT NOT NULL,
    PRIMARY KEY (user_id, work_id)
);
CREATE INDEX idx_v2_user_history_user_activity
    ON v2_user_history(user_id, activity_at DESC, work_id ASC);

-- The epoch increments on every clear-history request for that user. Stale
-- activity or progress writes that carry an older epoch update their own
-- state (progress/favorites) but cannot recreate cleared history.
CREATE TABLE v2_user_history_state (
    user_id INTEGER PRIMARY KEY CHECK (user_id > 0),
    epoch INTEGER NOT NULL DEFAULT 1 CHECK (epoch >= 1),
    cleared_at TEXT NOT NULL DEFAULT ''
);
