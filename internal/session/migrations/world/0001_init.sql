-- The world index (architecture section 7): the lore with its vectors, who
-- knows each entry at the start, and what the index was built from.
-- `lorekeep world build` writes it once; the server only reads it.

CREATE TABLE lore (
    id               TEXT PRIMARY KEY,
    text             TEXT NOT NULL,
    tags             TEXT NOT NULL DEFAULT '[]',
    secret           INTEGER NOT NULL CHECK (secret IN (0, 1)),
    canary           TEXT,
    reveal_condition TEXT,
    stub_topic       TEXT,
    embedding        BLOB NOT NULL
) STRICT;

CREATE TABLE lore_known_by (
    lore_id      TEXT NOT NULL REFERENCES lore (id),
    character_id TEXT NOT NULL,
    PRIMARY KEY (lore_id, character_id)
) STRICT;

CREATE TABLE world_meta (
    id           INTEGER PRIMARY KEY CHECK (id = 1),
    content_hash TEXT NOT NULL,
    embed_model  TEXT NOT NULL,
    embed_dim    INTEGER NOT NULL,
    built_at     INTEGER NOT NULL
) STRICT;
