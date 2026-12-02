-- spotpp:reopen
-- Move the large fields of a spot (description, website, image and NZB
-- references) out of the spots table. They sat in the middle of every row,
-- so reading a later column (report count, Newznab category, has image)
-- meant reading through all of that text, and a count or filter over all
-- spots read most of the database. The spots table now holds only the small
-- fields used for listing, filtering and sorting.
--
-- The table is rebuilt with SQLite's twelve-step procedure; the runner turns
-- foreign keys off around migrations, so favorites, views and downloads that
-- refer to spots stay as they are.

CREATE TABLE spot_texts (
  id          INTEGER PRIMARY KEY,               -- = spots.id
  description TEXT NOT NULL DEFAULT '',          -- sanitized HTML
  website     TEXT NOT NULL DEFAULT '',
  image       TEXT NOT NULL DEFAULT '',          -- JSON: {"url"} or {"segments","w","h"}
  nzb         TEXT NOT NULL DEFAULT ''           -- JSON array of segment message-ids
);
INSERT INTO spot_texts(id, description, website, image, nzb)
  SELECT id, description, website, image, nzb FROM spots
  WHERE description <> '' OR website <> '' OR image <> '' OR nzb <> '';

DROP TRIGGER spots_ai;
DROP TRIGGER spots_ad;
DROP TRIGGER spots_au;

CREATE TABLE spots_new (
  id            INTEGER PRIMARY KEY,
  message_id    TEXT NOT NULL UNIQUE,
  article_nr    INTEGER NOT NULL DEFAULT 0,
  title         TEXT NOT NULL,
  tag           TEXT NOT NULL DEFAULT '',
  poster        TEXT NOT NULL DEFAULT '',
  spotter_id    TEXT NOT NULL DEFAULT '',
  category      INTEGER NOT NULL,              -- 0 image, 1 sound, 2 games, 3 applications
  subcat_z      TEXT NOT NULL DEFAULT '',      -- e.g. 'z0'
  subcats       TEXT NOT NULL DEFAULT '',      -- e.g. '|a9|b4|c1|d6|'
  key_id        INTEGER NOT NULL DEFAULT 0,
  size          INTEGER NOT NULL DEFAULT 0,
  stamp         INTEGER NOT NULL,
  verified      INTEGER NOT NULL DEFAULT 0,
  adult         INTEGER NOT NULL DEFAULT 0,
  full_state    INTEGER NOT NULL DEFAULT 0,    -- 0 header only, 1 full, -1 unavailable
  has_image     INTEGER NOT NULL DEFAULT 0,
  filename      TEXT NOT NULL DEFAULT '',
  release_name  TEXT NOT NULL DEFAULT '',
  imdb          TEXT NOT NULL DEFAULT '',      -- digits only
  tvdb          INTEGER NOT NULL DEFAULT 0,
  tvmaze        INTEGER NOT NULL DEFAULT 0,
  season        INTEGER NOT NULL DEFAULT -1,
  episode       INTEGER NOT NULL DEFAULT -1,
  year          INTEGER NOT NULL DEFAULT 0,
  resolution    TEXT NOT NULL DEFAULT '',
  newznab_cat   INTEGER NOT NULL DEFAULT 0,
  comment_count INTEGER NOT NULL DEFAULT 0,
  rating_sum    INTEGER NOT NULL DEFAULT 0,
  rating_count  INTEGER NOT NULL DEFAULT 0,
  report_count  INTEGER NOT NULL DEFAULT 0,
  added_at      INTEGER NOT NULL
);
INSERT INTO spots_new(id, message_id, article_nr, title, tag, poster, spotter_id, category, subcat_z, subcats,
    key_id, size, stamp, verified, adult, full_state, has_image, filename, release_name, imdb, tvdb, tvmaze,
    season, episode, year, resolution, newznab_cat, comment_count, rating_sum, rating_count, report_count, added_at)
  SELECT id, message_id, article_nr, title, tag, poster, spotter_id, category, subcat_z, subcats,
    key_id, size, stamp, verified, adult, full_state, image <> '', filename, release_name, imdb, tvdb, tvmaze,
    season, episode, year, resolution, newznab_cat, comment_count, rating_sum, rating_count, report_count, added_at
  FROM spots ORDER BY id;
DROP TABLE spots;
ALTER TABLE spots_new RENAME TO spots;

