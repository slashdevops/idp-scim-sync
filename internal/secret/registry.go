package secret

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// minValueLength is the shortest value Register accepts. Matching shorter
	// values would redact ordinary words, and no credential this program
	// handles is that short. A shorter String is still redacted by its own
	// formatting methods; only the Writer layer skips it.
	minValueLength = 8

	// minRunLength is the shortest base64, base64url or hex run inside a
	// value that is matched on its own. 16 keeps JSON keys such as
	// "service_account" (15) out, and every full line of a PEM key (64) in.
	minRunLength = 16
)

// registry is the process-wide set of credential values that every Writer
// removes from output.
//
// It is global on purpose, as an exception to the usual rule against package
// state: the guarantee must not depend on each call site remembering to pass a
// registry around, and the output it protects — the process's stdout and
// stderr, and the default slog logger — is process-wide too.
//
// Readers take no lock: Writers load the current matcher atomically, and
// Register publishes a new one.
var registry = struct {
	matcher atomic.Pointer[matcher]
	values  map[string]struct{}
	mu      sync.Mutex
}{
	values: map[string]struct{}{},
}

// Register adds credential values to the process-wide registry, so that every
// [Writer] and [Scrub] removes them from now on. [New] calls it; call it
// directly only for a credential that is not held in a [String], such as the
// raw bytes handed to a library.
//
// Empty values, values shorter than 8 bytes and values already registered are
// ignored, so calling Register again on every Lambda invocation costs a map
// lookup per value.
func Register(values ...string) {
	registry.mu.Lock()
	defer registry.mu.Unlock()

	added := false
	for _, v := range values {
		if len(v) < minValueLength {
			continue
		}
		if _, ok := registry.values[v]; ok {
			continue
		}

		registry.values[v] = struct{}{}
		added = true
	}

	if added {
		registry.matcher.Store(newMatcher(registry.values))
	}
}

// matcher finds and removes the registered credentials and their derived
// forms. It is immutable once built.
//
// Finding nothing must be cheap, because that is the answer for almost every
// log line. A plain search costs one substring search per pattern, and a
// service-account key alone yields about 40 patterns. So containsAny first
// runs a prefilter whose cost does not depend on the number of patterns.
//
// How the prefilter works:
//   - It samples the output at every gramStride-th byte and tests the 8-byte
//     gram there against a Bloom filter.
//   - The filter holds the grams at offsets 0..gramStride-1 of every pattern
//     of at least longPatternLength bytes.
//
// Why it cannot miss a match:
//   - Any occurrence of such a pattern spans at least gramStride+gramLength-1
//     bytes.
//   - So one sampled position falls inside it at an offset below gramStride,
//     and the gram there is in the filter.
//
// A filter hit only means "maybe", and is confirmed by the plain search;
// false hits cost time, never correctness. Shorter patterns, which only
// arise from values of 8 to 15 bytes and are rare, are always searched
// directly.
type matcher struct {
	// patterns are sorted longest first, so a value is removed whole before
	// any of its fragments, and the result does not depend on map order.
	patterns [][]byte

	// short are the patterns too short for the prefilter.
	short [][]byte

	// bloom is the prefilter's bit set, bloomBits wide, with two hashes.
	bloom []uint64
}

const (
	gramLength        = 8
	gramStride        = 9
	longPatternLength = gramStride + gramLength - 1 // 16
	bloomBitsLog2     = 18                          // 32 KiB: stays in cache
	bloomBits         = 1 << bloomBitsLog2
)

var redactedBytes = []byte(Redacted)

func newMatcher(values map[string]struct{}) *matcher {
	set := make(map[string]struct{}, len(values)*8)
	add := func(p string) {
		if len(p) >= minValueLength {
			set[p] = struct{}{}
		}
	}

	addEncoded := func(v string) {
		add(v)

		// The forms a log handler or error message may re-encode the value in.
		add(jsonEscaped(v, true))
		add(jsonEscaped(v, false))
		add(goQuoted(v))
	}

	for v := range values {
		addEncoded(v)

		fragmentSources := []string{v}
		if fields, ok := serviceAccountSecrets(v); ok {
			// A key file also holds the project ID, the client ID and Google's
			// URLs, which are not secret and appear in ordinary output, such as
			// group addresses. Fragments come only from the secret fields, and
			// the private key is matched whole as well, decoded.
			fragmentSources = fields
			for _, f := range fields {
				addEncoded(f)
			}
		}

		for _, src := range fragmentSources {
			credentialRuns(src, func(run string) {
				if len(run) >= minRunLength {
					add(run)
				}
			})
		}
	}

	patterns := make([][]byte, 0, len(set))
	for p := range set {
		patterns = append(patterns, []byte(p))
	}

	slices.SortFunc(patterns, func(a, b []byte) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}

		return bytes.Compare(a, b)
	})

	m := &matcher{
		patterns: patterns,
		bloom:    make([]uint64, bloomBits/64),
	}

	for _, p := range patterns {
		if len(p) < longPatternLength {
			m.short = append(m.short, p)
			continue
		}

		for offset := range gramStride {
			m.addGram(binary.LittleEndian.Uint64(p[offset:]))
		}
	}

	return m
}

