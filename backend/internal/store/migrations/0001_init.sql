-- Times are Unix milliseconds. Ids are 32 hex characters.

CREATE TABLE artists (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;

-- lyrics_id, style_id and take_id are the song's current versions. They carry no foreign key: the rows they name
-- belong to the song and go with it.
CREATE TABLE songs (
    id         TEXT PRIMARY KEY,
    artist_id  TEXT REFERENCES artists(id) ON DELETE SET NULL,
    title      TEXT NOT NULL DEFAULT '',
    lyrics_id  TEXT NOT NULL DEFAULT '',
    style_id   TEXT NOT NULL DEFAULT '',
    take_id    TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE lyrics (
    id         TEXT PRIMARY KEY,
    song_id    TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    -- The version this one was rewritten from; '' for a first draft.
    base_id    TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL,
    language   TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX lyrics_song ON lyrics(song_id);

-- 0 in bpm, beats or seconds leaves the value to the model.
CREATE TABLE styles (
    id         TEXT PRIMARY KEY,
    song_id    TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    summary    TEXT NOT NULL,
    caption    TEXT NOT NULL,
    bpm        INTEGER NOT NULL DEFAULT 0,
    keyscale   TEXT NOT NULL DEFAULT '',
    beats      INTEGER NOT NULL DEFAULT 0,
    seconds    INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX styles_song ON styles(song_id);

CREATE TABLE recordings (
    id          TEXT PRIMARY KEY,
    song_id     TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    lyrics_id   TEXT NOT NULL,
    style_id    TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed', 'cancelled')),
    error       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    finished_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX recordings_song ON recordings(song_id);
CREATE INDEX recordings_status ON recordings(status, created_at);

CREATE TABLE takes (
    id           TEXT PRIMARY KEY,
    recording_id TEXT NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    song_id      TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    seed         INTEGER NOT NULL DEFAULT 0,
    worker_ref   TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed')),
    stage        TEXT NOT NULL DEFAULT '',
    fraction     REAL NOT NULL DEFAULT 0,
    plan         TEXT NOT NULL DEFAULT '',
    seconds      REAL NOT NULL DEFAULT 0,
    rating       INTEGER NOT NULL DEFAULT 0 CHECK (rating IN (-1, 0, 1)),
    reason       TEXT NOT NULL DEFAULT '',
    audio        TEXT NOT NULL DEFAULT '',
    error        TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
) STRICT;
CREATE INDEX takes_recording ON takes(recording_id);
CREATE INDEX takes_song ON takes(song_id);

CREATE TABLE items (
    id         TEXT PRIMARY KEY,
    song_id    TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('user', 'assistant', 'names', 'lyrics', 'style', 'recording', 'note')),
    text       TEXT NOT NULL DEFAULT '',
    ref        TEXT NOT NULL DEFAULT '',
    data       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    UNIQUE (song_id, seq)
) STRICT;

-- song_id NULL holds for every song.
CREATE TABLE exclusions (
    id         TEXT PRIMARY KEY,
    song_id    TEXT REFERENCES songs(id) ON DELETE CASCADE,
    text       TEXT NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE runs (
    id            TEXT PRIMARY KEY,
    song_id       TEXT REFERENCES songs(id) ON DELETE SET NULL,
    role          TEXT NOT NULL,
    model         TEXT NOT NULL,
    prompt        TEXT NOT NULL DEFAULT '',
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    cost_nano_usd INTEGER NOT NULL DEFAULT 0,
    ms            INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
) STRICT;
