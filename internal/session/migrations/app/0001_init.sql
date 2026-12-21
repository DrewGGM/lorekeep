-- Global session registry and incident log (architecture section 7).

-- token_hash is the SHA-256 digest of the bearer token; the token itself is
-- never stored.
CREATE TABLE session (
    id           TEXT PRIMARY KEY,
    token_hash   BLOB NOT NULL,
    created_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    ip_hash      TEXT NOT NULL DEFAULT '',
    turn_count   INTEGER NOT NULL DEFAULT 0,
    mode         TEXT NOT NULL,
    arm          TEXT,
    seed         INTEGER NOT NULL,
    world_hash   TEXT NOT NULL
) STRICT;

-- Insert-only, so abuse can be reconstructed after the fact (TH-18).
CREATE TABLE incident (
    at         INTEGER NOT NULL,
    session_id TEXT NOT NULL,
    kind       TEXT NOT NULL,
    detail     TEXT NOT NULL DEFAULT ''
) STRICT;
