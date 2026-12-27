CREATE TABLE v2_works (
    work_id TEXT PRIMARY KEY,
    resource_id TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL,
    category TEXT NOT NULL,
    tree_category TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    sensitivity TEXT NOT NULL CHECK (sensitivity = 'normal'),
    status TEXT NOT NULL CHECK (status = 'active'),
    subject_id TEXT NOT NULL DEFAULT '',
    series_id TEXT NOT NULL DEFAULT '',
    parent_work_id TEXT NOT NULL DEFAULT '',
    flags_json TEXT NOT NULL DEFAULT '[]',
    target_rel TEXT NOT NULL DEFAULT '',
    item_count INTEGER NOT NULL DEFAULT 0 CHECK (item_count >= 0),
    item_bytes INTEGER NOT NULL DEFAULT 0 CHECK (item_bytes >= 0)
);

CREATE TABLE v2_work_items (
    item_id TEXT PRIMARY KEY,
    work_id TEXT NOT NULL REFERENCES v2_works(work_id) ON DELETE CASCADE,
    item_key TEXT NOT NULL,
    media_type TEXT NOT NULL,
    file_name TEXT NOT NULL,
    path TEXT NOT NULL UNIQUE,
    size_bytes INTEGER NOT NULL DEFAULT 0,
    mtime_ns INTEGER NOT NULL DEFAULT 0,
    inode INTEGER NOT NULL DEFAULT 0,
    dev INTEGER NOT NULL DEFAULT 0,
    mode INTEGER NOT NULL DEFAULT 0,
    uid INTEGER NOT NULL DEFAULT 0,
    gid INTEGER NOT NULL DEFAULT 0,
    phase TEXT NOT NULL DEFAULT '',
    UNIQUE (work_id, item_key)
);
CREATE INDEX idx_v2_work_items_work ON v2_work_items(work_id);
CREATE INDEX idx_v2_work_items_media_type ON v2_work_items(media_type);

CREATE TABLE v2_path_mappings (
    legacy_rel TEXT PRIMARY KEY,
    legacy_file_id TEXT NOT NULL UNIQUE,
    legacy_video_id TEXT NOT NULL,
    legacy_drive_id TEXT NOT NULL,
    new_rel TEXT NOT NULL UNIQUE,
    resource_id TEXT NOT NULL DEFAULT '',
    sensitivity TEXT NOT NULL,
    status TEXT NOT NULL,
    origin TEXT NOT NULL,
    phase TEXT NOT NULL DEFAULT '',
    previous_path TEXT NOT NULL DEFAULT '',
    display_eligible INTEGER NOT NULL DEFAULT 0 CHECK (display_eligible IN (0, 1)),
    protected INTEGER NOT NULL DEFAULT 1 CHECK (protected IN (0, 1))
);
CREATE INDEX idx_v2_path_mappings_file_id ON v2_path_mappings(legacy_file_id);
CREATE INDEX idx_v2_path_mappings_video_id ON v2_path_mappings(legacy_video_id);
CREATE INDEX idx_v2_path_mappings_new_rel ON v2_path_mappings(new_rel);
CREATE INDEX idx_v2_path_mappings_resource ON v2_path_mappings(resource_id);
CREATE INDEX idx_v2_path_mappings_eligible ON v2_path_mappings(display_eligible);

CREATE TABLE v2_import_runs (
    run_id INTEGER PRIMARY KEY AUTOINCREMENT,
    mode TEXT NOT NULL,
    manifest_sha256 TEXT NOT NULL,
    manifest_bytes INTEGER NOT NULL,
    status TEXT NOT NULL,
    started_at TEXT NOT NULL,
    finished_at TEXT NOT NULL,
    works_count INTEGER NOT NULL,
    items_count INTEGER NOT NULL,
    mappings_count INTEGER NOT NULL,
    summary_json TEXT NOT NULL
);

CREATE TABLE v2_dataset_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    active_run_id INTEGER NOT NULL REFERENCES v2_import_runs(run_id),
    manifest_sha256 TEXT NOT NULL,
    manifest_bytes INTEGER NOT NULL,
    imported_at TEXT NOT NULL,
    schema_version INTEGER NOT NULL,
    works_count INTEGER NOT NULL,
    items_count INTEGER NOT NULL,
    mappings_count INTEGER NOT NULL,
    summary_json TEXT NOT NULL
);
