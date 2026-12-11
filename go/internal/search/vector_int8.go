package search

import (
	"math"
	"strings"
)

// VocabEntry is one row of vocab_embeddings.
type VocabEntry struct {
	Token string
	IDF   float64
	Vec   []int8
}

// EntityVector is one row of entity_embeddings.
type EntityVector struct {
	EntityID int64
	Kind     string
	Dim      int
	Scale    float64
	Vec      []int8
}

// Encoder turns arbitrary query text into the same 128d int8 space as the
// offline entity vectors. Known tokens use the baked vocabulary; unseen tokens
// fall back to the deterministic hash vector shared with Python.
type Encoder struct {
	vocab map[string]VocabEntry
	dim   int
}

// NewEncoder builds an encoder over the baked vocabulary.
func NewEncoder(vocab map[string]VocabEntry, dim int) *Encoder {
	if dim <= 0 {
		dim = 128
	}
	if vocab == nil {
		vocab = map[string]VocabEntry{}
	}
	return &Encoder{vocab: vocab, dim: dim}
}

// Dim reports the encoder dimension.
func (e *Encoder) Dim() int {
	if e == nil || e.dim <= 0 {
		return 128
	}
	return e.dim
}

// DecodeInt8 reinterprets little-endian int8 bytes.
func DecodeInt8(blob []byte) []int8 {
	out := make([]int8, len(blob))
	for i, b := range blob {
		out[i] = int8(b)
	}
	return out
}

// HashTokenVector mirrors tools/offline/sc_offline/vector_baker.py exactly.
func HashTokenVector(token string, dim int) []int8 {
	if dim <= 0 {
		return nil
	}
	state := fnv1a64([]byte(token))
	out := make([]int8, dim)
	for i := 0; i < dim; i++ {
		state ^= state >> 33
		state *= 0xFF51AFD7ED558CCD
		state ^= state >> 33
		state *= 0xC4CEB9FE1A85EC53
		state ^= state >> 33
		out[i] = int8(int(state%255) - 127)
	}
	return out
}

func fnv1a64(data []byte) uint64 {
	const (
		offset = 14695981039346656037
		prime  = 1099511628211
	)
	value := uint64(offset)
	for _, b := range data {
		value ^= uint64(b)
		value *= prime
	}
	return value
}

// Tokenize is the Go parity implementation of the Python sub-token splitter:
// CJK unigrams + bigrams + the full run, plus lowercased Latin/digit runs.
func Tokenize(text string) []string {
	lowered := strings.ToLower(text)
	runes := []rune(lowered)
	out := make([]string, 0, len(runes))
	seen := map[string]bool{}
	add := func(token string) {
		if token == "" || seen[token] {
			return
		}
		seen[token] = true
		out = append(out, token)
	}
	for i := 0; i < len(runes); {
		if isHan(runes[i]) {
			j := i
			for j < len(runes) && isHan(runes[j]) {
				j++
			}
			run := runes[i:j]
			for _, r := range run {
				add(string(r))
			}
			for k := 0; k+1 < len(run); k++ {
				add(string(run[k : k+2]))
			}
			if len(run) >= 2 {
				add(string(run))
			}
			i = j
			continue
		}
		if isLatinDigit(runes[i]) {
			j := i
			for j < len(runes) && isLatinDigit(runes[j]) {
				j++
			}
			add(string(runes[i:j]))
			i = j
			continue
		}
		i++
	}
	return out
}

func isLatinDigit(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
}

// EncodeQuery returns a quantized query vector and its int8 L2 norm.
func (e *Encoder) EncodeQuery(text string) ([]int8, float64) {
	tokens := Tokenize(text)
	if len(tokens) == 0 {
		return nil, 0
	}
	dim := e.Dim()
	acc := make([]float64, dim)
	for _, token := range tokens {
		weight := 1.0
		var vec []int8
		if entry, ok := e.vocab[token]; ok && len(entry.Vec) == dim {
			vec = entry.Vec
			if entry.IDF > 0 {
				weight = entry.IDF
			}
		} else {
			vec = HashTokenVector(token, dim)
		}
		for i, value := range vec {
			acc[i] += float64(value) * weight
		}
	}
	maxAbs := 0.0
	for _, value := range acc {
		if absFloat := math.Abs(value); absFloat > maxAbs {
			maxAbs = absFloat
		}
	}
	if maxAbs == 0 {
		return nil, 0
	}
	scale := maxAbs / 127.0
	out := make([]int8, dim)
	var norm float64
	for i, value := range acc {
		q := int8(math.Round(value / scale))
		out[i] = q
		norm += float64(q) * float64(q)
	}
	return out, math.Sqrt(norm)
}

// CosineInt8 computes cosine similarity on quantized vectors.
func CosineInt8(a, b []int8) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot int64
	var na, nb int64
	for i := range a {
		x, y := int64(a[i]), int64(b[i])
		dot += x * y
		na += x * x
		nb += y * y
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return float64(dot) / (math.Sqrt(float64(na)) * math.Sqrt(float64(nb)))
}

// VectorThreshold is the anti-hallucination floor from the Module 2 spec.
const VectorThreshold = 0.72

// EncodeEntity is a test/offline helper mirroring the query encoder.
func (e *Encoder) EncodeEntity(text string) []int8 {
	vec, _ := e.EncodeQuery(text)
	return vec
}
