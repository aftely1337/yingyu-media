-- Shared per-video reactions (like/dislike) and administrator visibility
-- holds. Like user favorites and video progress, these tables intentionally
-- declare no foreign keys: v2import rebuilds display tables on every run, and
-- reactions/holds are keyed by stable work/item ids so they survive reimports.
CREATE TABLE v2_video_reactions (
    user_id INTEGER NOT NULL,
    work_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    reaction TEXT NOT NULL CHECK (reaction IN ('like', 'dislike')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (user_id, item_id)
);
CREATE INDEX idx_v2_video_reactions_item
    ON v2_video_reactions(item_id, reaction, updated_at DESC);
CREATE INDEX idx_v2_video_reactions_work
    ON v2_video_reactions(work_id, item_id);

-- Move the earlier shorts like sentinel rows out of v2_image_favorites so
-- there is one authoritative like source for the flat grid, detail page and
-- shorts feed. Sentinel rows never matched image/work favorites joins.
INSERT OR IGNORE INTO v2_video_reactions (user_id, work_id, item_id, reaction, created_at, updated_at)
SELECT f.user_id, f.work_id, substr(f.item_id, 7), 'like', f.created_at, f.created_at
FROM v2_image_favorites f
JOIN v2_work_items wi
  ON wi.item_id = substr(f.item_id, 7)
 AND wi.work_id = f.work_id
 AND wi.media_type = 'video'
WHERE substr(f.item_id, 1, 6) = 'video:';
DELETE FROM v2_image_favorites WHERE substr(item_id, 1, 6) = 'video:';

-- Administrator visibility holds. A row with item_id = '' hides the whole
-- work; a row with an item id hides only that video item. Holds are read-side
-- filters only: no media file, item row, progress row or favorite is removed.
CREATE TABLE v2_admin_hidden (
    work_id TEXT NOT NULL,
    item_id TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    hidden_at TEXT NOT NULL,
    hidden_by TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (work_id, item_id)
);
CREATE INDEX idx_v2_admin_hidden_work ON v2_admin_hidden(work_id, item_id);
