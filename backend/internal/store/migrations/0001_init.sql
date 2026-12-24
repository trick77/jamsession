CREATE TABLE songs (
    id         TEXT PRIMARY KEY,
    title      TEXT NOT NULL,
    -- Unix milliseconds.
    created_at INTEGER NOT NULL
) STRICT;
