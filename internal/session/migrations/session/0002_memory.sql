-- Memory stream of each character (architecture sections 7 and 8).

-- owner_id is not a foreign key to character_state: a memory must not
-- require its owner's state row to have been written first.
CREATE TABLE memory (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id           TEXT NOT NULL,
    kind               TEXT NOT NULL CHECK (kind IN ('observation', 'reflection', 'plan')),
    text               TEXT NOT NULL,
    importance         INTEGER NOT NULL CHECK (importance BETWEEN 1 AND 10),
    created_minute     INTEGER NOT NULL,
    last_access_minute INTEGER NOT NULL,
    source_event_id    INTEGER REFERENCES world_event (id),
    embedding          BLOB CHECK (embedding IS NULL OR (length(embedding) > 0 AND length(embedding) % 4 = 0)),
    reflected          INTEGER NOT NULL DEFAULT 0 CHECK (reflected IN (0, 1))
) STRICT;

CREATE INDEX memory_by_owner ON memory (owner_id);

-- A memory changes only in last_access_minute, embedding and reflected.
CREATE TRIGGER memory_fixed_columns
BEFORE UPDATE OF id, owner_id, kind, text, importance, created_minute, source_event_id ON memory
BEGIN
    SELECT RAISE(ABORT, 'memory: only last_access_minute, embedding and reflected may change');
END;

CREATE TRIGGER memory_kept
BEFORE DELETE ON memory
BEGIN
    SELECT RAISE(ABORT, 'memory: rows are never deleted');
END;

-- The memories a reflection cites as its evidence.
CREATE TABLE memory_evidence (
    reflection_id INTEGER NOT NULL REFERENCES memory (id),
    evidence_id   INTEGER NOT NULL REFERENCES memory (id),
    PRIMARY KEY (reflection_id, evidence_id),
    CHECK (reflection_id <> evidence_id)
) STRICT;
