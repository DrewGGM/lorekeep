-- Player actions by Idempotency-Key (architecture section 12). A repeat of
-- the key gets the stored reply instead of the engine running again; a
-- refused action leaves no event, so the reply is kept here rather than
-- rebuilt from world_event, where an applied action's events carry
-- turn_id 'act:' || key.
CREATE TABLE player_action (
    key       TEXT PRIMARY KEY,
    body_hash TEXT NOT NULL,
    status    INTEGER NOT NULL,
    response  TEXT NOT NULL
) STRICT;
