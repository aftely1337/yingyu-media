-- Restore legacy shorts like sentinels before dropping the shared reactions
-- table so a rollback keeps existing likes visible to the old code path.
INSERT OR IGNORE INTO v2_image_favorites (user_id, work_id, item_id, created_at)
SELECT user_id, work_id, 'video:' || item_id, created_at
FROM v2_video_reactions
WHERE reaction = 'like';

DROP TABLE IF EXISTS v2_admin_hidden;
DROP TABLE IF EXISTS v2_video_reactions;
