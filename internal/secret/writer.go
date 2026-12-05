package secret

import (
	"io"
)

// Writer removes every registered credential from the bytes written through
// it, then writes them to the underlying writer in a single call.
//
// It is safe for concurrent use if the underlying writer is. It holds no
// state between calls, so a credential split across two Write calls would not
// be matched; every writer this program routes through it — slog handlers,
// the log package, cobra's error printing — writes one whole record per call.
type Writer struct {
	w io.Writer
}

// NewWriter returns a Writer that writes to w.
func NewWriter(w io.Writer) *Writer {
	return &Writer{w: w}
}

// Write implements io.Writer. It reports len(p) on success even when the
// redacted output written to the underlying writer has a different length.
func (w *Writer) Write(p []byte) (int, error) {
	m := registry.matcher.Load()
	if m == nil || !m.containsAny(p) {
		return w.w.Write(p)
	}

	if _, err := w.w.Write(m.scrub(p)); err != nil {
		return 0, err
	}

	return len(p), nil
}

// Scrub returns s with every registered credential replaced by [Redacted].
func Scrub(s string) string {
	m := registry.matcher.Load()
	if m == nil {
		return s
	}

	p := []byte(s)
	if !m.containsAny(p) {
		return s
	}

	return string(m.scrub(p))
}

// ScrubError returns err unchanged when its message holds no registered
// credential. Otherwise it returns an error whose message is scrubbed and
// which still unwraps to err, so errors.Is and errors.As keep working.
//
// Use it where an error leaves the process by a path that does not go
// through a Writer, such as the error a Lambda handler returns to the Lambda
// Runtime API.
func ScrubError(err error) error {
	if err == nil {
		return nil
	}

	msg := err.Error()
	if scrubbed := Scrub(msg); scrubbed != msg {
		return &scrubbedError{msg: scrubbed, err: err}
	}

	return err
}

type scrubbedError struct {
	err error
	msg string
}

func (e *scrubbedError) Error() string { return e.msg }

func (e *scrubbedError) Unwrap() error { return e.err }
