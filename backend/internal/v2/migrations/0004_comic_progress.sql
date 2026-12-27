-- Comic reading structure and per-user progress.
-- Chapter/page rows are rebuilt from the display dataset on every import and
-- intentionally declare no foreign keys so the importer can replace them in
-- any order. Progress rows live beside the display dataset with no foreign
-- keys: v2import replaces works/items, while reading progress must survive
-- reimports and is filtered against currently visible rows when read.
CREATE TABLE v2_comic_chapters (
    chapter_id TEXT PRIMARY KEY,
    work_id TEXT NOT NULL,
    chapter_index INTEGER NOT NULL CHECK (chapter_index >= 0),
    title TEXT NOT NULL DEFAULT '',
    page_count INTEGER NOT NULL CHECK (page_count >= 0),
    start_page INTEGER NOT NULL CHECK (start_page >= 0),
    evidence TEXT NOT NULL DEFAULT '',
    UNIQUE (work_id, chapter_index)
);
CREATE INDEX idx_v2_comic_chapters_work ON v2_comic_chapters(work_id, chapter_index);

CREATE TABLE v2_comic_pages (
    page_id TEXT PRIMARY KEY,
    work_id TEXT NOT NULL,
    chapter_id TEXT NOT NULL,
    page_index INTEGER NOT NULL CHECK (page_index >= 0),
    global_index INTEGER NOT NULL CHECK (global_index >= 0),
    UNIQUE (work_id, global_index),
    UNIQUE (chapter_id, page_index)
);
CREATE INDEX idx_v2_comic_pages_work_global ON v2_comic_pages(work_id, global_index);
CREATE INDEX idx_v2_comic_pages_chapter ON v2_comic_pages(chapter_id, page_index);

CREATE TABLE v2_comic_progress (
    user_id INTEGER NOT NULL CHECK (user_id > 0),
    work_id TEXT NOT NULL,
    chapter_id TEXT NOT NULL,
    page_id TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    updated_at TEXT NOT NULL,
    PRIMARY KEY (user_id, work_id)
);
CREATE INDEX idx_v2_comic_progress_user_updated ON v2_comic_progress(user_id, updated_at DESC);
