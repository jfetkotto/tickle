package tickle

import (
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// tclshCrashed marks a script that crashed tclsh itself; Tcl 8.6 aborts on a
// few odd lsearch option mixes, and those scripts cannot be compared.
const tclshCrashed = "\x00crashed"

// tclshBatch runs many scripts in one tclsh, each in a fresh interpreter, and
// returns "code result" for each. A script that kills tclsh is marked and the
// rest are run again.
func tclshBatch(t *testing.T, scripts []string) []string {
	t.Helper()
	var all []string
	for len(all) < len(scripts) {
		rest := scripts[len(all):]
		lines, crashedAt := tclshRun(t, rest)
		all = append(all, lines...)
		if crashedAt >= 0 {
			all = append(all, tclshCrashed)
		}
	}
	return all
}

// tclshRun runs scripts and returns their results, and the index of the
// script that crashed tclsh (or -1).
func tclshRun(t *testing.T, scripts []string) ([]string, int) {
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
	out, err := exec.Command(tclshPath(), path).CombinedOutput()
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if out == nil || len(out) == 0 {
		lines = nil
	}
	if err != nil {
		if len(lines) < len(scripts) {
			return lines, len(lines)
		}
		t.Fatalf("tclsh: %v", err)
	}
	if len(lines) != len(scripts) {
		t.Fatalf("tclsh gave %d lines for %d scripts", len(lines), len(scripts))
	}
	return lines, -1
}

func escapeResult(s string) string {
	return strings.NewReplacer("\\", "\\\\", "\n", "\\n").Replace(s)
}

func compareBatch(t *testing.T, scripts []string) {
	t.Helper()
	want := tclshBatch(t, scripts)
	bad := 0
	for i, s := range scripts {
		if want[i] == tclshCrashed || strings.Contains(want[i], "freed object") {
			continue
		}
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
	requireTclsh(t)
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
	requireTclsh(t)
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

func TestTraceConstAgainstTclsh(t *testing.T) {
	requireTclsh(t)
	pre := `proc tr {args} {lappend ::log $args}; set ::log {}; `
	body := []string{
		`trace add variable x write tr; set x 1; set x 2; set ::log`,
		`trace add variable x read tr; set x 1; set y $x; set ::log`,
		`set x 1; trace add variable x {read write unset} tr; set x 2; set x; unset x; set ::log`,
		`trace add variable x unset tr; set x 1; unset x; set ::log`,
		`trace add variable x read tr; lappend x a; set ::log`,
		`trace add variable x read tr; append x a; set ::log`,
		`trace add variable x write tr; append x a; incr x; set ::log`,
		`trace add variable x read tr; catch {incr x}; set ::log`,
		`set a(1) 1; trace add variable a read tr; set a(1); set a(2) 5; catch {set a(3)}; set ::log`,
		`set a(1) 1; trace add variable a(1) write tr; set a(1) 2; set a(2) 3; set ::log`,
		`set a(1) 1; trace add variable a {write unset} tr; set a(1) 2; unset a(1); unset a; set ::log`,
		`set a(1) 1; set a(2) 2; trace add variable a(1) unset tr; trace add variable a unset tr; unset a; set ::log`,
		`trace add variable x write tr; trace add variable x write tr2; proc tr2 {args} {lappend ::log [list two $args]}; set x 1; set ::log`,
		`trace add variable x write tr; trace info variable x`,
		`trace add variable x {read write} tr; trace info variable x`,
		`trace add variable x write tr; trace remove variable x write tr; set x 1; list [trace info variable x] $::log`,
		`trace variable x rw tr; trace vinfo x`,
		`trace variable x w tr; set x 1; trace vdelete x w tr; set x 2; set ::log`,
		`trace add variable x write {error boom}; list [catch {set x 1} m] $m [set x]`,
		`trace add variable x read {error boom}; set x 1; list [catch {set x} m] $m`,
		`proc p {} {trace add variable v unset tr; set v 1}; p; set ::log`,
		`proc p {} {global g; trace add variable g write tr; set g 1}; p; set g 2; set ::log`,
		`proc p {} {upvar 1 g l; trace add variable l write tr; set l 1}; p; set g; set ::log`,
		`trace add variable x write {set ::z}; set x 1`,
		`trace add variable x read tr; info exists x; set ::log`,
		`trace add variable x read {unset ::x; list}; set x 1; catch {set x} m; set m`,
		`trace add variable x read {set ::x 9; list}; set x 1; set x`,
		`trace add variable x write {set ::x 9; list}; set x 1; set x`,
		`trace add variable x wrong tr`, `trace add variable x {} tr`, `trace add variable x`, `trace add bogus x read tr`, `trace`, `trace bogus`, `trace add`,
		`trace info variable nosuch`, `trace add variable x(1) read tr; set x(1) 1; set x(1); set ::log`,
		`const A 1; list [catch {set A 2} m] $m`, `const A 1; list [catch {unset A} m] $m [info exists A]`, `const A 1; unset -nocomplain A; set A`,
		`const A 1; list [catch {append A x} m] $m`, `const A 1; list [catch {incr A} m] $m`, `const A 1; list [catch {lappend A x} m] $m`,
		`const A 1; const A 2; set A`, `const`, `const A`, `const A 1 2`, `const a(1) 2`, `array set X {a b}; const X 1`,
		`const ::nosuchns::x 10`, `proc p {} {const L 1; catch {set L 2} m; set m}; p`, `const A {a 1}; catch {dict set A a 2} m; set m`,
		`trace add variable X write tr; const X gorp; list $::log [set X]`, `trace add variable X write {error bad}; catch {const X 1} m; list $m [catch {set X 2}]`,
		`trace add variable X read tr; const X gorp; list $X $X $::log`,
		`const A 1; upvar 0 A B; catch {set B 2} m; set m`, `const A 1; catch {array set A {a 1}} m; set m`, `const A 1; info exists A`,
		`namespace eval n {const X 1}; catch {set n::X 2} m; set m`,
	}
	var scripts []string
	for _, b := range body {
		scripts = append(scripts, pre+b)
	}
	compareBatch(t, scripts)
}

func TestArrayAgainstTclsh(t *testing.T) {
	requireTclsh(t)
	pre := `array set a {x 1 y 2 z 3}; `
	body := []string{
		`array names a`, `lsort [array names a]`, `lsort [array names a x*]`, `array names a -exact y`, `array names a -regexp {[xy]}`, `array names a -bogus x`, `array names nosuch`,
		`array get a x`, `lsort [array get a]`, `array get a q*`, `array size a`, `array size nosuch`, `array exists a`, `array exists nosuch`,
		`set s [array startsearch a]; list $s [array anymore a $s] [array nextelement a $s] [array nextelement a $s] [array nextelement a $s] [array anymore a $s] [array nextelement a $s]`,
		`set s [array startsearch a]; set t [array startsearch a]; list $s $t`, `set s [array startsearch a]; array donesearch a $s; array anymore a $s`,
		`array anymore a s-9-a`, `array anymore a bogus`, `array anymore a s-1-b`, `array startsearch nosuch`, `set q 1; array startsearch q`, `array startsearch`,
		`array set b {}; array exists b`, `array set a {1}`, `set q 1; array set q {a b}`, `set q 1; array set q {}`, `array set a(1) {a b}`,
		`array unset a x; lsort [array names a]`, `array unset a *; array size a`, `array unset a; array exists a`, `array unset nosuch`, `array unset a x y`,
		`array default set a 7; list [array default get a] [array default exists a] [set a(nope)] [array size a]`, `array default get a`, `array default exists a`,
		`array default set a 7; array default unset a; array default exists a`, `array default get nosuch`, `array default exists nosuch`, `array default bogus a`,
		`array default set a 7; list [array get a nope] [info exists a(nope)] [array names a]`,
		`set r {}; array for {k v} a {lappend r $k=$v}; lsort $r`, `array for {k} a {}`, `array for {k v} nosuch {}`, `array for {k v} a {break}`, `array for {k v} a {error boom}`,
		`array for {k v} a {set a(new) 1}`,
		`array`, `array bogus a`, `array s a`, `array ne a x`, `array exists`, `array size`,
		`trace add variable a array tr; array names a; set ::log`, `trace add variable a array tr; array size a; array get a; set ::log`,
		`proc tr {args} {lappend ::log $args}; set ::log {}; trace add variable a array tr; array exists a; array set a {q 1}; set ::log`,
	}
	var scripts []string
	for _, b := range body {
		scripts = append(scripts, `proc tr {args} {lappend ::log $args}; set ::log {}; `+pre+b)
	}
	compareBatch(t, scripts)
}

func TestInfoAgainstTclsh(t *testing.T) {
	requireTclsh(t)
	pre := `namespace eval n {variable v 1; proc p {a {b 2} args} {}; proc q {} {}; namespace eval m {proc r {} {}}}; proc top {x} {set l 1; upvar 0 ::n::v lv; global tcl_version; list [info vars] [info locals] [info level] [info level 0] [info level -1]}; set g 1; const K 3; `
	body := []string{
		`lsort [info commands n::*]`, `lsort [info procs n::*]`, `info commands top`, `info commands nosuch`, `info procs top`, `info procs set`, `namespace eval n {lsort [info procs]}`,
		`namespace eval n {lsort [info commands q*]}`, `lsort [info commands ::n::*]`, `lsort [info procs ::n::m::*]`, `info commands ::top`, `info commands n::p`, `info procs ::n::p`,
		`info args n::p`, `info args set`, `info args nosuch`, `info args`, `info body n::q`, `info body set`, `info default n::p b v`, `list [info default n::p b v] $v`, `list [info default n::p a v] $v`, `info default n::p zz v`, `info default n::p a`,
		`top 5`, `info level`, `info level 0`, `info level 1`, `info level x`, `info level 1 2`, `proc t {} {info level 0}; t`, `proc t {} {info level 1}; t`, `proc t {} {info level -1}; t`, `proc t {} {info level 2}; t`, `proc t {} {info level -5}; t`,
		`namespace eval n {info level}`, `namespace eval n {info level 1}`, `lsort [info vars]`, `lsort [info vars t*]`, `lsort [info globals t*]`, `info globals g`, `info vars ::n::*`, `info vars n::*`, `lsort [info vars ::t*]`, `info vars nosuch::*`, `info locals`,
		`info consts`, `info consts K`, `info constant K`, `info constant g`, `info constant nosuch`, `info constant`, `info exists g`, `info exists nosuch`, `info exists`,
		`info cmdtype set`, `info cmdtype top`, `info cmdtype nosuch`, `info cmdtype`, `expr {[info cmdcount] > 0}`,
		`info complete {a b}`, `info complete "a {b"`, `info complete "a \\\n"`, `info complete "a \"b"`, `info complete "a \[b"`, `info complete "a;"`, `info complete ""`, `info complete "#c"`, `info complete "a {b\n"`, `info complete "a \\\\"`, `info complete "a {b}}"`,
		`info complete`, `info complete a b`, `info complete "\{"`, `info complete "a \\{"`, `info complete "{a}b"`, `info complete "a b;\\\n"`,
		`info functions abs`, `lsort [info functions s*]`, `info functions nosuch`, `info patchlevel`, `info tclversion`, `info patchlevel x`, `info sharedlibextension x`, `info hostname x`,
		`info`, `info bogus`, `info c`, `info l`, `info s`, `info e`, `info cmd`, `info script`, `info script foo; info script`, `info loaded x`, `info library x`, `info coroutine`, `info errorstack`,
	}
	var scripts []string
	for _, b := range body {
		scripts = append(scripts, pre+b)
	}
	compareBatch(t, scripts)
}

func TestMathFuncsAgainstTclsh(t *testing.T) {
	requireTclsh(t)
	var scripts []string
	for _, e := range []string{`signbit(-0.0)`, `signbit(2)`, `signbit(-3)`, `dim(5,3)`, `dim(3,5)`, `dim(2.5,1)`, `trunc(2.7)`, `trunc(-2.7)`, `trunc(5)`, `logb(8)`, `logb(0)`, `log2(8)`, `log2(5)`, `exp2(3)`, `expm1(1e-5)`, `log1p(1e-5)`, `cbrt(27)`, `cbrt(-8)`, `copysign(3,-1)`, `copysign(3,1)`, `erf(0.5)`, `erfc(0.5)`, `gamma(5)`, `gamma(0)`, `gamma(-1)`, `lgamma(0)`, `acosh(2)`, `asinh(1)`, `atanh(1)`, `atanh(2)`, `fma(2,3,4)`, `ldexp(1,4)`, `ldexp(1.5,2)`, `nextafter(1,2)`, `nextafter(1,0)`, `remainder(7,3)`, `remainder(8,3)`, `remainder(1,0)`, `fma(1,2)`, `ldexp(1,2.5)`, `acosh(0.5)`, `dim(1,2,3)`, `trunc(1e300)`, `trunc(inf)`, `signbit(nan)`, `logb(inf)`, `copysign(inf,-1)`, `erf(abc)`, `cbrt("x")`} {
		scripts = append(scripts, "expr {"+e+"}")
	}
	compareBatch(t, scripts)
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
