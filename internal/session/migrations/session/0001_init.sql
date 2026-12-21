-- Per-session world state, events and turns (architecture section 7).
-- Memories and the journal arrive with their own migrations.

CREATE TABLE character_state (
    character_id TEXT PRIMARY KEY,
    place_id     TEXT NOT NULL,
    mood         TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE item_state (
    item_id     TEXT PRIMARY KEY,
    holder_kind TEXT NOT NULL CHECK (holder_kind IN ('place', 'character', 'player')),
    holder_id   TEXT NOT NULL
) STRICT;

CREATE TABLE flag (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) STRICT;

CREATE TABLE clock (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    game_minute INTEGER NOT NULL
) STRICT;

CREATE TABLE edge (
    src          TEXT NOT NULL,
    dst          TEXT NOT NULL,
    type         TEXT NOT NULL CHECK (type IN ('trust', 'kin', 'role', 'knows')),
    weight       INTEGER NOT NULL DEFAULT 0 CHECK (weight BETWEEN -100 AND 100),
    since_minute INTEGER NOT NULL,
    PRIMARY KEY (src, dst, type)
) STRICT;

-- Insert-only. turn_id is not a foreign key: player actions store
-- 'act:' || Idempotency-Key there, which has no row in turn.
CREATE TABLE world_event (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    game_minute INTEGER NOT NULL,
    type        TEXT NOT NULL,
    actor_id    TEXT NOT NULL,
    place_id    TEXT NOT NULL,
    payload     TEXT NOT NULL DEFAULT '{}',
    turn_id     TEXT NOT NULL
) STRICT;

CREATE TABLE plan_block (
    character_id TEXT NOT NULL,
    day          INTEGER NOT NULL,
    start_minute INTEGER NOT NULL,
    end_minute   INTEGER NOT NULL,
    place_id     TEXT NOT NULL,
    activity     TEXT NOT NULL,
    source       TEXT NOT NULL CHECK (source IN ('schedule', 'replan', 'commitment')),
    PRIMARY KEY (character_id, day, start_minute)
) STRICT;

CREATE TABLE turn (
    id           TEXT PRIMARY KEY,
    seq          INTEGER NOT NULL,
    character_id TEXT NOT NULL,
    player_text  TEXT NOT NULL,
    status       TEXT NOT NULL CHECK (status IN ('running', 'done', 'failed', 'timeout')),
    decision     TEXT NOT NULL DEFAULT '{}',
    speech       TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
) STRICT;
