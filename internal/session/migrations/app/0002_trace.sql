-- One row per turn (architecture section 7). Identifiers and numbers only,
-- never player or model text. created_at, which section 7 does not list, is
-- what `lorekeep trace stats --since` filters on. The key includes the
-- session because turn identifiers are chosen by clients.
CREATE TABLE trace (
    session_id               TEXT NOT NULL,
    turn_id                  TEXT NOT NULL,
    seq                      INTEGER NOT NULL,
    created_at               INTEGER NOT NULL,
    model                    TEXT NOT NULL,
    arm                      TEXT NOT NULL,
    prompt_version           TEXT NOT NULL,
    t_guard_ms               INTEGER NOT NULL,
    t_embed_ms               INTEGER NOT NULL,
    t_retrieve_ms            INTEGER NOT NULL,
    t_decide_ms              INTEGER NOT NULL,
    t_engine_ms              INTEGER NOT NULL,
    t_ttft_ms                INTEGER NOT NULL,
    t_speak_ms               INTEGER NOT NULL,
    t_total_ms               INTEGER NOT NULL,
    prompt_tokens_decide     INTEGER NOT NULL,
    prompt_tokens_speak      INTEGER NOT NULL,
    completion_tokens_decide INTEGER NOT NULL,
    completion_tokens_speak  INTEGER NOT NULL,
    proposals                INTEGER NOT NULL,
    rejections               TEXT NOT NULL DEFAULT '[]',
    retrieved_memory_ids     TEXT NOT NULL DEFAULT '[]',
    retrieved_lore_ids       TEXT NOT NULL DEFAULT '[]',
    guard_incidents          TEXT NOT NULL DEFAULT '[]',
    status                   TEXT NOT NULL CHECK (status IN ('done', 'failed', 'timeout')),
    PRIMARY KEY (session_id, turn_id)
) STRICT;

CREATE INDEX trace_created_at ON trace (created_at);
