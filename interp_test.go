package tickle

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// run evaluates script and returns "<code> <result>" the way
// "catch {script} r; puts \"$c $r\"" would print it.
func run(script string) string {
	in := New(Options{})
	r, err := in.Run(script)
	if err != nil {
		if e, ok := err.(*Exception); ok {
			return itoa(int(e.Code)) + " " + e.Value
		}
		return "1 " + err.Error()
	}
	return "0 " + r
}

func itoa(n int) string { return strconv.Itoa(n) }

// differential scripts: each is run in tclsh and here and the results compared.
var differential = []string{
	// expr: arithmetic and typing
	`expr {1+2*3}`, `expr {(1+2)*3}`, `expr {10/3}`, `expr {-10/3}`, `expr {10%3}`, `expr {-10%3}`, `expr {10%-3}`,
	`expr {10/3.0}`, `expr {2**10}`, `expr {2**-1}`, `expr {2**0.5}`, `expr {-2**2}`, `expr {2**3**2}`,
	`expr {9223372036854775807+1}`, `expr {-9223372036854775808-1}`, `expr {9223372036854775807*2}`,
	`expr {1<<62}`, `expr {1<<64}`, `expr {-1>>1}`, `expr {5&3}`, `expr {5|3}`, `expr {5^3}`, `expr {~5}`,
	`expr {1.5+1}`, `expr {1e3}`, `expr {1e20}`, `expr {1e-5}`, `expr {0.1+0.2}`, `expr {1.0}`, `expr {100.0/3}`,
	`expr {0x10+0b11+0o17}`, `expr {010}`, `expr {1_000+1}`, `expr {3 == 3.0}`, `expr {"a" < "b"}`, `expr {"abc" eq "abc"}`,
	`expr {1 ? "y" : "n"}`, `expr {0 ? 1 : 2}`, `expr {1 && 0}`, `expr {1 || 0}`, `expr {!1}`, `expr {!0}`, `expr {true && yes}`,
	`expr {abs(-3)}`, `expr {abs(-3.5)}`, `expr {int(3.9)}`, `expr {int(-3.9)}`, `expr {round(2.5)}`, `expr {round(-2.5)}`,
	`expr {floor(2.5)}`, `expr {ceil(2.1)}`, `expr {sqrt(16)}`, `expr {double(3)}`, `expr {max(1,5,3)}`, `expr {min(2.5,1)}`,
	`expr {pow(2,3)}`, `expr {fmod(7,3)}`, `expr {hypot(3,4)}`, `expr {isqrt(17)}`, `expr {bool(3)}`,
	`expr {1/0}`, `expr {1%0}`, `expr {1.0/0}`, `expr {"a"+1}`, `expr {""+1}`, `expr {1 +}`, `expr {(1}`, `expr {1 2}`,
	`expr {3 in {1 2 3}}`, `expr {4 ni {1 2 3}}`, `expr {"a b" in {{a b} c}}`, `expr {1 < 2 && 2 < 3}`, `expr {5 > 3 > 1}`,
	`set a 5; expr {$a * 2}`, `set a(x) 3; expr {$a(x) + 1}`, `expr {[string length abc] + 1}`, `expr {"1" + "2"}`,
	`expr 1+2`, `expr 1 + 2`, `expr {2 * (3 + 4)}`, `expr {1.5e2}`, `expr {.5}`, `expr {5.}`, `expr {1e400}`, `expr {-0.0}`,
	// set, unset, incr, append
	`set x 1`, `set x`, `unset x`, `set x 1; unset x; set x`, `incr x`, `set x 5; incr x; incr x 10; incr x -3`, `set x abc; incr x`,
	`append x a b c; append x d`, `set a(1) x; set a(2) y; set a(1)`, `set a(1) x; set a`, `set a x; set a(1) y`,
	`set a(1) x; unset a(1); info exists a(1)`, `info exists nope`, `unset nope`, `unset -nocomplain nope`,
	// control flow
	`if {1} {set r a} else {set r b}`, `if {0} {set r a} elseif {1} {set r c} else {set r b}`, `if {0} {set r a}`,
	`if 1 then {set r a}`, `if {"yes"} {set r 1}`, `if {"maybe"} {set r 1}`,
	`set i 0; while {$i < 5} {incr i}; set i`, `set s 0; for {set i 0} {$i < 5} {incr i} {incr s $i}; set s`,
	`set s ""; foreach x {a b c} {append s $x}; set s`, `set s ""; foreach {a b} {1 2 3 4 5} {append s "$a-$b,"}; set s`,
	`set s ""; foreach a {1 2} b {x y z} {append s "$a$b "}; set s`,
	`set i 0; while 1 {incr i; if {$i > 3} break}; set i`, `set s ""; foreach x {1 2 3 4} {if {$x == 2} continue; append s $x}; set s`,
	`break`, `continue`, `return 5`, `catch {error boom} m; set m`, `catch {error boom}`, `catch {set zz} m; set m`,
	`catch {return -code error oops} m; set m`, `catch {break}`, `catch {continue}`, `catch {return x}`, `catch {expr {1+}} m; set m`,
	`error "a b"`, `catch {nosuchcmd 1 2} m; set m`,
	// proc
	`proc f {a b} {expr {$a+$b}}; f 1 2`, `proc f {a {b 10}} {expr {$a+$b}}; f 1`, `proc f {a {b 10}} {expr {$a+$b}}; f 1 2`,
	`proc f {a} {return $a}; f`, `proc f {a} {return $a}; f 1 2`, `proc f args {llength $args}; f 1 2 3`, `proc f {a args} {list $a $args}; f 1 2 3`,
	`proc f {} {return 5; set x 1}; f`, `proc f {} {set x 1}; f`, `proc f {} {global g; set g 7}; f; set g`,
	`proc fact {n} {if {$n <= 1} {return 1}; expr {$n * [fact [expr {$n-1}]]}}; fact 10`,
	`proc fact {n} {if {$n <= 1} {return 1}; expr {$n * [fact [expr {$n-1}]]}}; fact 25`,
	`proc f {} {break}; f`, `proc f {} {upvar 1 v x; set x 9}; set v 1; f; set v`, `proc f {} {uplevel 1 {set q 3}}; f; set q`,
	`proc f {} {return -code break}; while 1 {f; set r no; break}`, `proc inc {n} {incr n}; inc 5`,
	`proc loop {} {loop}; loop`, `proc f {x} {info level 0}; f 3`, `proc f {a {b 2}} {}; info args f`, `proc f {a} {set a}; info body f`,
	// lists
	`list a b c`, `list a {b c} d`, `list {} a`, `list "a b" {c d}`, `list a\{b`, `list #a`, `list a #b`, `list "a\nb"`, `list {a}b`,
	`llength {a b c}`, `llength {}`, `llength {a {b c} d}`, `llength "a \{"`, `lindex {a b c} 1`, `lindex {a b c} end`, `lindex {a b c} end-1`,
	`lindex {a b c} 5`, `lindex {{a b} {c d}} 1 0`, `lindex {a b c} 1+1`, `lrange {a b c d} 1 2`, `lrange {a b c d} 2 end`, `lrange {a b} 5 9`,
	`set l {a b}; lappend l c d; set l`, `lappend nl x`, `lreplace {a b c d} 1 2 X`, `lreplace {a b c} 1 1`, `linsert {a b c} 1 X Y`, `linsert {a b} end Z`,
	`lreverse {a b c}`, `lassign {1 2 3} a b; list $a $b`, `lassign {1} a b; list $a $b`, `join {a b c} ,`, `join {a b c}`, `split a,b,c ,`,
	`split "a b  c"`, `split abc {}`, `split {} ,`, `lrepeat 2 a b`, `lmap x {1 2 3} {expr {$x*2}}`, `set l {a b c}; lset l 1 X; set l`,
	`lsearch {a b c} b`, `lsearch {a b c} z`, `lsearch -glob {abc bcd} b*`, `lsearch -all {a b a} a`, `lsearch -inline {a1 b2} b*`,
	`lsort {c a b}`, `lsort -decreasing {c a b}`, `lsort -integer {10 9 100}`, `lsort -real {1.5 1.25}`, `lsort {10 9 100}`, `lsort -dictionary {a10 a9 A2}`,
	`lsort -unique {b a b}`, `lsort -index 1 {{a 2} {b 1}}`, `concat a b {c d}`, `concat {a b} {} c`, `llength "a b"x`,
	// strings
	`string length hello`, `string length ""`, `string index hello 1`, `string index hello end`, `string index hello 10`, `string range hello 1 3`,
	`string range hello 3 end`, `string range hello -2 1`, `string equal a a`, `string equal -nocase A a`, `string compare a b`, `string compare b a`,
	`string compare a a`, `string match a* abc`, `string match {[a-c]x} bx`, `string match ?? ab`, `string match -nocase A* abc`, `string match {a\*} {a*}`,
	`string map {a 1 b 2} abcab`, `string map {ab X a Y} aab`, `string toupper abc`, `string tolower ABC`, `string totitle hello`, `string trim "  x  "`,
	`string trimleft xxabc x`, `string trimright abcxx x`, `string first b abcb`, `string last b abcb`, `string first z abc`, `string repeat ab 3`,
	`string reverse abc`, `string replace abcdef 1 2 XY`, `string cat a b c`, `string is integer 12`, `string is integer 1.5`, `string is double 1.5`,
	`string is alpha abc`, `string is alpha ab1`, `string is digit 123`, `string is space " "`, `string is boolean yes`, `string is integer ""`, `string is integer -strict ""`,
	`string length é`, `string index aéb 1`, `string bogus x`, `string length`,
	// misc
	// expr details
	`expr {1eq4}`, `expr {1ne4}`, `expr {1eqx}`, `expr {1in {1 2}}`, `expr {2inx}`, `expr {1.5x}`, `expr {1x}`, `expr {1e5x}`, `expr {0x1fz}`, `expr {0b12}`, `expr {0o289}`, `expr {1.5.3}`, `expr {08}`, `expr {5e}`,
	`expr {{1.0} eq {1.00}}`, `expr {"1.0" eq "1.00"}`, `expr {{1.0} == {1.00}}`, `expr {"0x10"}`, `expr {{ 1.0 }}`, `expr {" 5 "}`, `expr {{abc}}`, `expr hypot ( 3 , 4 )`,
	`expr {hypot("a b", 2.0)}`, `expr {hypot("a", 2.0)}`, `expr acos(-2.0)`, `expr wide(1.0e30)`, `expr wide(-1e30)`, `expr int(1e30)`, `expr NaN`, `expr {NaN+1}`, `expr {1+NaN}`, `expr {NaN == NaN}`, `expr {isnan(NaN)}`,
	`expr {srand(0)}`, `expr {srand(1)}`, `expr {srand(-5)}`, `expr {srand(2**40)}`, `expr {srand(12345)}; expr {rand()}; expr {rand()}`, `expr {srand(1.5)}`, `expr {srand("a")}`,
	`expr {true}`, `expr {tr}`, `expr {bool(ye)}`, `expr {bool(o)}`, `expr {bool(of)}`, `expr {!tru}`, `expr {!y}`, `expr {!of}`, `expr {!o}`, `expr {!"true "}`, `set v "true "; expr {!$v}`, `set v tru; expr {!$v}`,
	`expr {0**-1}`, `expr {0.0**-1}`, `expr {0**-1.0}`, `expr {isqrt({rubbish})}`, `expr {isqrt(NaN)}`, `expr {isqrt(-1.0)}`, `expr isqrt(0.0)`, `expr isqrt(15.9)`, `expr {entier(NaN)}`, `expr {int(NaN)}`, `expr {int(Inf)}`, `expr {round(NaN)}`,
	`expr {isunordered(true, 1.0)}`, `expr {!"foo bar"}`, `expr {~"foo bar"}`, `expr {-"a b"}`, `expr {"a b"+1}`, `expr {1+"a b"}`, `expr {1+{}}`, `expr {- {}}`,
	`fpclassify 1.5`, `fpclassify 0`, `fpclassify NaN`, `fpclassify gorp`, `fpclassify`, `fpclassify 1e-320`, `fpclassify -Inf`,
	"expr {1 # c\n+ 2}", "expr {max(1# c\n,2)}", `expr {1 #}`, "expr {#c\n 5}",
	`expr {1 lt 2}`, `expr {"a" lt "b"}`, `expr {2 ge 10}`, `expr {"2" ge "10"}`, `expr {1 gt 0}`, `expr {1 le 1}`, `expr {lt}`, `expr {1 lt}`,
	`expr 4.9406564584124654e-324`, `expr 2.4703282292062327e-324`, `expr 2.47032822920623e-324`, `expr 1e-324`, `::tcl::mathfunc::abs 1e-324`, `expr {sqrt("1[string repeat 0 616]") == 1e308}`,
	`::tcl::mathfunc::abs gorp`, `::tcl::mathfunc::int {1 2}`, `::tcl::mathfunc::double gorp`, `::tcl::mathfunc::round gorp`, `::tcl::mathfunc::ceil {1 2}`, `::tcl::mathfunc::bool gorp`, `::tcl::mathfunc::bool {1 2}`, `::tcl::mathfunc::isinf gorp`, `::tcl::mathfunc::max gorp`, `::tcl::mathfunc::hypot gorp 1`, `::tcl::mathfunc::abs gorp 1`,
	// errorInfo
	`catch {set x $nosuch} m; set ::errorInfo`, `catch {set} m; set ::errorInfo`, `proc p {} {set x $nosuch}; catch p m; set ::errorInfo`, `proc p {} {\n  set a 1\n  set x $nosuch\n}; catch p m; set ::errorInfo`,
	`set z for; catch {$z {set i 0} {$i<3} {incr i} {error boom}} m; set ::errorInfo`, `set z while; catch {$z 1 {error boom}} m; set ::errorInfo`, `set z foreach; catch {$z a {1 2} {error boom}} m; set ::errorInfo`, `catch {eval {error boom}} m; set ::errorInfo`,
	`catch {eval "set a 1\nerror boom"} m; set ::errorInfo`, `catch {uplevel 0 {error boom}} m; set ::errorInfo`, `proc p {} {error boom}; proc q {} {p}; catch q m; set ::errorInfo`, `set z set; catch {$z x [error boom]} m; set ::errorInfo`,
	`catch {error msg myinfo} m; set ::errorInfo`, `catch {error msg {} {A B}} m; list $::errorInfo $::errorCode`, `set z if; catch {$z 1 {error boom}} m; set ::errorInfo`, `set z for; catch {$z {error a} {1} {} {}} m; set ::errorInfo`, `set z for; catch {$z {set i 0} {$i<2} {error x} {}} m; set ::errorInfo`,
	`set x 1; catch {incr x 1a} m; set ::errorInfo`, `catch {error [string repeat x 200]} m; catch {set [string repeat y 200]} m; set ::errorInfo`, `catch {string repeat} m; set ::errorInfo`,
	`catch {error boom} m o; dict get $o -errorinfo`, `catch {error boom} m o; dict get $o -errorline`, `proc p {} {\n\n error boom}; catch p m o; dict get $o -errorline`,
	// binary
	`binary format c 65`, `binary format s 1`, `binary format S 1`, `binary format i 1`, `binary format I 258`, `binary format w 1`, `binary format W 1`,
	`binary format a3 xy`, `binary format A5 xy`, `binary format a* hello`, `binary format b8 10101010`, `binary format B8 10101010`, `binary format h2 1f`, `binary format H2 1f`,
	`binary format c* {1 2 3}`, `binary format s2 {1 2}`, `binary format f 1.5`, `binary format d 1.5`, `binary format Q 1.5`, `binary format x3`, `binary format a2x2a1 ab c`,
	`binary format c -1`, `binary format s 70000`, `binary format c 200`, `binary format i 0x7fffffff`, `binary format b5 11111`, `binary format H3 abc`, `binary format a5 abc`,
	`binary format a2 abcdef`, `binary format c`, `binary format c 1 2`, `binary format c abc`, `binary format z 1`, `binary format @4a x`, `binary format a3X2a x y`,
	`binary scan \x01\x02 c* l; set l`, `binary scan \x01\x02\x03\x04 i v; set v`, `binary scan \x01\x02\x03\x04 I v; set v`, `binary scan \xff c v; set v`, `binary scan \xff cu v; set v`,
	`binary scan \xff\xff s v; set v`, `binary scan \xff\xff su v; set v`, `binary scan abcdef a3a3 x y; list $x $y`, `binary scan {ab  } A* v; set v`, `binary scan \xaa b8 v; set v`,
	`binary scan \xaa B8 v; set v`, `binary scan \x1f h2 v; set v`, `binary scan \x1f H2 v; set v`, `binary scan \x01 s v`, `binary scan abc a* v; set v`, `binary scan abc a5 v; set v`,
	`binary scan \x00\x00\xc0\x3f f v; set v`, `binary scan \x00\x00\x00\x00\x00\x00\xf8\x3f d v; set v`, `binary scan abcd x2a2 v; set v`, `binary scan abcd a2X1a1 x y; list $x $y`,
	`binary scan abcd @2a1 v; set v`, `binary scan \x01\x02\x03\x04\x05\x06\x07\x08 w v; set v`, `binary scan \x01\x02\x03\x04\x05\x06\x07\x08 W v; set v`, `binary scan abc c2 v; set v`,
	`binary scan ab a1 x y`, `binary scan ab a1a1 x`, `binary scan abc b* v; set v`, `binary scan abc H* v; set v`,
	`binary encode hex abc`, `binary decode hex 616263`, `binary decode hex 6162636`, `binary encode base64 abc`, `binary encode base64 a`, `binary encode base64 ab`, `binary decode base64 YWJj`,
	`binary decode base64 YQ==`, `binary encode base64 -maxlen 4 abcdefgh`, `binary encode base64 -maxlen 4 -wrapchar | abcdefgh`, `binary decode hex -strict 6g`, `binary decode base64 -strict Y!Q=`,
	`binary encode uuencode abc`, `binary decode uuencode #86)C`, `binary encode nope abc`, `binary bad`, `binary`, `binary format`,
	`expr {isnan(NaN)}`, `expr {isinf(Inf)}`, `expr {isfinite(1.0)}`, `expr {isnormal(1.0)}`, `expr {issubnormal(1e-310)}`, `expr {isunordered(NaN, 1)}`, `expr {isunordered(1, 2)}`,
	// dict, array
	`dict create a 1 b 2`, `dict get {a 1 b 2} b`, `dict get {a 1} z`, `dict set d a 1; dict set d b 2; set d`, `dict set d a b c 1; set d`,
	`set d {a 1 b 2}; dict unset d a; set d`, `dict exists {a 1} a`, `dict exists {a {b 1}} a b`, `dict keys {a 1 b 2}`, `dict values {a 1 b 2}`,
	`dict size {a 1 b 2}`, `dict merge {a 1} {b 2} {a 3}`, `dict replace {a 1 b 2} a 9`, `dict remove {a 1 b 2} a`, `set d {}; dict incr d n; dict incr d n 5; set d`,
	`set d {}; dict append d k x y; set d`, `set d {}; dict lappend d k x y; set d`, `set r {}; dict for {k v} {a 1 b 2} {lappend r $k=$v}; set r`,
	`dict map {k v} {a 1 b 2} {expr {$v*2}}`, `dict filter {a 1 b 2 c 3} key {[ab]}`, `dict filter {a 1 b 2} value 2`, `dict get {a 1 b}`,
	`set d {a 1}; dict update d a x {set x 5}; set d`, `set d {a 1}; dict with d {set a 7}; set d`, `dict getdef {a 1} z dflt`,
	`array set a {x 1 y 2}; lsort [array names a]`, `array set a {x 1 y 2}; array size a`, `array set a {x 1}; array exists a`, `array exists nope`,
	`array set a {x 1 y 2}; array get a x`, `set a(1) x; array unset a; array exists a`, `array set a {b 1 c 2 d 3}; array names a [bc]*`,
	// regexp, regsub, switch
	`regexp {a(b+)c} xabbbcx m s; list $m $s`, `regexp {x} abc`, `regexp -nocase {ABC} abc`, `regexp -all {a} banana`, `regexp -inline {(\d+)-(\d+)} 12-34`,
	`regexp -indices {b+} abbbc idx; set idx`, `regexp -all -inline {\d} a1b2c3`, `regexp {^a.c$} "a\nc"`, `regexp -line {^b$} "a\nb\nc"`, `regexp {\mfoo\M} "a foo b"`,
	`regsub {b+} abbbc X`, `regsub -all {a} banana A`, `regsub {(a)(b)} xaby {\2\1}`, `regsub {a} xay {[&]}`, `regsub {z} abc X r; set r`, `regsub -all {a} banana A r`,
	`regexp -start 2 {a} aaa`, `string match {*[0-9]} abc1`,
	`switch b {a {set r 1} b {set r 2} default {set r 3}}`, `switch z {a {set r 1} default {set r 3}}`, `switch -glob abc {a* {set r g} default {set r d}}`,
	`switch -regexp abc {^a.c$ {set r m}}`, `switch b {a - b {set r ab} c {set r c}}`, `switch -exact -- -x {-x {set r dash}}`, `switch x {y {set r 1}}`,
	// format, scan, subst
	`format %d 42`, `format %5d 42`, `format %-5d| 42`, `format %05d 42`, `format %+d 42`, `format %x 255`, `format %X 255`, `format %o 8`, `format %b 5`, `format %c 65`,
	`format %s abc`, `format %5s abc`, `format %-5s| abc`, `format %.2s abc`, `format %f 3.14159`, `format %.2f 3.14159`, `format %e 12345.678`, `format %g 0.0001`, `format %g 1e10`, `format %g 123456789`,
	`format %% `, `format {%d %s} 1 two`, `format %2\$s %1\$s a b`, `format %d abc`, `format %d`, `format %d 1.5`, `format %x -1`, `format %u -1`, `format %*d 5 3`, `format %.3d 5`, `format %5.1f 3.14159`,
	`scan 42 %d`, `scan {12 abc} {%d %s}`, `scan {3.5} %f`, `scan abc %d`, `scan {a b} {%c}`, `scan {12:34} {%d:%d}`, `scan 0x1f %i`, `scan abc {%[a-b]}`, `scan {7 8} {%d %d} x y; list $x $y`,
	`subst {a $x b}`, `set x 5; subst {a $x b}`, `subst {1 [expr 1+1] 3}`, `subst -nocommands {[x] y}`, `set x 1; subst -novariables {$x}`, `subst {a\tb}`, `subst -nobackslashes {a\tb}`,
	// try, throw, apply, namespace
	`try {set x 1} finally {set y 2}; list $x $y`, `try {error boom} on error {m} {set m}`, `try {error boom} on error {m o} {dict get $o -code}`, `try {set x ok} on ok {r} {set r}`,
	`try {throw {A B} msg} trap {A} {m} {set m}`, `try {throw {A B} msg} trap {C} {m} {set m}`, `try {error x} finally {set f 1}`, `try {return 5} on return {r} {set r}`,
	`catch {throw {} x} m; set m`, `throw {X Y} oops`, `apply {{x} {expr {$x*2}}} 21`, `apply {{a b} {list $b $a}} 1 2`, `apply {{x} {set x}} `, `apply {{x args} {list $x $args}} 1 2 3`,
	`namespace eval ns {proc p {} {return in}}; ns::p`, `namespace eval ns {variable v 5}; set ns::v`, `namespace eval ns {proc p {} {namespace current}}; ns::p`,
	`namespace eval a::b {proc p {} {return 1}}; a::b::p`, `namespace eval ns {variable x 1; proc get {} {variable x; return $x}}; ns::get`, `namespace current`, `namespace exists nope`,
	`namespace eval ns {}; namespace exists ns`, `namespace eval ns {namespace eval inner {}}; namespace children ns`, `namespace qualifiers ::a::b::c`, `namespace tail ::a::b::c`,
	`namespace eval ns {proc p {} {return 1}; namespace export p}; namespace import ns::p; p`, `proc ::top {} {return t}; namespace eval x {top}`, `namespace eval ns {set v 3}; set ns::v`,
	`namespace parent ::`, `namespace eval a::b {namespace parent}`, `set ::g 5; namespace eval ns {set ::g}`, `namespace eval ns {proc p {} {set ::q 1}}; ns::p; set q`,
	// file, misc
	`file join a b c`, `file join /a b`, `file join a /b c`, `file dirname /a/b/c`, `file dirname a`, `file dirname /a`, `file tail /a/b.txt`, `file extension /a/b.txt`, `file rootname a/b.txt`,
	`file split /a/b/c`, `file split a/b`, `file normalize /a/./b/../c`, `file join a//b`, `file join {} a`, `file extension a.b/c`, `file dirname a/b/`, `file tail a/b/`,
	`lsearch -regexp {a1 b2 c3} {b\d}`, `ledit l 0 0 x`, `set l {a b c}; ledit l 1 1 X Y; set l`, `lsort -dictionary {a1 a10 a2}`, `lindex {a b c} {1}`,
	`eval {set x 5}; set x`, `eval set x 6`, `set c "set y 3"; eval $c; set y`, `concat`, `info commands set`, `set x 1; info vars x`,
	`rename set SET; SET x 5`, `set l {}; foreach x {1 2 3} {lappend l [expr {$x*$x}]}; set l`, `set x {*}{a b}`, `list {*}{a b} c`, `set l {a b}; list {*}$l {*}$l`,
	`puts`, `set a 1; set b [set a]; list $a $b`, "set x \"a\\nb\"; string length $x", `set v 3; set s "v=$v [expr {$v+1}]"`, `set s {a b}; set t "x${s}y"`,
	`proc p {} {error inner}; catch {p} m; set m`, `catch {catch}`, `expr {[catch {error x}] + 1}`,
	`return -code error -errorcode {A B} foo`,
	`uplevel 1 {set zz 1}`, `info level`, `proc f {} {info level}; f`,
}

func TestAgainstTclsh(t *testing.T) {
	if _, err := exec.LookPath("tclsh"); err != nil {
		t.Skip("tclsh not installed")
	}
	for _, s := range differential {
		want := tclsh(t, s)
		got := run(s)
		if want != got {
			t.Errorf("%s\n   ours:  %q\n   tclsh: %q", s, got, want)
		}
	}
}

func tclsh(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.tcl")
	// A fresh sub-interpreter keeps scripts from seeing each other's state.
	prog := "set i [interp create]\nset c [catch {$i eval [lindex $argv 0]} r]\nputs -nonewline \"$c $r\"\n"
	if err := os.WriteFile(path, []byte(prog), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tclsh", path, script).CombinedOutput()
	if err != nil {
		return "tclsh failed: " + string(out)
	}
	return string(out)
}
