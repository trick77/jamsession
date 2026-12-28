-- A tune: a recording of an existing song that was dropped into the app, and the score listened out of it. New
-- recordings follow its melody.

-- name is the dropped file's name, for the reader. file is where the audio lies while it waits to be listened to;
-- '' once that ended, however it ended. score is the melody in ABC notation; bpm, keyscale, beats (per bar) and
-- seconds (the length) are 0 or '' where the score does not give them. octaves moves the sung line by whole octaves.
CREATE TABLE tunes (
    id         TEXT PRIMARY KEY,
    song_id    TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    name       TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'listening' CHECK (status IN ('listening', 'ready', 'failed', 'cancelled')),
    file       TEXT NOT NULL DEFAULT '',
    score      TEXT NOT NULL DEFAULT '',
    bpm        INTEGER NOT NULL DEFAULT 0,
    keyscale   TEXT NOT NULL DEFAULT '',
    beats      INTEGER NOT NULL DEFAULT 0,
    seconds    REAL NOT NULL DEFAULT 0,
    octaves    INTEGER NOT NULL DEFAULT 0 CHECK (octaves BETWEEN -2 AND 2),
    error      TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX tunes_song ON tunes(song_id);
CREATE INDEX tunes_status ON tunes(status, created_at);

-- tune_id is the song's current tune, without a foreign key like the other current versions; '' for none.
ALTER TABLE songs ADD COLUMN tune_id TEXT NOT NULL DEFAULT '';
-- The tune the recording's takes follow; '' for none. While that tune is still listened to, the recording waits.
ALTER TABLE recordings ADD COLUMN tune_id TEXT NOT NULL DEFAULT '';
-- The tune's octaves as they were when the recording started; 0 until then.
ALTER TABLE recordings ADD COLUMN tune_octaves INTEGER NOT NULL DEFAULT 0;

-- One more kind of card. SQLite cannot change a CHECK: the table is rebuilt.
CREATE TABLE items_new (
    id         TEXT PRIMARY KEY,
    song_id    TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('user', 'assistant', 'names', 'lyrics', 'style', 'recording', 'note',
                                             'cover', 'sheet', 'tune')),
    text       TEXT NOT NULL DEFAULT '',
    ref        TEXT NOT NULL DEFAULT '',
    data       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    UNIQUE (song_id, seq)
) STRICT;
INSERT INTO items_new SELECT id, song_id, seq, kind, text, ref, data, created_at FROM items;
DROP TABLE items;
ALTER TABLE items_new RENAME TO items;
