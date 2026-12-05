package secret

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// The non-secret identifiers in the fixture key file. They are long enough to
// be mistaken for credential fragments, which is the point.
const (
	fixtureProjectID = "acme-identity-sync-prod"
	fixtureClientID  = "112233445566778899001"
)

// serviceAccountJSON returns a service-account key file with a real RSA key,
// with every field Google puts in one, and the base64 lines of that key.
func serviceAccountJSON(t testing.TB) (string, []string) {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}

	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	sa, err := json.Marshal(map[string]string{
		"type":                        "service_account",
		"project_id":                  fixtureProjectID,
		"private_key_id":              "0123456789abcdef0123456789abcdef01234567",
		"private_key":                 keyPEM,
		"client_email":                "idp-scim-sync@" + fixtureProjectID + ".iam.gserviceaccount.com",
		"client_id":                   fixtureClientID,
		"auth_uri":                    "https://accounts.google.com/o/oauth2/auth",
		"token_uri":                   "https://oauth2.googleapis.com/token",
		"auth_provider_x509_cert_url": "https://www.googleapis.com/oauth2/v1/certs",
		"client_x509_cert_url":        "https://www.googleapis.com/robot/v1/metadata/x509/idp-scim-sync%40" + fixtureProjectID + ".iam.gserviceaccount.com",
		"universe_domain":             "googleapis.com",
	})
	if err != nil {
		t.Fatalf("marshal service account: %v", err)
	}

	var lines []string
	for line := range strings.SplitSeq(keyPEM, "\n") {
		if len(line) >= minRunLength && !strings.HasPrefix(line, "-----") {
			lines = append(lines, line)
		}
	}

	return string(sa), lines
}

func TestWriterRemovesEveryEncoding(t *testing.T) {
	token := sentinel(t)
	sa, keyLines := serviceAccountJSON(t)
	Register(token, sa)

	quoted := func(s string) string { return fmt.Sprintf("%q", s) }
	jsonString := func(s string) string { b, _ := json.Marshal(s); return string(b) }

	tests := map[string]string{
		"raw token":                         "token=" + token + " end",
		"token in a URL query":              "GET https://example.com/?t=" + token + "&x=1",
		"raw service account":               "open " + sa + ": file name too long",
		"service account, JSON-escaped":     `{"msg":"x","config":` + jsonString(sa) + `}`,
		"service account, Go-quoted":        "config=" + quoted(sa),
		"service account, quoted twice":     quoted(quoted(sa)),
		"only the private key, decoded":     "key: " + strings.Join(keyLines, "\n"),
		"one key line in an unrelated line": "fragment " + keyLines[3] + " leaked",
	}

	for name, line := range tests {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			n, err := NewWriter(&out).Write([]byte(line))
			if err != nil {
				t.Fatalf("Write: %v", err)
			}
			if n != len(line) {
				t.Errorf("Write reported %d bytes, want len(p) = %d", n, len(line))
			}

			got := out.String()
			for _, needle := range append([]string{token}, keyLines...) {
				if strings.Contains(got, needle) {
					t.Fatalf("output still holds a credential fragment:\n%s", got)
				}
			}
			if !strings.Contains(got, Redacted) {
				t.Errorf("output has no redaction marker:\n%s", got)
			}
		})
	}
}

// TestWriterKeepsServiceAccountMetadata pins that registering a key file
// redacts its secret fields only: the project ID, client ID, client email and
// Google's URLs appear in ordinary output, such as group addresses, and must
// pass through.
func TestWriterKeepsServiceAccountMetadata(t *testing.T) {
	sa, keyLines := serviceAccountJSON(t)
	m := newMatcher(map[string]struct{}{sa: {}})

	for _, line := range []string{
		"group gcp-" + fixtureProjectID + "-admins@example.com synced",
		"client_id=" + fixtureClientID,
		"idp-scim-sync@" + fixtureProjectID + ".iam.gserviceaccount.com",
		"https://www.googleapis.com/robot/v1/metadata/x509/idp-scim-sync%40" + fixtureProjectID + ".iam.gserviceaccount.com",
		`{"auth_provider_x509_cert_url":"https://www.googleapis.com/oauth2/v1/certs","auth_uri":"https://accounts.google.com/o/oauth2/auth"}`,
	} {
		if got := string(m.scrub([]byte(line))); got != line {
			t.Errorf("non-secret metadata was redacted:\n got %s\nwant %s", got, line)
		}
	}

	for _, secretPart := range append([]string{"0123456789abcdef0123456789abcdef01234567"}, keyLines...) {
		if got := string(m.scrub([]byte("x " + secretPart + " y"))); strings.Contains(got, secretPart) {
			t.Errorf("a secret field survived: %s", got)
		}
	}
}

