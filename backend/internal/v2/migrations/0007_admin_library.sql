-- Manual media-library management overrides live beside the display dataset.
-- Like user favorites/progress, these tables intentionally declare no foreign
-- keys: v2import rebuilds display tables on every run and then reapplies the
-- manual overrides by stable work/item/collection/subject ids. The base_*
-- columns keep the latest imported values so a migration rollback can restore
-- the display tables without deleting or moving any real media file.
CREATE TABLE v2_admin_work_overrides (
    work_id TEXT PRIMARY KEY,
    title TEXT,
    category TEXT,
    tree_category TEXT,
    subject_id TEXT,
    series_id TEXT,
    cover_item_id TEXT,
    base_title TEXT NOT NULL DEFAULT '',
    base_category TEXT NOT NULL DEFAULT '',
    base_tree_category TEXT NOT NULL DEFAULT '',
    base_subject_id TEXT NOT NULL DEFAULT '',
    base_subject_ordinal INTEGER NOT NULL DEFAULT -1,
    base_series_id TEXT NOT NULL DEFAULT '',
    base_series_ordinal INTEGER NOT NULL DEFAULT -1,
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0)
);
CREATE INDEX idx_v2_admin_work_overrides_updated ON v2_admin_work_overrides(updated_at DESC);

CREATE TABLE v2_admin_subject_overrides (
    subject_id TEXT PRIMARY KEY,
    display_name TEXT,
    author TEXT,
    top_level_tag TEXT,
    main_tag TEXT,
    created INTEGER NOT NULL DEFAULT 0 CHECK (created IN (0, 1)),
    base_display_name TEXT NOT NULL DEFAULT '',
    base_author TEXT NOT NULL DEFAULT '',
    base_top_level_tag TEXT NOT NULL DEFAULT '',
    base_main_tag TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0)
);

CREATE TABLE v2_admin_collection_overrides (
    collection_id TEXT PRIMARY KEY,
    title TEXT,
    category TEXT,
    tree_category TEXT,
    base_title TEXT NOT NULL DEFAULT '',
    base_category TEXT NOT NULL DEFAULT '',
    base_tree_category TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0)
);

CREATE TABLE v2_admin_collection_members (
    collection_id TEXT NOT NULL,
    work_id TEXT NOT NULL,
    included INTEGER NOT NULL CHECK (included IN (0, 1)),
    ordinal INTEGER NOT NULL DEFAULT 0 CHECK (ordinal >= 0),
    base_included INTEGER NOT NULL DEFAULT 0 CHECK (base_included IN (0, 1)),
    base_ordinal INTEGER NOT NULL DEFAULT 0 CHECK (base_ordinal >= 0),
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (collection_id, work_id)
);
CREATE INDEX idx_v2_admin_collection_members_collection
    ON v2_admin_collection_members(collection_id, ordinal);

CREATE TABLE v2_admin_scan_runs (
    run_id INTEGER PRIMARY KEY AUTOINCREMENT,
    mode TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('running', 'completed', 'failed')),
    started_at TEXT NOT NULL,
    finished_at TEXT NOT NULL DEFAULT '',
    checked_works INTEGER NOT NULL DEFAULT 0,
    checked_items INTEGER NOT NULL DEFAULT 0,
    checked_collections INTEGER NOT NULL DEFAULT 0,
    checked_overrides INTEGER NOT NULL DEFAULT 0,
    findings_total INTEGER NOT NULL DEFAULT 0,
    findings_new INTEGER NOT NULL DEFAULT 0,
    findings_resolved INTEGER NOT NULL DEFAULT 0,
    media_checked INTEGER NOT NULL DEFAULT 0,
    error_message TEXT NOT NULL DEFAULT '',
    actor TEXT NOT NULL DEFAULT ''
);

CREATE TABLE v2_admin_anomalies (
    anomaly_id TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL,
    work_id TEXT NOT NULL DEFAULT '',
    item_id TEXT NOT NULL DEFAULT '',
    collection_id TEXT NOT NULL DEFAULT '',
    severity TEXT NOT NULL DEFAULT 'warning',
    summary TEXT NOT NULL,
    detail_json TEXT NOT NULL DEFAULT '{}',
    status TEXT NOT NULL CHECK (status IN ('open', 'resolved', 'ignored')),
    first_seen_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    last_run_id INTEGER NOT NULL DEFAULT 0,
    resolved_at TEXT NOT NULL DEFAULT '',
    resolution TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL,
    updated_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_v2_admin_anomalies_status
    ON v2_admin_anomalies(status, kind, last_seen_at DESC);
