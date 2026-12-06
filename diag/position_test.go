package diag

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
