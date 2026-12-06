package tickle

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestListQuotingAgainstTclsh checks QuoteElement against what tclsh's own
// "list" produces, for random elements, as first and as later elements.
func TestListQuotingAgainstTclsh(t *testing.T) {
	if _, err := exec.LookPath("tclsh"); err != nil {
		t.Skip("tclsh not installed")
	}
	alphabet := []string{"a", "b", " ", "{", "}", `"`, `\`, "\n", "\t", ";", "[", "]", "$", "#", "é", "x", "1", "-", "(", ")"}
	rng := rand.New(rand.NewSource(7))
	var inputs []string
	for i := 0; i < 3000; i++ {
		var sb strings.Builder
		for j, l := 0, 1+rng.Intn(6); j < l; j++ {
			sb.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		inputs = append(inputs, sb.String())
	}
	inputs = append(inputs, "", "{", "}", "{}", "a{", "{a", `a\`, `\`, "#", "#a")
	var script strings.Builder
	for _, s := range inputs {
		h := hex.EncodeToString([]byte(s))
		fmt.Fprintf(&script, "set s [encoding convertfrom utf-8 [binary decode hex %s]]\nputs [string map {\\n \\u2424} [list $s]]\nputs [string map {\\n \\u2424} [list x $s]]\n", "{"+h+"}")
	}
	path := filepath.Join(t.TempDir(), "q.tcl")
	if err := os.WriteFile(path, []byte(script.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("tclsh", path).CombinedOutput()
	if err != nil {
		t.Fatalf("tclsh: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) != 2*len(inputs) {
		t.Fatalf("got %d lines for %d inputs", len(lines), len(inputs))
	}
	bad := 0
	for i, s := range inputs {
		mark := func(x string) string { return strings.ReplaceAll(x, "\n", "␤") }
		if got, want := mark(QuoteElement(s, true)), lines[2*i]; got != want && bad < 15 {
			t.Errorf("first element %q: got %q, tclsh %q", s, got, want)
			bad++
		}
		if got, want := mark("x "+QuoteElement(s, false)), lines[2*i+1]; got != want && bad < 15 {
			t.Errorf("later element %q: got %q, tclsh %q", s, got, want)
			bad++
		}
	}
}
