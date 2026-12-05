package secret

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

// sentinel returns a unique credential-like value for one test.
func sentinel(t *testing.T) string {
	t.Helper()

	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random: %v", err)
	}

	return "SENTINEL" + hex.EncodeToString(b)
}

// holder has the shapes a credential can be printed through: an exported
// field, an unexported field (which fmt cannot call methods on), a pointer, and
// containers.
type holder struct {
	Exported   String
	Pointer    *String
	Slice      []String
	Map        map[string]String
	unexported String
}

func TestStringNeverRendersItsValue(t *testing.T) {
	value := sentinel(t)
	s := New(value)
	h := holder{
		Exported:   s,
		unexported: s,
		Pointer:    &s,
		Slice:      []String{s},
		Map:        map[string]String{"k": s},
	}

	var out bytes.Buffer

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10.3s"} {
		fmt.Fprintf(&out, verb+"\n", s)
		fmt.Fprintf(&out, verb+"\n", &s)
		fmt.Fprintf(&out, verb+"\n", h)
		fmt.Fprintf(&out, verb+"\n", &h)
	}

	fmt.Fprint(&out, s, h, fmt.Errorf("wrapped: %v", h), fmt.Sprint(s))

	for _, handler := range []slog.Handler{
		slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}),
		slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}),
	} {
		slog.New(handler).Debug("msg", "s", s, "ptr", &s, "holder", h, "holderPtr", &h, slog.Any("any", s))
	}

	j, err := json.Marshal(h)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	out.Write(j)

	y, err := yaml.Marshal(h)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	out.Write(y)

	text, err := s.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText: %v", err)
	}
	out.Write(text)

	if strings.Contains(out.String(), value) {
		t.Fatalf("the credential value was rendered:\n%s", strings.ReplaceAll(out.String(), value, "<CREDENTIAL>"))
	}

	if !strings.Contains(out.String(), Redacted) {
		t.Fatalf("expected the redacted marker in the output, got:\n%s", out.String())
	}
}

func TestStringZeroValue(t *testing.T) {
	var s String

	if !s.IsZero() {
		t.Error("zero String: IsZero() = false, want true")
	}
	if got := s.Reveal(); got != "" {
		t.Errorf("zero String: Reveal() = %q, want empty", got)
	}
	if got := fmt.Sprint(s); got != "" {
		t.Errorf("zero String renders %q, want empty", got)
	}
	if !New("").IsZero() {
		t.Error(`New(""): IsZero() = false, want true`)
	}
}

func TestStringReveal(t *testing.T) {
	value := sentinel(t)

	if got := New(value).Reveal(); got != value {
		t.Errorf("Reveal() = %q, want the value passed to New", got)
	}
}

func TestStringUnmarshalTextAndSetRegister(t *testing.T) {
	for name, load := range map[string]func(*String, string) error{
		"UnmarshalText": func(s *String, v string) error { return s.UnmarshalText([]byte(v)) },
		"Set":           func(s *String, v string) error { return s.Set(v) },
	} {
		t.Run(name, func(t *testing.T) {
			value := sentinel(t)

			var s String
			if err := load(&s, value); err != nil {
				t.Fatalf("%s: %v", name, err)
			}

			if got := s.Reveal(); got != value {
				t.Errorf("Reveal() = %q, want %q", got, value)
			}
			if got := Scrub("x " + value + " y"); strings.Contains(got, value) {
				t.Errorf("%s did not register the value: Scrub returned %q", name, got)
			}
		})
	}
}

// TestStringAsPflagValue pins the command-line path: a flag backed by a String
// receives the value, and its help text shows no fake default.
func TestStringAsPflagValue(t *testing.T) {
	value := sentinel(t)

	var s String
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	fs.VarP(&s, "token", "t", "a credential")

	var help bytes.Buffer
	fs.SetOutput(&help)
	fs.PrintDefaults()

	if strings.Contains(help.String(), "default") {
		t.Errorf("help output shows a default for an empty credential flag: %q", help.String())
	}

	if err := fs.Parse([]string{"-t", value}); err != nil {
		t.Fatalf("parse: %v", err)
	}

	if got := s.Reveal(); got != value {
		t.Errorf("flag value = %q, want %q", got, value)
	}
}