func TestWriterPassesCleanOutputThroughUnchanged(t *testing.T) {
	Register(sentinel(t))

	line := []byte(`time=2026-12-05T10:00:00Z level=INFO msg="starting sync groups" codeVersion=v0.46.0` + "\n")

	var out bytes.Buffer
	if _, err := NewWriter(&out).Write(line); err != nil {
		t.Fatalf("Write: %v", err)
	}

	if !bytes.Equal(out.Bytes(), line) {
		t.Errorf("clean output was modified:\n got %q\nwant %q", out.Bytes(), line)
	}
}

// TestWriterKeepsJSONLogLinesValid pins that the replacement contains nothing
// that needs escaping, so a JSON log line stays parseable after redaction.
func TestWriterKeepsJSONLogLinesValid(t *testing.T) {
	sa, _ := serviceAccountJSON(t)
	token := sentinel(t)
	Register(sa, token)

	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(NewWriter(&out), nil))
	logger.Info("leak", "sa", sa, "token", token, "err", errors.New("open "+sa+": not found"))

	if !json.Valid(bytes.TrimSpace(out.Bytes())) {
		t.Fatalf("redacted JSON log line is not valid JSON:\n%s", out.String())
	}
}

// TestHandlersWriteOneRecordPerCall pins the assumption Writer relies on: the
// standard slog handlers hand it each record in a single Write call, so a
// credential is never split across two calls.
func TestHandlersWriteOneRecordPerCall(t *testing.T) {
	for name, newHandler := range map[string]func(io.Writer) slog.Handler{
		"text": func(w io.Writer) slog.Handler { return slog.NewTextHandler(w, nil) },
		"json": func(w io.Writer) slog.Handler { return slog.NewJSONHandler(w, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			var c countingWriter
			logger := slog.New(newHandler(&c))

			logger.Info("one", "a", strings.Repeat("x", 10_000), "b", map[string]any{"nested": []int{1, 2, 3}})
			logger.Info("two", "err", errors.New("boom"))

			if c.writes != 2 {
				t.Errorf("handler made %d Write calls for 2 records, want 2", c.writes)
			}
		})
	}
}

type countingWriter struct{ writes int }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.writes++
	return len(p), nil
}

