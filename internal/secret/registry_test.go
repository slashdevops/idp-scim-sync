package secret

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
)

// resetRegistry empties the process-wide registry for a benchmark, so that
// values registered by earlier runs do not distort its measurement. It is not
// used by tests, which must hold whatever other tests registered.
func resetRegistry(tb testing.TB) {
	tb.Helper()

	registry.mu.Lock()
	defer registry.mu.Unlock()

	registry.values = map[string]struct{}{}
	registry.matcher.Store(nil)
}

// TestPrefilterNeverMissesAMatch cross-checks the prefilter against a plain
// search at every length and alignment, so a sampling or hashing mistake that
// would let a credential through cannot go unnoticed.
func TestPrefilterNeverMissesAMatch(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/="

	randomString := func(n int) string {
		var b strings.Builder
		for range n {
			b.WriteByte(alphabet[rng.IntN(len(alphabet))])
		}
		return b.String()
	}

	for length := minValueLength; length <= 80; length++ {
		value := randomString(length)
		m := newMatcher(map[string]struct{}{value: {}})

		for prefix := range 2*gramStride + 1 {
			line := []byte(randomString(prefix) + value + randomString(rng.IntN(20)))

			if !m.containsAny(line) {
				t.Fatalf("prefilter missed a %d-byte value at offset %d", length, prefix)
			}
			if bytes.Contains(m.scrub(line), []byte(value)) {
				t.Fatalf("scrub left a %d-byte value at offset %d", length, prefix)
			}
		}
	}
}

func TestPrefilterRejectsUnrelatedText(t *testing.T) {
	sa, _ := serviceAccountJSON(t)
	m := newMatcher(map[string]struct{}{sa: {}})

	if m.containsAny(benchmarkLine) {
		t.Error("an ordinary log line was reported as holding a credential")
	}
}
