// Package diag is the one diagnostic type every stage of upfparse reports
// through: the Tcl parser, the interpreter, the UPF command layer, the design
// queries and the linter. A host converts a Diagnostic once instead of one
// per stage.
//
// Every diagnostic has a Code, a stable kebab-case identifier
// ("syntax-error", "unknown-domain"). Codes are what configuration files and
// tests refer to, so a code is never renamed or reused for a different
// problem; see Known.
package diag

import (
	"fmt"
	"sort"

	"github.com/jfetkotto/upfparse/source"
)

// Severity ranks a diagnostic. The values are ordered from most to least
// serious, so a smaller value is more severe.
type Severity int

const (
	Error Severity = iota
	Warning
	Info
	Hint
)

var severityNames = [...]string{Error: "error", Warning: "warning", Info: "info", Hint: "hint"}

// String returns the lower-case name of s, or "unknown" for a value that is
// not a Severity.
func (s Severity) String() string {
	if s < 0 || int(s) >= len(severityNames) {
		return "unknown"
	}
	return severityNames[s]
}

// MarshalText implements encoding.TextMarshaler, so a Severity encodes as its
// name in JSON.
func (s Severity) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// ParseSeverity is the inverse of Severity.String. It reports false for a name
// that is not a severity.
func ParseSeverity(name string) (Severity, bool) {
	for i, n := range severityNames {
		if n == name {
			return Severity(i), true
		}
	}
	return 0, false
}

// Related points at a second location that explains a diagnostic, such as the
// first definition a duplicate clashes with.
type Related struct {
	Range   source.Position
	Message string
}

// Diagnostic is one problem found in the source.
type Diagnostic struct {
	Code     string
	Severity Severity
	Range    source.Position
	Message  string
	Related  []Related
}

// String formats d as "file:line:col: severity[code]: message" with one-based
// line and column.
func (d Diagnostic) String() string {
	return fmt.Sprintf("%s: %s[%s]: %s", d.Range, d.Severity, d.Code, d.Message)
}

// Codes of the diagnostics the front end itself produces. Later stages add
// theirs to Known.
const (
	CodeSyntaxError   = "syntax-error"
	CodeInternalError = "internal-error"
)

// Known lists every diagnostic code, in the order they were introduced.
var Known = []string{
	CodeSyntaxError,
	CodeInternalError,
}

// Sort orders ds by file, then position, then code, so output is stable.
func Sort(ds []Diagnostic) {
	sort.SliceStable(ds, func(i, j int) bool {
		a, b := ds[i], ds[j]
		if a.Range.File != b.Range.File {
			return a.Range.File < b.Range.File
		}
		if a.Range.Line != b.Range.Line {
			return a.Range.Line < b.Range.Line
		}
		if a.Range.Character != b.Range.Character {
			return a.Range.Character < b.Range.Character
		}
		return a.Code < b.Code
	})
}