func (m *matcher) addGram(g uint64) {
	h1, h2 := gramHashes(g)
	m.bloom[h1/64] |= 1 << (h1 % 64)
	m.bloom[h2/64] |= 1 << (h2 % 64)
}

func (m *matcher) mayHoldGram(g uint64) bool {
	h1, h2 := gramHashes(g)

	return m.bloom[h1/64]&(1<<(h1%64)) != 0 && m.bloom[h2/64]&(1<<(h2%64)) != 0
}

// gramHashes returns two independent bit positions for a gram.
func gramHashes(g uint64) (uint64, uint64) {
	const shift = 64 - bloomBitsLog2

	h1 := (g * 0x9E3779B97F4A7C15) >> shift
	h2 := ((g ^ (g >> 29)) * 0xBF58476D1CE4E5B9) >> shift

	return h1, h2
}

// containsAny reports whether p holds any registered pattern.
func (m *matcher) containsAny(p []byte) bool {
	for _, pattern := range m.short {
		if bytes.Contains(p, pattern) {
			return true
		}
	}

	for i := 0; i+gramLength <= len(p); i += gramStride {
		if m.mayHoldGram(binary.LittleEndian.Uint64(p[i:])) {
			return m.containsAnyLong(p)
		}
	}

	return false
}

// containsAnyLong searches p for every pattern; it confirms a prefilter hit.
func (m *matcher) containsAnyLong(p []byte) bool {
	for _, pattern := range m.patterns {
		if len(pattern) >= longPatternLength && bytes.Contains(p, pattern) {
			return true
		}
	}

	return false
}

// scrub returns p with every registered pattern replaced by Redacted. It
// returns p itself, without allocating, when there is nothing to replace.
func (m *matcher) scrub(p []byte) []byte {
	out := p
	for _, pattern := range m.patterns {
		if bytes.Contains(out, pattern) {
			out = bytes.ReplaceAll(out, pattern, redactedBytes)
		}
	}

	return out
}

// serviceAccountSecrets returns the secret fields of a Google service-account
// key file, private_key and private_key_id, and whether v is one.
func serviceAccountSecrets(v string) ([]string, bool) {
	if !strings.HasPrefix(strings.TrimSpace(v), "{") {
		return nil, false
	}

	var key struct {
		PrivateKey   string `json:"private_key"`
		PrivateKeyID string `json:"private_key_id"`
	}
	if err := json.Unmarshal([]byte(v), &key); err != nil || key.PrivateKey == "" {
		return nil, false
	}

	fields := []string{key.PrivateKey}
	if key.PrivateKeyID != "" {
		fields = append(fields, key.PrivateKeyID)
	}

	return fields, true
}

// jsonEscaped returns v as encoding/json writes it inside a string, without
// the quotes, with or without HTML escaping.
func jsonEscaped(v string, escapeHTML bool) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(escapeHTML)
	if err := enc.Encode(v); err != nil {
		return ""
	}

	s := strings.TrimSuffix(buf.String(), "\n")

	return strings.TrimSuffix(strings.TrimPrefix(s, `"`), `"`)
}

// goQuoted returns v as strconv.Quote writes it (used by the %q verb and by
// slog's text handler), without the quotes.
func goQuoted(v string) string {
	q := strconv.Quote(v)

	return q[1 : len(q)-1]
}

// credentialRuns calls fn with every maximal run of base64, base64url or hex
// characters in v. A backslash escape (\n, \", A and so on) ends a run
// and is skipped, so the lines of a PEM key stored in JSON with escaped
// newlines come out as separate runs.
func credentialRuns(v string, fn func(string)) {
	start := -1
	flush := func(end int) {
		if start >= 0 {
			fn(v[start:end])
			start = -1
		}
	}

	for i := 0; i < len(v); i++ {
		c := v[i]

		if c == '\\' {
			flush(i)
			if i+1 < len(v) && v[i+1] == 'u' {
				i += 5
			} else {
				i++
			}

			continue
		}

		if isRunByte(c) {
			if start < 0 {
				start = i
			}

			continue
		}

		flush(i)
	}

	flush(len(v))
}

func isRunByte(c byte) bool {
	switch {
	case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9':
		return true
	case c == '+', c == '/', c == '=', c == '_', c == '-':
		return true
	default:
		return false
	}
}
