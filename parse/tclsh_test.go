package parse

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The differential test runs the same substitution-free command through tclsh
// and through this parser and compares the resulting words code point by code
// point. It is skipped when tclsh is not installed. Scripts with $ or [ are
// left out because tclsh would evaluate them.

const showProc = `proc foo args {
  foreach a $args { puts [join [lmap c [split $a ""] {scan $c %c}] ,] }
  puts --
}
`

// tclWords returns tclsh's view of the arguments of "foo <src>", one line of
// comma separated code points per word, or ok=false when tclsh reports an
// error.
func tclWords(t *testing.T, src string) (words []string, ok bool) {
	path := filepath.Join(t.TempDir(), "s.tcl")
	if err := os.WriteFile(path, []byte(showProc+"foo "+src+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(tclshPath(), path).Output()
	if err != nil {
		return nil, false
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	return lines[:len(lines)-1], true
}

func ourWords(src string) (words []string, clean bool) {
	s, ds := Parse("t", "foo "+src+"\n")
	if len(ds) != 0 {
		return nil, false
	}
	if len(s.Commands) != 1 {
		return nil, true // several commands: not comparable with one foo call
	}
	for _, w := range s.Commands[0].Words[1:] {
		if w.Expand {
			return nil, true
		}
		text, _ := w.Literal()
		var cps []string
		for _, r := range text {
			cps = append(cps, fmt.Sprint(int(r)))
		}
		words = append(words, strings.Join(cps, ","))
	}
	return words, true
}

func compareWithTclsh(t *testing.T, src string) {
	t.Helper()
	want, tclOK := tclWords(t, src)
	got, clean := ourWords(src)
	if got == nil && clean {
		return
	}
	if !tclOK {
		if clean {
			t.Errorf("tclsh rejects %q but the parser reports no diagnostic", src)
		}
		return
	}
	if !clean {
		t.Errorf("parser reports a diagnostic for %q which tclsh accepts", src)
		return
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q: words %v, tclsh %v", src, got, want)
	}
}

func TestAgainstTclsh(t *testing.T) {
	requireTclsh(t)
	for _, src := range []string{
		`a b c`, `{a b} "c d"`, `{a {b} c}`, `{a \} b}`, "{a \\\n  b}", "a \\\n b", `\n\t\\`,
		`\101 \7 \18 \400`, `\x41 \x4 \xg \x41C \x414 \x0041`, `é \u41 \U0001F600 \u`, `\a\b\f\r\v`, `\q \é`,
		`"a\"b"`, `"a;b"`, `a;`, `{}`, `""`, `a{b`, `a"b`, `{a}b`, `"a"b`, `{a`, `"a`,
	} {
		compareWithTclsh(t, src)
	}
}

func TestAgainstTclshRandom(t *testing.T) {
	requireTclsh(t)
	alphabet := []string{"a", "b", " ", "{", "}", `"`, `\`, "\n", ";", "x", "4", "2", "u", "0", "1", "7", "#", "]", "(", ")", "é"}
	rng := rand.New(rand.NewSource(1))
	n := 600
	if testing.Short() {
		n = 50
	}
	for i := 0; i < n; i++ {
		var sb strings.Builder
		for j, l := 0, 1+rng.Intn(10); j < l; j++ {
			sb.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		src := sb.String()
		if strings.Contains(src, "{*}") {
			continue
		}
		compareWithTclsh(t, src)
	}
}

// requireTclsh skips the test unless tclsh is Tcl 8.6, the version tickle
// follows. Other versions differ in commands and messages, so comparing with
// them is noise. TICKLE_TCLSH names the binary to use instead of "tclsh".
func requireTclsh(t testing.TB) {
	t.Helper()
	cmd := exec.Command(tclshPath())
	cmd.Stdin = strings.NewReader("puts [info patchlevel]")
	out, err := cmd.Output()
	if err != nil {
		t.Skip("tclsh not installed")
	}
	if v := strings.TrimSpace(string(out)); !strings.HasPrefix(v, "8.6.") {
		t.Skipf("tclsh is %s, tests need 8.6", v)
	}
}

func tclshPath() string {
	if p := os.Getenv("TICKLE_TCLSH"); p != "" {
		return p
	}
	return "tclsh"
}
