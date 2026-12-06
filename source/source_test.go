package source

import "testing"

func TestPositionString(t *testing.T) {
	p := Position{File: "x.upf", Line: 0, Character: 0}
	if got := p.String(); got != "x.upf:1:1" {
		t.Errorf("String() = %q", got)
	}
	if !p.IsPoint() {
		t.Error("a zero-width position should be a point")
	}
	p.EndCharacter = 3
	if p.IsPoint() {
		t.Error("a spanning position is not a point")
	}
}

func TestUTF16Len(t *testing.T) {
	cases := map[string]int{"": 0, "abc": 3, "é": 1, "\U0001F600": 2, "a\U0001F600b": 4}
	for s, want := range cases {
		if got := UTF16Len(s); got != want {
			t.Errorf("UTF16Len(%q) = %d, want %d", s, got, want)
		}
	}
}
