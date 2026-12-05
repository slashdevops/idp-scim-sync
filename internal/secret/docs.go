// Package secret keeps credentials out of every output of the program.
//
// It works in two independent layers, so that a leak needs both to fail.
//
// The first is the [String] type. A credential held in a String cannot print
// itself: every formatting path — fmt verbs, log/slog, encoding/json,
// encoding.TextMarshaler, YAML — renders it as [Redacted]. Its storage is a
// pointer, so even reflection-based printing of a struct that holds it in an
// unexported field shows an address, never the value. The only way to read the
// value is [String.Reveal], and the places allowed to call it are listed in a
// test (see callsites_test.go): a new call site fails the build until someone
// adds it on purpose, in review.
//
// The second is a process-wide registry of credential values and a [Writer]
// that removes every registered value from the bytes passing through it.
// Creating a String registers its value automatically, so a credential is
// known to the Writer from the moment it becomes a String, not when some call
// site remembers to register it. The binaries route stdout, stderr, the slog
// handlers, the log package and cobra through Writers, which catches a
// credential that reached output some other way: embedded in an error message,
// echoed back by an upstream API, or revealed and then logged by mistake.
//
// Besides each raw value, the registry also matches the forms in which a log
// handler may re-encode it (JSON-escaped and Go-quoted), and every run of 16 or
// more base64, base64url or hex characters inside it. The runs cover the lines
// of a PEM private key, which survive any escaping intact.
//
// Performance: a Writer costs one substring search per registered pattern per
// write, and allocates nothing when no credential is present, which is every
// write in normal operation. See the benchmarks in writer_test.go.
package secret
