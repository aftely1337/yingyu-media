ALTER TABLE v2_work_items ADD COLUMN ordinal INTEGER NOT NULL DEFAULT 0;

CREATE INDEX idx_v2_work_items_work_ordinal ON v2_work_items(work_id, ordinal);
CREATE INDEX idx_v2_works_kind ON v2_works(kind);
CREATE INDEX idx_v2_works_category ON v2_works(category);
CREATE INDEX idx_v2_works_tree_category ON v2_works(tree_category);
CREATE INDEX idx_v2_works_subject ON v2_works(subject_id);
CREATE INDEX idx_v2_works_series ON v2_works(series_id);
CREATE INDEX idx_v2_works_parent ON v2_works(parent_work_id);
CREATE INDEX idx_v2_works_title ON v2_works(title);

CREATE TABLE v2_subjects (
    subject_id TEXT PRIMARY KEY,
    subject_type TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL DEFAULT '',
    top_level_tag TEXT NOT NULL DEFAULT '',
    author TEXT NOT NULL DEFAULT '',
    main_tag TEXT NOT NULL DEFAULT '',
    work_count INTEGER NOT NULL DEFAULT 0 CHECK (work_count >= 0),
    collection_count INTEGER NOT NULL DEFAULT 0 CHECK (collection_count >= 0),
    item_count INTEGER NOT NULL DEFAULT 0 CHECK (item_count >= 0),
    item_bytes INTEGER NOT NULL DEFAULT 0 CHECK (item_bytes >= 0)
);
CREATE INDEX idx_v2_subjects_type ON v2_subjects(subject_type);
CREATE INDEX idx_v2_subjects_name ON v2_subjects(display_name);

CREATE TABLE v2_subject_works (
    subject_id TEXT NOT NULL REFERENCES v2_subjects(subject_id) ON DELETE CASCADE,
    work_id TEXT NOT NULL REFERENCES v2_works(work_id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (subject_id, work_id)
);
CREATE INDEX idx_v2_subject_works_work ON v2_subject_works(work_id);

CREATE TABLE v2_series (
    series_id TEXT PRIMARY KEY,
    title TEXT NOT NULL DEFAULT '',
    base_title TEXT NOT NULL DEFAULT '',
    tree_category TEXT NOT NULL DEFAULT '',
    subject_id TEXT NOT NULL DEFAULT '',
    work_count INTEGER NOT NULL DEFAULT 0 CHECK (work_count >= 0),
    item_count INTEGER NOT NULL DEFAULT 0 CHECK (item_count >= 0),
    item_bytes INTEGER NOT NULL DEFAULT 0 CHECK (item_bytes >= 0)
);
CREATE INDEX idx_v2_series_name ON v2_series(title);

CREATE TABLE v2_series_works (
    series_id TEXT NOT NULL REFERENCES v2_series(series_id) ON DELETE CASCADE,
    work_id TEXT NOT NULL REFERENCES v2_works(work_id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (series_id, work_id)
);
CREATE INDEX idx_v2_series_works_work ON v2_series_works(work_id);

CREATE TABLE v2_collections (
    collection_id TEXT PRIMARY KEY REFERENCES v2_works(work_id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    category TEXT NOT NULL,
    tree_category TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    direct_item_count INTEGER NOT NULL DEFAULT 0 CHECK (direct_item_count >= 0),
    direct_item_bytes INTEGER NOT NULL DEFAULT 0 CHECK (direct_item_bytes >= 0),
    member_count INTEGER NOT NULL DEFAULT 0 CHECK (member_count >= 0),
    work_count INTEGER NOT NULL DEFAULT 0 CHECK (work_count >= 0),
    collection_count INTEGER NOT NULL DEFAULT 0 CHECK (collection_count >= 0)
);
CREATE INDEX idx_v2_collections_kind ON v2_collections(kind);
CREATE INDEX idx_v2_collections_category ON v2_collections(category);
CREATE INDEX idx_v2_collections_tree_category ON v2_collections(tree_category);
CREATE INDEX idx_v2_collections_title ON v2_collections(title);

CREATE TABLE v2_collection_works (
    collection_id TEXT NOT NULL REFERENCES v2_collections(collection_id) ON DELETE CASCADE,
    work_id TEXT NOT NULL REFERENCES v2_works(work_id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (collection_id, work_id)
);
CREATE INDEX idx_v2_collection_works_work ON v2_collection_works(work_id);

CREATE TABLE v2_work_relations (
    work_id TEXT NOT NULL REFERENCES v2_works(work_id) ON DELETE CASCADE,
    relation_type TEXT NOT NULL,
    relation_id TEXT NOT NULL,
    relation_title TEXT NOT NULL DEFAULT '',
    primary_work_id TEXT NOT NULL DEFAULT '',
    related_work_id TEXT NOT NULL REFERENCES v2_works(work_id) ON DELETE CASCADE,
    role TEXT NOT NULL DEFAULT '',
    ordinal INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (work_id, relation_type, relation_id, related_work_id)
);
CREATE INDEX idx_v2_work_relations_group ON v2_work_relations(relation_type, relation_id);
CREATE INDEX idx_v2_work_relations_related ON v2_work_relations(related_work_id);
