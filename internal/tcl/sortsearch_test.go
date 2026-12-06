package tcl

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tclshBatch runs many scripts in one tclsh, each in a fresh interpreter, and
// returns "code result" for each.
func tclshBatch(t *testing.T, scripts []string) []string {
	t.Helper()
	dir := t.TempDir()
	var sb strings.Builder
	sb.WriteString("set scripts {\n")
	for _, s := range scripts {
		sb.WriteString(QuoteElement(s, false) + "\n")
	}
	sb.WriteString("}\nforeach s $scripts {\n set i [interp create]\n set c [catch {$i eval $s} r]\n interp delete $i\n puts [string map {\\\\ \\\\\\\\ \\n \\\\n} \"$c $r\"]\n}\n")
	path := filepath.Join(dir, "b.tcl")
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("tclsh", path).CombinedOutput()
	if err != nil {
		done := strings.Count(string(out), "\n")
		if done < len(scripts) {
			t.Fatalf("tclsh crashed (%v) on script %d: %s", err, done, scripts[done])
		}
		t.Fatalf("tclsh: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != len(scripts) {
		t.Fatalf("tclsh gave %d lines for %d scripts", len(lines), len(scripts))
	}
	return lines
}

func escapeResult(s string) string {
	return strings.NewReplacer("\\", "\\\\", "\n", "\\n").Replace(s)
}

func compareBatch(t *testing.T, scripts []string) {
	t.Helper()
	want := tclshBatch(t, scripts)
	bad := 0
	for i, s := range scripts {
		got := escapeResult(run(s))
		if got != want[i] {
			t.Errorf("%s\n   ours:  %s\n   tclsh: %s", s, got, want[i])
			if bad++; bad > 60 {
				t.Fatal("too many differences")
			}
		}
	}
}

func TestLsearchLsortAgainstTclsh(t *testing.T) {
	if _, err := exec.LookPath("tclsh"); err != nil {
		t.Skip("tclsh not installed")
	}
	r := rand.New(rand.NewSource(7))
	lists := []string{`{}`, `{a b c}`, `{c b a}`, `{1 2 3 10 20}`, `{10 9 8 7 7 1}`, `{a1 a10 a2 A1 b}`, `{3.5 1e2 -4 0.1}`, `{{a 3} {b 1} {c 2} {a 1}}`, `{{1 {x y}} {2 {p q}} {0 {m n}}}`,
		`{a b c d e f}`, `{x 1 y 2 z 3}`, `{B a C b A c}`, `{1 1 2 2 3 3}`, `{apple Banana cherry}`}
	pats := []string{`a`, `b`, `{a 1}`, `1`, `3`, `7`, `a*`, `{[ab]}`, `10`, `2.5`, `x`, `B`, `{}`}
	searchOpts := []string{"-all", "-ascii", "-bisect", "-decreasing", "-dictionary", "-exact", "-glob", "-increasing", "-inline", "-integer", "-nocase", "-not", "-real", "-regexp", "-sorted", "-subindices"}
	valOpts := []string{"-index 0", "-index 1", "-index end", "-index {1 0}", "-start 1", "-stride 2", "-stride 3", "-stride 1", "-index foo", "-start x"}
	var scripts []string
	for n := 0; n < 1500; n++ {
		var opts []string
		for _, o := range searchOpts {
			if r.Intn(6) == 0 {
				opts = append(opts, o)
			}
		}
		for _, o := range valOpts {
			if r.Intn(14) == 0 {
				opts = append(opts, o)
			}
		}
		r.Shuffle(len(opts), func(i, j int) { opts[i], opts[j] = opts[j], opts[i] })
		scripts = append(scripts, "lsearch "+strings.Join(opts, " ")+" "+lists[r.Intn(len(lists))]+" "+pats[r.Intn(len(pats))])
	}
	sortOpts := []string{"-ascii", "-decreasing", "-dictionary", "-increasing", "-integer", "-nocase", "-real", "-unique", "-indices"}
	sortVals := []string{"-index 0", "-index 1", "-index end", "-index {1 0}", "-stride 2", "-stride 3", "-stride 1", "-index foo", "-stride x", "-command {string compare}", "-command {expr {$a-$b}}"}
	for n := 0; n < 1500; n++ {
		var opts []string
		for _, o := range sortOpts {
			if r.Intn(6) == 0 {
				opts = append(opts, o)
			}
		}
		for _, o := range sortVals {
			if r.Intn(12) == 0 {
				opts = append(opts, o)
			}
		}
		r.Shuffle(len(opts), func(i, j int) { opts[i], opts[j] = opts[j], opts[i] })
		scripts = append(scripts, "lsort "+strings.Join(opts, " ")+" "+lists[r.Intn(len(lists))])
	}
	compareBatch(t, scripts)
}

func TestExtraCommandsAgainstTclsh(t *testing.T) {
	if _, err := exec.LookPath("tclsh"); err != nil {
		t.Skip("tclsh not installed")
	}
	r := rand.New(rand.NewSource(11))
	nums := []string{"0", "1", "5", "-3", "10", "2", "0.5", "1.5", "-2.5", "3", "x", "1e1"}
	var scripts []string
	for n := 0; n < 600; n++ {
		var a []string
		switch r.Intn(6) {
		case 0:
			a = []string{nums[r.Intn(len(nums))]}
		case 1:
			a = []string{nums[r.Intn(len(nums))], nums[r.Intn(len(nums))]}
		case 2:
			a = []string{nums[r.Intn(len(nums))], []string{"to", ".."}[r.Intn(2)], nums[r.Intn(len(nums))]}
		case 3:
			a = []string{nums[r.Intn(len(nums))], nums[r.Intn(len(nums))], "by", nums[r.Intn(len(nums))]}
		case 4:
			a = []string{nums[r.Intn(len(nums))], "count", nums[r.Intn(len(nums))]}
		default:
			a = []string{nums[r.Intn(len(nums))], "count", nums[r.Intn(len(nums))], "by", nums[r.Intn(len(nums))]}
		}
		scripts = append(scripts, "lseq "+strings.Join(a, " "))
	}
	for _, s := range []string{
		`lremove {a b c d e} 1 3`, `lremove {a b c} end`, `lremove {a b c} 7 -1`, `lremove {a b c} x`, `lremove`, `lremove {{}{}}`,
		`tcl::prefix match {apple apricot} app`, `tcl::prefix match {apple apricot} ap`, `tcl::prefix match -error {} {a b} c`,
		`tcl::prefix match -message wombat {apa bepa bear} be`, `tcl::prefix match -exact {apa} ap`, `tcl::prefix match {} foo`,
		`tcl::prefix all {apa aska appa} ap`, `tcl::prefix longest {apa aska appa} a`, `tcl::prefix longest {apa apa} a`, `tcl::prefix bogus`,
		`tcl::string::length abc`, `tcl::string::insert abc 1 X`, `tcl::string::insert abc`, `tcl::string::map {a b} aaa`,
	} {
		scripts = append(scripts, s)
	}
	compareBatch(t, scripts)
}