func TestWriterIsSafeForConcurrentUse(t *testing.T) {
	token := sentinel(t)
	Register(token)

	var (
		mu  sync.Mutex
		out bytes.Buffer
	)
	w := NewWriter(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return out.Write(p)
	}))

	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			// Registering concurrently with writes exercises the
			// copy-on-write matcher swap.
			Register(fmt.Sprintf("%s-%02d", token, i))
			_, _ = fmt.Fprintf(w, "line %d token=%s\n", i, token)
		})
	}
	wg.Wait()

	if strings.Contains(out.String(), token) {
		t.Fatalf("concurrent writes leaked the token:\n%s", out.String())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestWriterReturnsUnderlyingError(t *testing.T) {
	token := sentinel(t)
	Register(token)

	errBoom := errors.New("boom")
	w := NewWriter(writerFunc(func([]byte) (int, error) { return 0, errBoom }))

	for _, line := range []string{"clean line", "token " + token} {
		if _, err := w.Write([]byte(line)); !errors.Is(err, errBoom) {
			t.Errorf("Write(%q) error = %v, want %v", line, err, errBoom)
		}
	}
}

func TestRegisterIgnoresShortAndEmptyValues(t *testing.T) {
	Register("", "short")

	if got := Scrub("a short word"); got != "a short word" {
		t.Errorf("a value under %d bytes was registered: Scrub returned %q", minValueLength, got)
	}
}

func TestScrubErrorKeepsTheErrorChain(t *testing.T) {
	token := sentinel(t)
	Register(token)

	errBase := errors.New("base")
	err := fmt.Errorf("request with %s failed: %w", token, errBase)

	got := ScrubError(err)
	if strings.Contains(got.Error(), token) {
		t.Errorf("ScrubError left the token in %q", got.Error())
	}
	if !errors.Is(got, errBase) {
		t.Error("ScrubError broke errors.Is")
	}

	clean := errors.New("nothing secret")
	if ScrubError(clean) != clean { //nolint:errorlint // identity is the property under test: a clean error is returned as is
		t.Error("ScrubError wrapped an error that held no credential")
	}
	if ScrubError(nil) != nil {
		t.Error("ScrubError(nil) != nil")
	}
}

func TestCredentialRuns(t *testing.T) {
	var got []string
	credentialRuns(`a\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\nAAAA "id":"0123456789abcdef0123" x<yz`, func(run string) {
		got = append(got, run)
	})

	want := []string{"a", "MIIEvQIBADANBgkqhkiG9w0BAQEFAASC", "AAAA", "id", "0123456789abcdef0123", "x", "yz"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("credentialRuns:\n got %q\nwant %q", got, want)
	}
}

// TestWriterCleanPathDoesNotAllocate pins the performance property the
// binaries depend on: a write holding no credential costs no allocation.
func TestWriterCleanPathDoesNotAllocate(t *testing.T) {
	sa, _ := serviceAccountJSON(t)
	Register(sa, sentinel(t))

	w := NewWriter(io.Discard)
	line := []byte(`{"time":"2026-12-05T10:00:00Z","level":"DEBUG","msg":"scim: buildCreateUserRequest()","user":{"userName":"jane.doe@example.com"}}` + "\n")

	if allocs := testing.AllocsPerRun(1000, func() { _, _ = w.Write(line) }); allocs != 0 {
		t.Errorf("clean Write allocated %.0f times, want 0", allocs)
	}
}

// FuzzWriter checks that a registered credential never survives a Writer,
// whatever surrounds it and in every encoding the program's handlers use.
func FuzzWriter(f *testing.F) {
	sa, keyLines := serviceAccountJSON(f)
	token := "SENTINELfuzz0123456789abcdef"
	Register(sa, token)

	f.Add("prefix ", " suffix", uint8(0))
	f.Add(`{"a":"`, `"}`, uint8(1))
	f.Add("", "", uint8(5))

	f.Fuzz(func(t *testing.T, prefix, suffix string, encoding uint8) {
		var payload string
		switch encoding % 6 {
		case 0:
			payload = sa
		case 1:
			b, _ := json.Marshal(sa)
			payload = string(b)
		case 2:
			payload = fmt.Sprintf("%q", sa)
		case 3:
			payload = token
		case 4:
			var buf bytes.Buffer
			slog.New(slog.NewTextHandler(&buf, nil)).Info("m", "v", sa)
			payload = buf.String()
		case 5:
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Info("m", "v", sa, "t", token)
			payload = buf.String()
		}

		var out bytes.Buffer
		if _, err := NewWriter(&out).Write([]byte(prefix + payload + suffix)); err != nil {
			t.Fatalf("Write: %v", err)
		}

		got := out.String()
		for _, needle := range append([]string{token}, keyLines...) {
			if strings.Contains(got, needle) {
				t.Fatalf("a credential fragment survived (encoding %d)", encoding%6)
			}
		}
	})
}

// benchmarkLine is a typical debug log line: no credential in it.
var benchmarkLine = []byte(`time=2026-12-05T10:00:00.000Z level=DEBUG source=/src/internal/scim/helpers.go:232 msg="scim: buildCreateUserRequest()" user="&{ExternalID:0123456789 UserName:jane.doe@example.com DisplayName:Jane Doe Active:true}"` + "\n")

func BenchmarkWriterClean(b *testing.B) {
	resetRegistry(b)
	sa, _ := serviceAccountJSON(b)
	Register(sa, "SENTINELbench0123456789abcdef")

	w := NewWriter(io.Discard)
	b.ReportAllocs()
	b.SetBytes(int64(len(benchmarkLine)))

	for b.Loop() {
		_, _ = w.Write(benchmarkLine)
	}
}

func BenchmarkWriterWithCredential(b *testing.B) {
	resetRegistry(b)
	sa, _ := serviceAccountJSON(b)
	token := "SENTINELbench0123456789abcdef"
	Register(sa, token)

	line := append(bytes.Clone(benchmarkLine[:len(benchmarkLine)-1]), []byte(" token="+token+"\n")...)
	w := NewWriter(io.Discard)
	b.ReportAllocs()
	b.SetBytes(int64(len(line)))

	for b.Loop() {
		_, _ = w.Write(line)
	}
}