CREATE INDEX spots_stamp ON spots(stamp DESC);
CREATE INDEX spots_cat ON spots(category, subcat_z, stamp DESC);
CREATE INDEX spots_size ON spots(size);
CREATE INDEX spots_poster ON spots(poster COLLATE NOCASE);
CREATE INDEX spots_spotter ON spots(spotter_id);
CREATE INDEX spots_imdb ON spots(imdb) WHERE imdb <> '';
CREATE INDEX spots_tvdb ON spots(tvdb) WHERE tvdb <> 0;
CREATE INDEX spots_tvmaze ON spots(tvmaze) WHERE tvmaze <> 0;
CREATE INDEX spots_full ON spots(full_state) WHERE full_state = 0;
CREATE INDEX spots_added ON spots(added_at);

-- The word index reads its text from this view. Its content was the spots
-- table; the indexed values are the same, so the index itself stays as it is
-- and only its declaration changes (the runner reopens the connection).
CREATE VIEW spots_fts_src AS
  SELECT s.id, s.title, s.poster, s.tag, s.release_name, coalesce(t.description, '') AS description
  FROM spots s LEFT JOIN spot_texts t ON t.id = s.id;
PRAGMA writable_schema = ON;
UPDATE sqlite_schema SET sql = replace(sql, 'content=''spots''', 'content=''spots_fts_src''')
  WHERE type = 'table' AND name = 'spots_words';
PRAGMA writable_schema = OFF;

-- Keep both full-text indexes in step. spot_texts rows are only removed by
-- the spots delete trigger, after the word index entry is gone.
CREATE TRIGGER spots_ai AFTER INSERT ON spots BEGIN
  INSERT INTO spots_words(rowid, title, poster, tag, release_name, description)
    VALUES (new.id, new.title, new.poster, new.tag, new.release_name,
            coalesce((SELECT description FROM spot_texts WHERE id = new.id), ''));
  INSERT INTO spots_tri(rowid, title, poster, tag, release_name)
    VALUES (new.id, new.title, new.poster, new.tag, new.release_name);
END;
CREATE TRIGGER spots_ad AFTER DELETE ON spots BEGIN
  INSERT INTO spots_words(spots_words, rowid, title, poster, tag, release_name, description)
    VALUES ('delete', old.id, old.title, old.poster, old.tag, old.release_name,
            coalesce((SELECT description FROM spot_texts WHERE id = old.id), ''));
  INSERT INTO spots_tri(spots_tri, rowid, title, poster, tag, release_name)
    VALUES ('delete', old.id, old.title, old.poster, old.tag, old.release_name);
  DELETE FROM spot_texts WHERE id = old.id;
END;
CREATE TRIGGER spots_au AFTER UPDATE OF title, poster, tag, release_name ON spots BEGIN
  INSERT INTO spots_words(spots_words, rowid, title, poster, tag, release_name, description)
    VALUES ('delete', old.id, old.title, old.poster, old.tag, old.release_name,
            coalesce((SELECT description FROM spot_texts WHERE id = old.id), ''));
  INSERT INTO spots_words(rowid, title, poster, tag, release_name, description)
    VALUES (new.id, new.title, new.poster, new.tag, new.release_name,
            coalesce((SELECT description FROM spot_texts WHERE id = new.id), ''));
  INSERT INTO spots_tri(spots_tri, rowid, title, poster, tag, release_name)
    VALUES ('delete', old.id, old.title, old.poster, old.tag, old.release_name);
  INSERT INTO spots_tri(rowid, title, poster, tag, release_name)
    VALUES (new.id, new.title, new.poster, new.tag, new.release_name);
END;
CREATE TRIGGER spot_texts_ai AFTER INSERT ON spot_texts BEGIN
  INSERT INTO spots_words(spots_words, rowid, title, poster, tag, release_name, description)
    SELECT 'delete', id, title, poster, tag, release_name, '' FROM spots WHERE id = new.id;
  INSERT INTO spots_words(rowid, title, poster, tag, release_name, description)
    SELECT id, title, poster, tag, release_name, new.description FROM spots WHERE id = new.id;
END;
CREATE TRIGGER spot_texts_au AFTER UPDATE OF description ON spot_texts BEGIN
  INSERT INTO spots_words(spots_words, rowid, title, poster, tag, release_name, description)
    SELECT 'delete', id, title, poster, tag, release_name, old.description FROM spots WHERE id = old.id;
  INSERT INTO spots_words(rowid, title, poster, tag, release_name, description)
    SELECT id, title, poster, tag, release_name, new.description FROM spots WHERE id = new.id;
END;
