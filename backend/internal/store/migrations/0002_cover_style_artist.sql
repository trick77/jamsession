-- Covers, style sheets, artist profiles and albums.

-- What makes an artist recognisable from song to song. All prose, written for the reader; the writing model reads
-- it too. hue is the page colour (0 to 359) while a song of theirs has no cover; -1 for none chosen.
ALTER TABLE artists ADD COLUMN sound TEXT NOT NULL DEFAULT '';
ALTER TABLE artists ADD COLUMN look TEXT NOT NULL DEFAULT '';
ALTER TABLE artists ADD COLUMN voice TEXT NOT NULL DEFAULT '';
ALTER TABLE artists ADD COLUMN proven TEXT NOT NULL DEFAULT '';
ALTER TABLE artists ADD COLUMN hue INTEGER NOT NULL DEFAULT -1;
ALTER TABLE artists ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;

CREATE TABLE albums (
    id         TEXT PRIMARY KEY,
    artist_id  TEXT REFERENCES artists(id) ON DELETE SET NULL,
    title      TEXT NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX albums_artist ON albums(artist_id);

-- cover_id is the song's current cover, without a foreign key like the other current versions. track orders the
-- songs of an album; 0 for none.
ALTER TABLE songs ADD COLUMN cover_id TEXT NOT NULL DEFAULT '';
ALTER TABLE songs ADD COLUMN album_id TEXT REFERENCES albums(id) ON DELETE SET NULL;
ALTER TABLE songs ADD COLUMN track INTEGER NOT NULL DEFAULT 0;

-- One version of a song's cover. lettering is what the picture should spell ('' for a picture without writing),
-- read is what a second look found written on it. hue is the picture's main colour, -1 until it was looked at.
CREATE TABLE covers (
    id            TEXT PRIMARY KEY,
    song_id       TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    -- The version this one was edited from; '' for a new picture.
    base_id       TEXT NOT NULL DEFAULT '',
    summary       TEXT NOT NULL DEFAULT '',
    prompt        TEXT NOT NULL,
    lettering     TEXT NOT NULL DEFAULT '',
    read          TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed', 'cancelled')),
    file         TEXT NOT NULL DEFAULT '',
    hue           INTEGER NOT NULL DEFAULT -1,
    cost_nano_usd INTEGER NOT NULL DEFAULT 0,
    error         TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL
) STRICT;
CREATE INDEX covers_song ON covers(song_id);
CREATE INDEX covers_status ON covers(status, created_at);

-- A style sheet: how a named song, artist or genre sounds, looked up and written down. song_id is the song it was
-- looked up for; a saved sheet (saved = 1) outlives that song and is offered to every other.
CREATE TABLE sheets (
    id         TEXT PRIMARY KEY,
    song_id    TEXT REFERENCES songs(id) ON DELETE SET NULL,
    name       TEXT NOT NULL,
    summary    TEXT NOT NULL,
    traits     TEXT NOT NULL,
    sources    TEXT NOT NULL DEFAULT '[]',
    saved      INTEGER NOT NULL DEFAULT 0 CHECK (saved IN (0, 1)),
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX sheets_song ON sheets(song_id);

-- The sheet a style version was written from; '' for none.
ALTER TABLE styles ADD COLUMN sheet_id TEXT NOT NULL DEFAULT '';

-- Two more kinds of card. SQLite cannot change a CHECK: the table is rebuilt.
CREATE TABLE items_new (
    id         TEXT PRIMARY KEY,
    song_id    TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('user', 'assistant', 'names', 'lyrics', 'style', 'recording', 'note',
                                             'cover', 'sheet')),
    text       TEXT NOT NULL DEFAULT '',
    ref        TEXT NOT NULL DEFAULT '',
    data       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    UNIQUE (song_id, seq)
) STRICT;
INSERT INTO items_new SELECT id, song_id, seq, kind, text, ref, data, created_at FROM items;
DROP TABLE items;
ALTER TABLE items_new RENAME TO items;
