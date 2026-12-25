-- The genre a music library files the song under ("Punk Rock"); '' for a style from before genres were kept.
ALTER TABLE styles ADD COLUMN genre TEXT NOT NULL DEFAULT '';
