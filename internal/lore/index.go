package lore

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"lorekeep/internal/embed"
)

// Index is the lore of the world index: every entry with its vector, in
// identifier order, and the embedding model that made the vectors.
type Index struct {
	Entries []Entry
	Vectors [][]float32
	Model   string
	Dim     int
}

// Build embeds entries with e and writes them, who knows each one and the
// index metadata to db, a world index with no lore yet, in one transaction.
// contentHash names the world files the entries come from; OpenIndex
// refuses the index for any other. Only built_at depends on when it runs.
func Build(ctx context.Context, db *sql.DB, entries []Entry, e embed.Embedder, contentHash string) error {
	if err := build(ctx, db, entries, e, contentHash); err != nil {
		return fmt.Errorf("build world index: %w", err)
	}
	return nil
}

func build(ctx context.Context, db *sql.DB, entries []Entry, e embed.Embedder, contentHash string) error {
	if len(entries) == 0 {
		// Nothing to embed, so no dimension to record either.
		return errors.New("no lore entries")
	}
	texts := make([]string, len(entries))
	for i, en := range entries {
		texts[i] = en.Text
	}
	vecs, err := e.Embed(ctx, texts)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := writeIndex(ctx, tx, entries, vecs); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO world_meta (id, content_hash, embed_model, embed_dim, built_at)
		VALUES (1, ?, ?, ?, unixepoch())`, contentHash, e.Model(), e.Dim())
	if err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

func writeIndex(ctx context.Context, tx *sql.Tx, entries []Entry, vecs [][]float32) error {
	for i, en := range entries {
		tags := en.Tags
		if tags == nil {
			tags = []string{}
		}
		// A list of strings always marshals.
		encoded, _ := json.Marshal(tags)
		_, err := tx.ExecContext(ctx, `INSERT INTO lore
			(id, text, tags, secret, canary, reveal_condition, stub_topic, embedding)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			en.ID, en.Text, string(encoded), en.Secret, orNull(en.Canary), orNull(en.Reveal), orNull(en.StubTopic),
			embed.Encode(vecs[i]))
		if err != nil {
			return fmt.Errorf("entry %s: %w", en.ID, err)
		}
		for _, who := range en.KnownBy {
			if _, err := tx.ExecContext(ctx, `INSERT INTO lore_known_by (lore_id, character_id) VALUES (?, ?)`,
				en.ID, who); err != nil {
				return fmt.Errorf("entry %s known by %s: %w", en.ID, who, err)
			}
		}
	}
	return nil
}

func orNull(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// OpenIndex reads the world index in db. It fails if the index was built
// from world files other than those contentHash names, since its lore and
// canaries would not be the world's (run lorekeep world build again).
func OpenIndex(db *sql.DB, contentHash string) (*Index, error) {
	idx, err := openIndex(db, contentHash)
	if err != nil {
		return nil, fmt.Errorf("open world index: %w", err)
	}
	return idx, nil
}

func openIndex(db *sql.DB, contentHash string) (*Index, error) {
	var built string
	idx := &Index{}
	err := db.QueryRow(`SELECT content_hash, embed_model, embed_dim FROM world_meta`).Scan(&built, &idx.Model, &idx.Dim)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("the index was never finished; run lorekeep world build")
	}
	if err != nil {
		return nil, err
	}
	if built != contentHash {
		return nil, fmt.Errorf("built from world %s, the loaded world is %s; run lorekeep world build", built, contentHash)
	}
	if err := idx.readEntries(db); err != nil {
		return nil, err
	}
	return idx, idx.readKnownBy(db)
}

func (idx *Index) readEntries(db *sql.DB) error {
	rows, err := db.Query(`SELECT id, text, tags, secret, canary, reveal_condition, stub_topic, embedding
		FROM lore ORDER BY id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			en                        Entry
			tags                      string
			canary, reveal, stubTopic sql.NullString
			blob                      []byte
		)
		if err := rows.Scan(&en.ID, &en.Text, &tags, &en.Secret, &canary, &reveal, &stubTopic, &blob); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(tags), &en.Tags); err != nil {
			return fmt.Errorf("entry %s tags: %w", en.ID, err)
		}
		vec, err := embed.Decode(blob)
		if err != nil {
			return fmt.Errorf("entry %s: %w", en.ID, err)
		}
		if len(vec) != idx.Dim {
			return fmt.Errorf("entry %s: a vector of %d elements, the index says %d", en.ID, len(vec), idx.Dim)
		}
		en.Canary, en.Reveal, en.StubTopic = canary.String, reveal.String, stubTopic.String
		idx.Entries = append(idx.Entries, en)
		idx.Vectors = append(idx.Vectors, vec)
	}
	return rows.Err()
}

func (idx *Index) readKnownBy(db *sql.DB) error {
	rows, err := db.Query(`SELECT lore_id, character_id FROM lore_known_by ORDER BY lore_id, character_id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, who string
		if err := rows.Scan(&id, &who); err != nil {
			return err
		}
		i, found := slices.BinarySearchFunc(idx.Entries, id, func(e Entry, id string) int { return cmp.Compare(e.ID, id) })
		if !found {
			return fmt.Errorf("%s knows %s, which the index does not hold", who, id)
		}
		idx.Entries[i].KnownBy = append(idx.Entries[i].KnownBy, who)
	}
	return rows.Err()
}
