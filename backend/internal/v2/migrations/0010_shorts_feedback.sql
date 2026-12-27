-- Stable IDs survive display-table rebuilds. 0 = feedback only, 1 = seen, 2 = mostly watched.
CREATE TABLE v2_shorts_feedback (
    user_id INTEGER NOT NULL,
    work_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    completion INTEGER NOT NULL CHECK (completion IN (0,1,2)),
    less INTEGER NOT NULL CHECK (less IN (0,1)),
    PRIMARY KEY (user_id, work_id, item_id)
) WITHOUT ROWID;
