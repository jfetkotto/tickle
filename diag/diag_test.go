package diag

import (
	"encoding/json"
	"testing"

	"github.com/jfetkotto/upfparse/source"
)

func TestSeverityRoundTrip(t *testing.T) {
	for _, name := range []string{"error", "warning", "info", "hint"} {
		s, ok := ParseSeverity(name)
		if !ok || s.String() != name {
			t.Errorf("ParseSeverity(%q) = %v, %v", name, s, ok)
		}
	}
	if _, ok := ParseSeverity("fatal"); ok {
		t.Error("ParseSeverity accepted an unknown name")
	}
	if Severity(99).String() != "unknown" {
		t.Error("out-of-range severity should print as unknown")
	}
}

func TestSeverityJSON(t *testing.T) {
	b, err := json.Marshal(Warning)
	if err != nil || string(b) != `"warning"` {
		t.Errorf("Marshal(Warning) = %s, %v", b, err)
	}
}

func TestDiagnosticString(t *testing.T) {
	d := Diagnostic{
		Code:     CodeSyntaxError,
		Severity: Error,
		Range:    source.Position{File: "a.upf", Line: 2, Character: 4},
		Message:  "missing close brace",
	}
	want := "a.upf:3:5: error[syntax-error]: missing close brace"
	if got := d.String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestSortIsStable(t *testing.T) {
	ds := []Diagnostic{
		{Code: "b", Range: source.Position{File: "z", Line: 1}},
		{Code: "a", Range: source.Position{File: "a", Line: 5}},
		{Code: "a", Range: source.Position{File: "a", Line: 1, Character: 3}},
		{Code: "c", Range: source.Position{File: "a", Line: 1, Character: 3}},
	}
	Sort(ds)
	got := ""
	for _, d := range ds {
		got += d.Code
	}
	if got != "acab" {
		t.Errorf("order = %q, want acab", got)
	}
}

func TestKnownCodesAreUniqueKebabCase(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range Known {
		if seen[c] {
			t.Errorf("duplicate code %q", c)
		}
		seen[c] = true
		for _, r := range c {
			if !(r >= 'a' && r <= 'z' || r == '-') {
				t.Errorf("code %q is not kebab-case", c)
				break
			}
		}
	}
}
