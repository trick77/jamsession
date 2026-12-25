-- Where each line of the text is sung in a take, and how much of the text the take sings at all.
-- align is how far that listening is: '' not asked for (no text, or no worker that can), then queued, running,
-- done or failed. lines is the result as JSON, one entry per sung line of the text.
ALTER TABLE takes ADD COLUMN align TEXT NOT NULL DEFAULT '' CHECK (align IN ('', 'queued', 'running', 'done', 'failed'));
ALTER TABLE takes ADD COLUMN lines TEXT NOT NULL DEFAULT '';
-- fidelity: share of the text's lines that are sung; extra: share of the sung words that are not in the text.
-- Both 0 to 1, -1 while unknown.
ALTER TABLE takes ADD COLUMN fidelity REAL NOT NULL DEFAULT -1;
ALTER TABLE takes ADD COLUMN extra REAL NOT NULL DEFAULT -1;

-- A recording that keeps the beginning of a take and records the rest again ("ab hier neu").
ALTER TABLE recordings ADD COLUMN source_take_id TEXT NOT NULL DEFAULT '';
ALTER TABLE recordings ADD COLUMN keep_seconds REAL NOT NULL DEFAULT 0;
-- The music model that recorded the takes, as the worker names it; '' while unknown. Only some models can record
-- on from a point.
ALTER TABLE recordings ADD COLUMN model TEXT NOT NULL DEFAULT '';
-- The take of this recording that the queue itself made the song's current one; '' when it made none, or when the
-- user has chosen a take since. Only while it is set may the ranking move the song's current take.
ALTER TABLE recordings ADD COLUMN led TEXT NOT NULL DEFAULT '';
