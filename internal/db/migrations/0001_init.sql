-- Spot++ schema, version 1.

-- Plain settings (JSON values) and encrypted secrets (see internal/secrets).
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE secrets (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL
) WITHOUT ROWID;

-- Users ----------------------------------------------------------------------

CREATE TABLE users (
  id            INTEGER PRIMARY KEY,
  username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
  display_name  TEXT NOT NULL,
  role          TEXT NOT NULL,                 -- admin | user | readonly | api
  password_hash TEXT NOT NULL DEFAULT '',      -- argon2id; empty until the user sets one
  perms         TEXT NOT NULL DEFAULT '{}',    -- JSON overrides of the role defaults
  prefs         TEXT NOT NULL DEFAULT '{}',    -- JSON user preferences
  rsa_key       TEXT NOT NULL DEFAULT '',      -- encrypted private key for posting comments
  created_at    INTEGER NOT NULL,
  last_active   INTEGER NOT NULL DEFAULT 0,
  prev_visit    INTEGER NOT NULL DEFAULT 0,    -- start of the previous visit ("new since")
  pw_changed_at INTEGER NOT NULL DEFAULT 0,
  disabled      INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE sessions (
  token_hash BLOB PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  csrf       TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  last_seen  INTEGER NOT NULL,
  user_agent TEXT NOT NULL DEFAULT '',
  ip         TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
CREATE INDEX sessions_user ON sessions(user_id);

CREATE TABLE api_keys (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
  key_hash   BLOB NOT NULL UNIQUE,
  hint       TEXT NOT NULL,                    -- first and last characters, for display
  created_at INTEGER NOT NULL,
  last_used  INTEGER NOT NULL DEFAULT 0
);

-- One-time links: invitations and password resets.
CREATE TABLE user_tokens (
  token_hash BLOB PRIMARY KEY,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  purpose    TEXT NOT NULL,                    -- invite | reset
  expires_at INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE audit_log (
  id      INTEGER PRIMARY KEY,
  at      INTEGER NOT NULL,
  user_id INTEGER,
  action  TEXT NOT NULL,
  detail  TEXT NOT NULL DEFAULT ''
);

-- Spots ----------------------------------------------------------------------

CREATE TABLE spots (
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
  description   TEXT NOT NULL DEFAULT '',      -- sanitized HTML
  website       TEXT NOT NULL DEFAULT '',
  image         TEXT NOT NULL DEFAULT '',      -- JSON: {"url"} or {"segments","w","h"}
  nzb           TEXT NOT NULL DEFAULT '',      -- JSON array of segment message-ids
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

-- Subcategory codes as rows so filters can use an index.
CREATE TABLE spot_subcats (
  code    TEXT NOT NULL,                       -- 'a9', 'b4', 'c1', 'd6', 'z0'
  spot_id INTEGER NOT NULL REFERENCES spots(id) ON DELETE CASCADE,
  PRIMARY KEY (code, spot_id)
) WITHOUT ROWID;
CREATE INDEX spot_subcats_spot ON spot_subcats(spot_id);

-- Word index: whole words and word starts (prefix queries).
CREATE VIRTUAL TABLE spots_words USING fts5(
  title, poster, tag, release_name, description,
  content='spots', content_rowid='id',
  tokenize="unicode61 remove_diacritics 2", prefix='2 3 4'
);
-- Trigram index: parts of words (terms of four characters or more).
CREATE VIRTUAL TABLE spots_tri USING fts5(
  title, poster, tag, release_name,
  content='spots', content_rowid='id',
  tokenize="trigram remove_diacritics 1"
);

CREATE TRIGGER spots_ai AFTER INSERT ON spots BEGIN
  INSERT INTO spots_words(rowid, title, poster, tag, release_name, description)
    VALUES (new.id, new.title, new.poster, new.tag, new.release_name, new.description);
  INSERT INTO spots_tri(rowid, title, poster, tag, release_name)
    VALUES (new.id, new.title, new.poster, new.tag, new.release_name);
END;
CREATE TRIGGER spots_ad AFTER DELETE ON spots BEGIN
  INSERT INTO spots_words(spots_words, rowid, title, poster, tag, release_name, description)
    VALUES ('delete', old.id, old.title, old.poster, old.tag, old.release_name, old.description);
  INSERT INTO spots_tri(spots_tri, rowid, title, poster, tag, release_name)
    VALUES ('delete', old.id, old.title, old.poster, old.tag, old.release_name);
END;
CREATE TRIGGER spots_au AFTER UPDATE OF title, poster, tag, release_name, description ON spots BEGIN
  INSERT INTO spots_words(spots_words, rowid, title, poster, tag, release_name, description)
    VALUES ('delete', old.id, old.title, old.poster, old.tag, old.release_name, old.description);
  INSERT INTO spots_words(rowid, title, poster, tag, release_name, description)
    VALUES (new.id, new.title, new.poster, new.tag, new.release_name, new.description);
  INSERT INTO spots_tri(spots_tri, rowid, title, poster, tag, release_name)
    VALUES ('delete', old.id, old.title, old.poster, old.tag, old.release_name);
  INSERT INTO spots_tri(rowid, title, poster, tag, release_name)
    VALUES (new.id, new.title, new.poster, new.tag, new.release_name);
END;

-- Moderation: disposed spots, kept so a later retrieve does not re-add them.
CREATE TABLE disposed (
  message_id TEXT PRIMARY KEY,
  stamp      INTEGER NOT NULL
) WITHOUT ROWID;

-- Comments and reports --------------------------------------------------------

CREATE TABLE comments (
  id         INTEGER PRIMARY KEY,
  message_id TEXT NOT NULL UNIQUE,
  spot_msgid TEXT NOT NULL,
  article_nr INTEGER NOT NULL DEFAULT 0,
  stamp      INTEGER NOT NULL,
  rating     INTEGER NOT NULL DEFAULT 0,
  poster     TEXT NOT NULL DEFAULT '',
  spotter_id TEXT NOT NULL DEFAULT '',
  verified   INTEGER NOT NULL DEFAULT 0,
  body       TEXT NOT NULL DEFAULT '',
  full_state INTEGER NOT NULL DEFAULT 0,       -- 0 header only, 1 full, -1 unavailable
  own_user   INTEGER                           -- set for comments posted from this Spot++
);
CREATE INDEX comments_spot ON comments(spot_msgid, stamp);
CREATE INDEX comments_full ON comments(full_state) WHERE full_state = 0;

CREATE VIRTUAL TABLE comments_words USING fts5(
  body, content='comments', content_rowid='id',
  tokenize="unicode61 remove_diacritics 2", prefix='2 3 4'
);
CREATE TRIGGER comments_ai AFTER INSERT ON comments BEGIN
  INSERT INTO comments_words(rowid, body) VALUES (new.id, new.body);
END;
CREATE TRIGGER comments_ad AFTER DELETE ON comments BEGIN
  INSERT INTO comments_words(comments_words, rowid, body) VALUES ('delete', old.id, old.body);
END;
CREATE TRIGGER comments_au AFTER UPDATE OF body ON comments BEGIN
  INSERT INTO comments_words(comments_words, rowid, body) VALUES ('delete', old.id, old.body);
  INSERT INTO comments_words(rowid, body) VALUES (new.id, new.body);
END;

CREATE TABLE reports (
  message_id TEXT PRIMARY KEY,
  spot_msgid TEXT NOT NULL,
  stamp      INTEGER NOT NULL,
  poster     TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
CREATE INDEX reports_spot ON reports(spot_msgid);

-- Per user -------------------------------------------------------------------

CREATE TABLE favorites (
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  spot_id    INTEGER NOT NULL REFERENCES spots(id) ON DELETE CASCADE,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, spot_id)
) WITHOUT ROWID;

CREATE TABLE views (
  user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  spot_id   INTEGER NOT NULL REFERENCES spots(id) ON DELETE CASCADE,
  viewed_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, spot_id)
) WITHOUT ROWID;
CREATE INDEX views_recent ON views(user_id, viewed_at DESC);

CREATE TABLE downloads (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  spot_id     INTEGER REFERENCES spots(id) ON DELETE SET NULL,
  title       TEXT NOT NULL,
  name        TEXT NOT NULL,                   -- name sent to the client
  client      TEXT NOT NULL,                   -- sabnzbd | nzbget | file
  category    TEXT NOT NULL DEFAULT '',
  client_ref  TEXT NOT NULL DEFAULT '',        -- nzo_id / NZBID
  status      TEXT NOT NULL,                   -- queued | downloading | postprocessing | completed | failed | sent
  progress    REAL NOT NULL DEFAULT 0,
  size        INTEGER NOT NULL DEFAULT 0,
  error       TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  finished_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX downloads_user ON downloads(user_id, created_at DESC);
CREATE INDEX downloads_open ON downloads(status) WHERE status IN ('queued', 'downloading', 'postprocessing');

CREATE TABLE saved_searches (
  id          INTEGER PRIMARY KEY,
  user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,
  query       TEXT NOT NULL DEFAULT '',
  params      TEXT NOT NULL DEFAULT '{}',      -- JSON: fields, filters, sort
  last_seen   INTEGER NOT NULL DEFAULT 0,      -- highest spot id seen, for "new" counts
  last_run    INTEGER NOT NULL DEFAULT 0,
  notify      INTEGER NOT NULL DEFAULT 0,      -- reserved for notifications
  created_at  INTEGER NOT NULL,
  position    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX saved_searches_user ON saved_searches(user_id, position);

-- Background work --------------------------------------------------------------

CREATE TABLE jobs (
  id          INTEGER PRIMARY KEY,
  kind        TEXT NOT NULL,                   -- initial | update | backfill | cleanup
  status      TEXT NOT NULL,                   -- queued | running | completed | failed | cancelled
  trigger     TEXT NOT NULL DEFAULT '',        -- schedule | manual | setup
  progress    TEXT NOT NULL DEFAULT '{}',      -- JSON, see internal/retrieve
  error       TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL,
  started_at  INTEGER NOT NULL DEFAULT 0,
  finished_at INTEGER NOT NULL DEFAULT 0,
  user_id     INTEGER
);
CREATE INDEX jobs_kind ON jobs(kind, id DESC);
-- At most one queued or running job per kind.
CREATE UNIQUE INDEX jobs_active ON jobs(kind) WHERE status IN ('queued', 'running');

-- Per newsgroup: the highest article processed (forward) and, for backfill,
-- the lowest. Updated in the same transaction as the data of a block.
CREATE TABLE checkpoints (
  name       TEXT PRIMARY KEY,                 -- e.g. 'spots', 'comments', 'reports', 'backfill:spots'
  article    INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
) WITHOUT ROWID;

-- Caches -------------------------------------------------------------------------

CREATE TABLE cache_files (
  spot_id   INTEGER NOT NULL,
  kind      TEXT NOT NULL,                     -- image-thumb | image-full | nzb
  path      TEXT NOT NULL,
  bytes     INTEGER NOT NULL,
  last_used INTEGER NOT NULL,
  PRIMARY KEY (spot_id, kind)
) WITHOUT ROWID;
CREATE INDEX cache_files_lru ON cache_files(kind, last_used);

-- Vocabulary of the word index, for spelling suggestions (only shown when a
-- search has no results).
CREATE VIRTUAL TABLE spots_vocab USING fts5vocab(spots_words, 'row');
