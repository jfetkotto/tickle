package utf16

import "testing"

func TestLen(t *testing.T) {
	cases := map[string]int{"": 0, "abc": 3, "é": 1, "\U0001F600": 2, "a\U0001F600b": 4}
	for s, want := range cases {
		if got := Len(s); got != want {
			t.Errorf("Len(%q) = %d, want %d", s, got, want)
		}
	}
}
