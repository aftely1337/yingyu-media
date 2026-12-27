-- Restore the display tables to the latest imported base values captured in
-- the override tables, then drop the admin tables. No filesystem operation
-- happens here and no real media file is ever deleted or moved.
UPDATE v2_works
SET title = (SELECT o.base_title FROM v2_admin_work_overrides o WHERE o.work_id = v2_works.work_id),
    category = (SELECT o.base_category FROM v2_admin_work_overrides o WHERE o.work_id = v2_works.work_id),
    tree_category = (SELECT o.base_tree_category FROM v2_admin_work_overrides o WHERE o.work_id = v2_works.work_id),
    subject_id = (SELECT o.base_subject_id FROM v2_admin_work_overrides o WHERE o.work_id = v2_works.work_id),
    series_id = (SELECT o.base_series_id FROM v2_admin_work_overrides o WHERE o.work_id = v2_works.work_id)
WHERE work_id IN (SELECT work_id FROM v2_admin_work_overrides);

DELETE FROM v2_subject_works
WHERE work_id IN (SELECT work_id FROM v2_admin_work_overrides)
  AND subject_id <> (SELECT o.base_subject_id FROM v2_admin_work_overrides o WHERE o.work_id = v2_subject_works.work_id);

INSERT OR IGNORE INTO v2_subject_works (subject_id, work_id, ordinal)
SELECT o.base_subject_id, o.work_id,
       CASE WHEN o.base_subject_ordinal >= 0 THEN o.base_subject_ordinal ELSE 0 END
FROM v2_admin_work_overrides o
JOIN v2_subjects s ON s.subject_id = o.base_subject_id
JOIN v2_works w ON w.work_id = o.work_id
WHERE o.base_subject_id <> '';

DELETE FROM v2_series_works
WHERE work_id IN (SELECT work_id FROM v2_admin_work_overrides)
  AND series_id <> (SELECT o.base_series_id FROM v2_admin_work_overrides o WHERE o.work_id = v2_series_works.work_id);

INSERT OR IGNORE INTO v2_series_works (series_id, work_id, ordinal)
SELECT o.base_series_id, o.work_id,
       CASE WHEN o.base_series_ordinal >= 0 THEN o.base_series_ordinal ELSE 0 END
FROM v2_admin_work_overrides o
JOIN v2_series se ON se.series_id = o.base_series_id
JOIN v2_works w ON w.work_id = o.work_id
WHERE o.base_series_id <> '';

DELETE FROM v2_subject_works
WHERE subject_id IN (SELECT subject_id FROM v2_admin_subject_overrides WHERE created = 1);
DELETE FROM v2_subjects
WHERE subject_id IN (SELECT subject_id FROM v2_admin_subject_overrides WHERE created = 1);

UPDATE v2_subjects
SET display_name = (SELECT o.base_display_name FROM v2_admin_subject_overrides o WHERE o.subject_id = v2_subjects.subject_id),
    author = (SELECT o.base_author FROM v2_admin_subject_overrides o WHERE o.subject_id = v2_subjects.subject_id),
    top_level_tag = (SELECT o.base_top_level_tag FROM v2_admin_subject_overrides o WHERE o.subject_id = v2_subjects.subject_id),
    main_tag = (SELECT o.base_main_tag FROM v2_admin_subject_overrides o WHERE o.subject_id = v2_subjects.subject_id)
WHERE subject_id IN (SELECT subject_id FROM v2_admin_subject_overrides WHERE created = 0);

UPDATE v2_collections
SET title = (SELECT o.base_title FROM v2_admin_collection_overrides o WHERE o.collection_id = v2_collections.collection_id),
    category = (SELECT o.base_category FROM v2_admin_collection_overrides o WHERE o.collection_id = v2_collections.collection_id),
    tree_category = (SELECT o.base_tree_category FROM v2_admin_collection_overrides o WHERE o.collection_id = v2_collections.collection_id)
WHERE collection_id IN (SELECT collection_id FROM v2_admin_collection_overrides);

