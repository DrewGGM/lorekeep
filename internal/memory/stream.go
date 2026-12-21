// Package memory is each character's memory stream: what it perceived and
// concluded, with an importance, stored in the session database.
package memory

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
)

// float32Size is the bytes of one stored embedding component.
const float32Size = 4

const (
	errAppend = "memory: append for %s: %w"
	errLoad   = "memory: load %s: %w"
)

// Kind is what a memory records.
type Kind string

// The kinds of memory.
const (
	KindObservation Kind = "observation"
	KindReflection  Kind = "reflection"
	KindPlan        Kind = "plan"
)

// Memory is one row of the stream. SourceEventID is 0 for a memory that no
// world event produced, such as a reflection; Embedding is nil until the
// background work computes it.
type Memory struct {
	ID               int64
	Owner            string
	Kind             Kind
	Text             string
	Importance       int
	CreatedMinute    int
	LastAccessMinute int
	SourceEventID    int64
	Embedding        []float32
	Reflected        bool
}

// Append inserts m into the stream of m.Owner and returns its identifier.
// m.ID is ignored.
func Append(tx *sql.Tx, m Memory) (int64, error) {
	var source any
	if m.SourceEventID != 0 {
		source = m.SourceEventID
	}
	res, err := tx.Exec(`INSERT INTO memory
		(owner_id, kind, text, importance, created_minute, last_access_minute, source_event_id, embedding, reflected)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.Owner, string(m.Kind), m.Text, m.Importance, m.CreatedMinute, m.LastAccessMinute, source, encode(m.Embedding), m.Reflected)
	if err != nil {
		return 0, fmt.Errorf(errAppend, m.Owner, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf(errAppend, m.Owner, err)
	}
	return id, nil
}

// Load returns the stream of owner, oldest first.
func Load(tx *sql.Tx, owner string) ([]Memory, error) {
	rows, err := tx.Query(`SELECT id, owner_id, kind, text, importance, created_minute, last_access_minute,
		COALESCE(source_event_id, 0), embedding, reflected FROM memory WHERE owner_id = ? ORDER BY id`, owner)
	if err != nil {
		return nil, fmt.Errorf(errLoad, owner, err)
	}
	defer func() { _ = rows.Close() }()
	var out []Memory
	for rows.Next() {
		var m Memory
		var blob []byte
		if err := rows.Scan(&m.ID, &m.Owner, &m.Kind, &m.Text, &m.Importance, &m.CreatedMinute, &m.LastAccessMinute,
			&m.SourceEventID, &blob, &m.Reflected); err != nil {
			return nil, fmt.Errorf(errLoad, owner, err)
		}
		m.Embedding = decode(blob)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf(errLoad, owner, err)
	}
	return out, nil
}

// encode stores a vector as little-endian float32s; an empty one stays
// NULL, as not computed yet. The schema refuses any other length.
func encode(v []float32) []byte {
	if len(v) == 0 {
		return nil
	}
	b := make([]byte, float32Size*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[float32Size*i:], math.Float32bits(f))
	}
	return b
}

func decode(b []byte) []float32 {
	if b == nil {
		return nil
	}
	v := make([]float32, len(b)/float32Size)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[float32Size*i:]))
	}
	return v
}

// Unembedded returns, oldest first, the memories of owners that have no
// vector yet: the background work embeds them.
func Unembedded(tx *sql.Tx, owners []string) ([]int64, error) {
	rows, err := tx.Query(`SELECT id, owner_id FROM memory WHERE embedding IS NULL ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("memory: unembedded: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []int64
	for rows.Next() {
		var id int64
		var owner string
		if err := rows.Scan(&id, &owner); err != nil {
			return nil, fmt.Errorf("memory: unembedded: %w", err)
		}
		if slices.Contains(owners, owner) {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// TextToEmbed returns the text of memory id if it still has no vector; the
// boolean is false if it has one, or there is no such memory.
func TextToEmbed(tx *sql.Tx, id int64) (string, bool, error) {
	var text string
	err := tx.QueryRow(`SELECT text FROM memory WHERE id = ? AND embedding IS NULL`, id).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("memory: text of %d: %w", id, err)
	}
	return text, true, nil
}

// SetEmbedding stores vec as the vector of memory id, unless it has one.
func SetEmbedding(tx *sql.Tx, id int64, vec []float32) error {
	if _, err := tx.Exec(`UPDATE memory SET embedding = ? WHERE id = ? AND embedding IS NULL`, encode(vec), id); err != nil {
		return fmt.Errorf("memory: embedding of %d: %w", id, err)
	}
	return nil
}
