// Package embed turns text into vectors and finds the nearest of them: the
// embeddings port, its adapters, the codec the indexes store vectors with and
// an exact top-k by cosine (architecture section 5).
package embed

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
)

const (
	float32Size  = 4
	wordsPerHash = sha256.Size / float32Size
	fakeModel    = "fake"
)

// Embedder turns texts into vectors, one per text and in the same order.
// Every vector has Dim elements; an adapter that learns the dimension from
// the model reports 0 until it has returned a vector. Model names what
// produced them, so an index can refuse vectors from another model.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Dim() int
	Model() string
}

// NewFake returns an Embedder for tests: each text maps to the same unit
// vector of dim elements every time, without a model. Equal texts give equal
// vectors; anything else, unrelated ones.
func NewFake(dim int) Embedder {
	return fake{dim: dim}
}

type fake struct {
	dim int
}

func (f fake) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		out[i] = f.vector(text)
	}
	return out, nil
}

// vector fills the elements in groups of wordsPerHash: each group is the
// SHA-256 of its number and the text, read as 4-byte words mapped onto
// [-1, 1]. The whole is then scaled to unit length.
func (f fake) vector(text string) []float32 {
	v := make([]float32, f.dim)
	var block [sha256.Size]byte
	var squares float64
	for i := range v {
		word := i % wordsPerHash
		if word == 0 {
			block = sha256.Sum256(fmt.Appendf(nil, "%d\x00%s", i/wordsPerHash, text))
		}
		bits := binary.LittleEndian.Uint32(block[word*float32Size:])
		v[i] = float32(float64(bits)/math.MaxUint32*2 - 1)
		squares += float64(v[i]) * float64(v[i])
	}
	length := float32(math.Sqrt(squares))
	for i := range v {
		v[i] /= length
	}
	return v
}

func (f fake) Dim() int { return f.dim }

func (fake) Model() string { return fakeModel }

// Encode is v as little-endian float32s, the form the embedding columns of
// the session and world databases hold.
func Encode(v []float32) []byte {
	b := make([]byte, len(v)*float32Size)
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*float32Size:], math.Float32bits(x))
	}
	return b
}

// Decode reverses Encode. It fails on a length that is not a whole number of
// float32s, which means the bytes are not a vector.
func Decode(b []byte) ([]float32, error) {
	if len(b)%float32Size != 0 {
		return nil, fmt.Errorf("embed: %d bytes is not a whole number of float32s", len(b))
	}
	v := make([]float32, len(b)/float32Size)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*float32Size:]))
	}
	return v, nil
}