UPDATE v2_works
SET title = (SELECT o.base_title FROM v2_admin_collection_overrides o WHERE o.collection_id = v2_works.work_id),
    category = (SELECT o.base_category FROM v2_admin_collection_overrides o WHERE o.collection_id = v2_works.work_id),
    tree_category = (SELECT o.base_tree_category FROM v2_admin_collection_overrides o WHERE o.collection_id = v2_works.work_id)
WHERE work_id IN (SELECT collection_id FROM v2_admin_collection_overrides);

DELETE FROM v2_collection_works
WHERE EXISTS (
    SELECT 1 FROM v2_admin_collection_members m
    WHERE m.collection_id = v2_collection_works.collection_id
      AND m.work_id = v2_collection_works.work_id
      AND m.base_included = 0
);
DELETE FROM v2_collection_works
WHERE EXISTS (
    SELECT 1 FROM v2_admin_collection_members m
    WHERE m.collection_id = v2_collection_works.collection_id
      AND m.work_id = v2_collection_works.work_id
      AND m.base_included = 1
      AND m.included = 0
);
INSERT OR IGNORE INTO v2_collection_works (collection_id, work_id, ordinal)
SELECT collection_id, work_id, base_ordinal
FROM v2_admin_collection_members
WHERE base_included = 1;
UPDATE v2_collection_works
SET ordinal = (
    SELECT m.base_ordinal FROM v2_admin_collection_members m
    WHERE m.collection_id = v2_collection_works.collection_id
      AND m.work_id = v2_collection_works.work_id
      AND m.base_included = 1
)
WHERE EXISTS (
    SELECT 1 FROM v2_admin_collection_members m
    WHERE m.collection_id = v2_collection_works.collection_id
      AND m.work_id = v2_collection_works.work_id
      AND m.base_included = 1
);

UPDATE v2_subjects SET
    work_count = (SELECT COUNT(*) FROM v2_subject_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.subject_id = v2_subjects.subject_id AND w.kind = 'work'),
    collection_count = (SELECT COUNT(*) FROM v2_subject_works sw JOIN v2_collections c ON c.collection_id = sw.work_id WHERE sw.subject_id = v2_subjects.subject_id),
    item_count = (SELECT COALESCE(SUM(w.item_count), 0) FROM v2_subject_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.subject_id = v2_subjects.subject_id),
    item_bytes = (SELECT COALESCE(SUM(w.item_bytes), 0) FROM v2_subject_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.subject_id = v2_subjects.subject_id);

UPDATE v2_series SET
    work_count = (SELECT COUNT(*) FROM v2_series_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.series_id = v2_series.series_id AND w.kind = 'work'),
    item_count = (SELECT COALESCE(SUM(w.item_count), 0) FROM v2_series_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.series_id = v2_series.series_id),
    item_bytes = (SELECT COALESCE(SUM(w.item_bytes), 0) FROM v2_series_works sw JOIN v2_works w ON w.work_id = sw.work_id WHERE sw.series_id = v2_series.series_id);

UPDATE v2_collections SET
    member_count = (SELECT COUNT(*) FROM v2_collection_works cw WHERE cw.collection_id = v2_collections.collection_id),
    work_count = (SELECT COUNT(*) FROM v2_collection_works cw JOIN v2_works w ON w.work_id = cw.work_id WHERE cw.collection_id = v2_collections.collection_id AND w.kind = 'work'),
    collection_count = (SELECT COUNT(*) FROM v2_collection_works cw JOIN v2_collections c ON c.collection_id = cw.work_id WHERE cw.collection_id = v2_collections.collection_id);

DROP TABLE IF EXISTS v2_admin_anomalies;
DROP TABLE IF EXISTS v2_admin_scan_runs;
DROP TABLE IF EXISTS v2_admin_collection_members;
DROP TABLE IF EXISTS v2_admin_collection_overrides;
DROP TABLE IF EXISTS v2_admin_subject_overrides;
DROP TABLE IF EXISTS v2_admin_work_overrides;
