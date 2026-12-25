-- Song ideas for the start page, as the writing model suggested them: one row per set, the newest is shown. Older
-- sets stay for a while so that a new set does not repeat them.
CREATE TABLE ideas (
    seq        INTEGER PRIMARY KEY AUTOINCREMENT,
    -- JSON array of the set's ideas, each one sentence.
    texts      TEXT NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;
