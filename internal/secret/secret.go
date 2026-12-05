package secret

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
)

// Redacted is what every formatting path renders instead of a credential.
const Redacted = "[REDACTED]"

// String holds a credential so that it cannot be printed by accident.
//
// The zero value is an empty credential and renders as "". A non-empty one
// renders as [Redacted] through fmt (every verb), log/slog, encoding/json,
// encoding.TextMarshaler and YAML. Use [String.Reveal] to read the value, and
// only where it is handed to the system that consumes it.
//
// String implements [encoding.TextUnmarshaler], so viper can decode it through
// mapstructure.TextUnmarshallerHookFunc, and the pflag.Value interface, so it
// can back a command-line flag directly. Both paths register the value.
type String struct {
	// value is a pointer so that reflection-based printers, which cannot call
	// methods on unexported struct fields, print an address instead of the
	// credential.
	value *string
}

// New returns a String holding value and registers value with the
// process-wide registry, so every [Writer] removes it from output from now on.
func New(value string) String {
	if value == "" {
		return String{}
	}

	Register(value)

	return String{value: &value}
}

// Reveal returns the credential. Call it only where the value is handed to the
// system that consumes it, such as an HTTP Authorization header; the call sites
// are pinned by a test.
func (s String) Reveal() string {
	if s.value == nil {
		return ""
	}

	return *s.value
}

// IsZero reports whether the String holds no credential.
func (s String) IsZero() bool {
	return s.value == nil || *s.value == ""
}

// String implements fmt.Stringer. It returns [Redacted], or "" when empty.
func (s String) String() string {
	if s.IsZero() {
		return ""
	}

	return Redacted
}

// GoString implements fmt.GoStringer, for the %#v verb.
func (s String) GoString() string {
	return s.String()
}

// Format implements fmt.Formatter, so that every verb, including %x, %q and
// %d, renders the redacted form rather than the value.
func (s String) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, s.String())
}

// LogValue implements slog.LogValuer.
func (s String) LogValue() slog.Value {
	return slog.StringValue(s.String())
}

// MarshalJSON implements json.Marshaler.
func (s String) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.String())
}

// MarshalText implements encoding.TextMarshaler.
func (s String) MarshalText() ([]byte, error) {
	return []byte(s.String()), nil
}

// MarshalYAML implements the yaml.v3 Marshaler interface.
func (s String) MarshalYAML() (any, error) {
	return s.String(), nil
}

// UnmarshalText implements encoding.TextUnmarshaler. It registers the value.
func (s *String) UnmarshalText(text []byte) error {
	*s = New(string(text))

	return nil
}

// Set implements pflag.Value. It registers the value.
func (s *String) Set(value string) error {
	*s = New(value)

	return nil
}

// Type implements pflag.Value. It reports "string" so that help output reads
// the same as for a plain string flag.
func (s *String) Type() string {
	return "string"
}
