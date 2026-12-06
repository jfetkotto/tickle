package tclre

import (
	"fmt"
	"testing"
)

func TestFind(t *testing.T) {
	cases := []struct {
		pat, in string
		f       Flags
		want    string
	}{
		{"a|ab", "ab", Flags{}, "[0 2]"},
		{"(a|ab)(c|bcd)(d*)", "abcd", Flags{}, "[0 4 0 2 2 3 3 4]"},
		{"a+?b*", "aabb", Flags{}, "[0 1]"},
		{"(a*)+", "b", Flags{}, "[0 0 0 0]"},
		{`(a)\1`, "xaay", Flags{}, "[1 3 1 2]"},
		{`a(?=b)`, "acab", Flags{}, "[2 3]"},
		{`a(?!b)`, "abac", Flags{}, "[2 3]"},
		{`\mfoo\M`, "a foo b", Flags{}, "[2 5]"},
		{`[[:digit:]]+`, "ab123c", Flags{}, "[2 5]"},
		{`[^a-c]+`, "abxyc", Flags{}, "[2 4]"},
		{"ABC", "xabc", Flags{NoCase: true}, "[1 4]"},
		{"a.c", "a\nc", Flags{}, "[0 3]"},
		{"a.c", "a\nc", Flags{LineStop: true}, "[]"},
		{"^b", "a\nb", Flags{LineAnchor: true}, "[2 3]"},
		{"(?i)abc", "ABC", Flags{}, "[0 3]"},
		{"***=a.c(", "xa.c(", Flags{}, "[1 5]"},
		{"a{2,3}", "aaaa", Flags{}, "[0 3]"},
		{"a b # c", "ab", Flags{Expanded: true}, "[0 2]"},
	}
	for _, c := range cases {
		re, err := Compile(c.pat, c.f)
		if err != nil {
			t.Errorf("%q: %v", c.pat, err)
			continue
		}
		got := fmt.Sprint(re.Find([]rune(c.in), 0, 0))
		if got != c.want {
			t.Errorf("%q on %q = %s, want %s", c.pat, c.in, got, c.want)
		}
	}
}

func TestErrors(t *testing.T) {
	cases := map[string]string{
		"*": "invalid quantifier operand", "a(": "parentheses () not balanced", "[a": "brackets [] not balanced",
		"a{2,1}": "invalid repetition count(s)", "a{1": "braces {} not balanced", `\`: `invalid escape \ sequence`,
		"(?z)": "invalid embedded option", `\1`: "invalid backreference number", "[b-a]": "invalid character range",
		"[[:foo:]]": "invalid character class", "a**": "invalid quantifier operand",
	}
	for pat, want := range cases {
		_, err := Compile(pat, Flags{})
		if err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %q", pat, err, want)
		}
	}
}

func FuzzCompileFind(f *testing.F) {
	for _, s := range []string{"a|b", "(a*)*", `\w+\y`, "[[:alpha:]]+", "x{2,3}?"} {
		f.Add(s, "aab xx")
	}
	f.Fuzz(func(t *testing.T, pat, in string) {
		re, err := Compile(pat, Flags{})
		if err != nil {
			return
		}
		re.FindAll([]rune(in), 0)
	})
}
