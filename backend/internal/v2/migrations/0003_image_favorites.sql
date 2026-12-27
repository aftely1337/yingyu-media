-- Per-user image favorites live beside the display dataset, not inside it.
-- The table intentionally has no foreign keys to display tables: v2import
-- replaces those tables on every run and favorites must survive reimports.
-- Rows are filtered against currently visible works/items when read.
CREATE TABLE v2_image_favorites (
    user_id INTEGER NOT NULL CHECK (user_id > 0),
    work_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (user_id, item_id)
);

CREATE INDEX idx_v2_image_favorites_user_created ON v2_image_favorites(user_id, created_at DESC);
CREATE INDEX idx_v2_image_favorites_work ON v2_image_favorites(work_id);
