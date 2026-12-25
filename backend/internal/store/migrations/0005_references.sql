-- Style sheets become references every song shares: looked up once, found again by what was asked for.

-- kind is what the reference is: artist, song or genre; '' for a sheet from before kinds were kept.
ALTER TABLE sheets ADD COLUMN kind TEXT NOT NULL DEFAULT '' CHECK (kind IN ('', 'artist', 'song', 'genre'));
-- key is the name as two spellings of it compare equal; aliases are other keys that were asked for and led here,
-- a JSON array.
ALTER TABLE sheets ADD COLUMN key TEXT NOT NULL DEFAULT '';
ALTER TABLE sheets ADD COLUMN aliases TEXT NOT NULL DEFAULT '[]';
-- known: the writing model said it knows the thing well enough to describe it. A sheet with sources was read up
-- on the web instead.
ALTER TABLE sheets ADD COLUMN known INTEGER NOT NULL DEFAULT 1 CHECK (known IN (0, 1));
-- The words of a song that exists, as found on the web, and the page they came from; '' while not looked up.
ALTER TABLE sheets ADD COLUMN lyrics TEXT NOT NULL DEFAULT '';
ALTER TABLE sheets ADD COLUMN lyrics_language TEXT NOT NULL DEFAULT '';
ALTER TABLE sheets ADD COLUMN lyrics_source TEXT NOT NULL DEFAULT '';
-- When a song last used the reference.
ALTER TABLE sheets ADD COLUMN used_at INTEGER NOT NULL DEFAULT 0;

UPDATE sheets SET key = lower(trim(name)), used_at = created_at;
CREATE INDEX sheets_key ON sheets(key);
