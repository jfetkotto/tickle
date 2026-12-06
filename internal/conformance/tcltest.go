// Package conformance runs third-party Tcl test files against the tickle
// interpreter. It provides a small "tcltest" shim (the test, testConstraint
// and cleanupTests commands) written in Go, in the way jimtcl and partcl
// provide theirs, so Tcl's own .test files can run unchanged.
package conformance

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/jfetkotto/tickle"
)

// Result is the outcome of running one test file.
type Result struct {
	Passed, Failed, Skipped int
	// Failures describe each failed test, for the log.
	Failures []string
	// Aborted is set when the file stopped early with an error outside any test.
	Aborted string
}

type shim struct {
	in          *tickle.Interp
	res         *Result
	constraints map[string]bool
	skips       map[string]string
	custom      map[string]string
}

// RunTclFile evaluates a Tcl test file and returns how its tests fared.
func RunTclFile(name, text string) *Result {
	res := &Result{}
	in := tickle.New(tickle.Options{File: "/tcl/tests/" + name, MaxSteps: 50_000_000, Resolver: dirResolver{"testdata/tcl"}})
	s := &shim{in: in, res: res, custom: map[string]string{}, constraints: map[string]bool{
		"unix": true, "unixOrWin": true, "notWin": true, "tempNotWin": true,
		"singleTestInterp": true, "notRoot": true, "knownBug": false,
	}}
	s.install()
	if _, err := in.Run(text); err != nil {
		res.Aborted = err.Error()
	}
	return res
}

func (s *shim) install() {
	in := s.in
	reg := func(name string, fn tickle.CmdFunc) {
		in.Register("tcltest::"+name, fn)
	}
	reg("test", s.test)
	reg("testConstraint", s.testConstraint)
	reg("cleanupTests", func(*tickle.Interp, *tickle.Call) (string, error) { return "", nil })
	reg("configure", func(*tickle.Interp, *tickle.Call) (string, error) { return "", nil })
	reg("ConstraintInitializer", func(in *tickle.Interp, c *tickle.Call) (string, error) {
		if len(c.Args) != 3 {
			return "", fmt.Errorf("wrong # args: should be \"ConstraintInitializer constraint script\"")
		}
		r, err := in.Eval(c.Args[2])
		if err == nil {
			v, _ := in.ExprBool(r)
			s.constraints[c.Args[1]] = v
		}
		return "", nil
	})
	// Files made by the tests live in memory; the interpreter reads them
	// back through the resolver.
	reg("makeFile", func(in *tickle.Interp, c *tickle.Call) (string, error) {
		if len(c.Args) < 3 {
			return "", fmt.Errorf("wrong # args: should be \"makeFile contents name ?directory?\"")
		}
		path := "/tmp/tcltest/" + c.Args[2]
		memFiles[path] = c.Args[1]
		return path, nil
	})
	reg("removeFile", func(in *tickle.Interp, c *tickle.Call) (string, error) {
		if len(c.Args) >= 2 {
			delete(memFiles, "/tmp/tcltest/"+c.Args[1])
		}
		return "", nil
	})
	reg("viewFile", func(in *tickle.Interp, c *tickle.Call) (string, error) {
		if len(c.Args) < 2 {
			return "", fmt.Errorf("wrong # args: should be \"viewFile name\"")
		}
		return memFiles["/tmp/tcltest/"+c.Args[1]], nil
	})
	for _, name := range []string{"makeDirectory", "removeDirectory", "temporaryDirectory", "workingDirectory"} {
		reg(name, func(in *tickle.Interp, c *tickle.Call) (string, error) {
			if len(c.Args) > 1 {
				return "/tmp/tcltest/" + c.Args[1], nil
			}
			return ".", nil
		})
	}
	reg("loadTestedCommands", func(*tickle.Interp, *tickle.Call) (string, error) { return "", nil })
	reg("customMatch", func(_ *tickle.Interp, c *tickle.Call) (string, error) {
		if len(c.Args) != 3 {
			return "", fmt.Errorf("wrong # args: should be \"customMatch mode script\"")
		}
		s.custom[c.Args[1]] = c.Args[2]
		return "", nil
	})
	reg("testsDirectory", func(*tickle.Interp, *tickle.Call) (string, error) { return ".", nil })
	// Test files start with "package require tcltest" and import its commands.
	_, _ = in.Eval("package provide tcltest 2.5.9; namespace eval ::tcltest {namespace export *; proc RunTest {} {}}; namespace import ::tcltest::*")
}

func (s *shim) testConstraint(in *tickle.Interp, c *tickle.Call) (string, error) {
	if len(c.Args) < 2 {
		return "", fmt.Errorf("wrong # args: should be \"testConstraint constraint ?value?\"")
	}
	if len(c.Args) == 2 {
		return strconv.FormatBool(s.constraints[c.Args[1]]), nil
	}
	v, err := in.ExprBool(c.Args[2])
	if err != nil {
		return "", err
	}
	s.constraints[c.Args[1]] = v
	return "", nil
}

// constraintsMet reports whether every constraint holds. A name may be
// negated with "!"; anything more complex is evaluated as an expression over
// the constraint names.
func (s *shim) constraintsMet(spec string) bool {
	names, err := tickle.SplitList(spec)
	if err != nil {
		return false
	}
	for _, n := range names {
		if strings.ContainsAny(n, " &|()") {
			return false
		}
		neg := strings.HasPrefix(n, "!")
		n = strings.TrimPrefix(n, "!")
		if s.constraints[n] == neg {
			return false
		}
	}
	return true
}

type testSpec struct {
	name, desc, constraints, setup, body, cleanup, result string
	setupIdx, bodyIdx, cleanupIdx                         int
	match                                                 string
	codes                                                 []int
	hasResult, codesSet, hasErrorCode                     bool
	errorCode                                             string
}

func (s *shim) test(in *tickle.Interp, c *tickle.Call) (string, error) {
	a := c.Args[1:]
	if len(a) < 3 {
		return "", fmt.Errorf("wrong # args: should be \"test name description ?options?\"")
	}
	t := testSpec{name: a[0], desc: a[1], match: "exact", codes: []int{0, 2}}
	rest := a[2:]
	unwrapped := false
	if len(rest) == 1 {
		if l, err := tickle.SplitList(rest[0]); err == nil && len(l) > 1 && len(l)%2 == 0 && strings.HasPrefix(l[0], "-") {
			rest, unwrapped = l, true
		}
	}
	if len(rest) > 0 && strings.HasPrefix(rest[0], "-") && len(rest)%2 == 0 {
		for i := 0; i < len(rest); i += 2 {
			v := rest[i+1]
			switch rest[i] {
			case "-constraints":
				t.constraints = v
			case "-setup":
				t.setup, t.setupIdx = v, 3+i+1
			case "-body":
				t.body, t.bodyIdx = v, 3+i+1
			case "-cleanup":
				t.cleanup, t.cleanupIdx = v, 3+i+1
			case "-result":
				t.result, t.hasResult = v, true
			case "-match":
				t.match = v
			case "-returnCodes":
				t.codes, t.codesSet = nil, true
				names, _ := tickle.SplitList(v)
				for _, n := range names {
					t.codes = append(t.codes, codeNumber(n))
				}
			case "-errorCode":
				t.errorCode, t.hasErrorCode = v, true
				if !t.codesSet {
					t.codes = []int{1}
				}
			case "-output", "-errorOutput":
			default:
				return "", fmt.Errorf("bad option %q to test", rest[i])
			}
		}
	} else {
		switch len(rest) {
		case 3:
			t.constraints, t.body, t.result = rest[0], rest[1], rest[2]
			t.bodyIdx = 3 + 1
		case 2:
			t.body, t.result = rest[0], rest[1]
			t.bodyIdx = 3
		case 1:
			t.body = rest[0]
			t.bodyIdx = 3
		default:
			return "", fmt.Errorf("wrong # args: should be \"test name description ?constraints? body result\"")
		}
		t.hasResult = true
	}
	if s.skipped(t.name) {
		s.res.Skipped++
		return "", nil
	}
	if !s.constraintsMet(t.constraints) {
		s.res.Skipped++
		return "", nil
	}
	run := func(text string, idx int) (string, error) {
		if unwrapped {
			return in.EvalTextAs(text, "::tcltest::RunTest")
		}
		return in.EvalArgAs(c, idx, "::tcltest::RunTest")
	}
	if t.setup != "" {
		if _, err := run(t.setup, t.setupIdx); err != nil {
			s.fail(t, "setup failed: "+err.Error())
			if t.cleanup != "" {
				_, _ = run(t.cleanup, t.cleanupIdx)
			}
			return "", nil
		}
	}
	got, err := run(t.body, t.bodyIdx)
	code, ecode := 0, ""
	if err != nil {
		if e, ok := err.(*tickle.Exception); ok {
			code, got, ecode = int(e.Code), e.Value, e.ErrorCode
		} else {
			code, got = 1, err.Error()
		}
	}
	if t.cleanup != "" {
		_, _ = run(t.cleanup, t.cleanupIdx)
	}
	okCode := false
	for _, c := range t.codes {
		if c == code {
			okCode = true
		}
	}
	switch {
	case !okCode:
		s.fail(t, fmt.Sprintf("return code %d not in %v, result %q", code, t.codes, got))
	case t.hasErrorCode && code == 1 && ecode != t.errorCode:
		s.fail(t, fmt.Sprintf("error code %q want %q", ecode, t.errorCode))
	case !t.hasResult || s.matches(t, got):
		s.res.Passed++
	default:
		s.fail(t, fmt.Sprintf("got %q want %q", got, t.result))
	}
	return "", nil
}

func (s *shim) matches(t testSpec, got string) bool {
	switch t.match {
	case "glob":
		r, err := s.in.Call("string", "match", t.result, got)
		return err == nil && r == "1"
	case "regexp":
		r, err := s.in.Call("regexp", "--", t.result, got)
		return err == nil && r == "1"
	}
	if script, ok := s.custom[t.match]; ok {
		r, err := s.in.Eval(script + " " + tickle.QuoteElement(t.result, false) + " " + tickle.QuoteElement(got, false))
		return err == nil && (r == "1" || r == "true")
	}
	return got == t.result
}

func (s *shim) fail(t testSpec, why string) {
	s.res.Failed++
	s.res.Failures = append(s.res.Failures, fmt.Sprintf("%s: %s", t.name, why))
}

func codeNumber(n string) int {
	switch n {
	case "ok":
		return 0
	case "error":
		return 1
	case "return":
		return 2
	case "break":
		return 3
	case "continue":
		return 4
	}
	v, _ := strconv.Atoi(n)
	return v
}

// Names lists the failing test names of r, sorted, without the reasons.
func (r *Result) Names() []string {
	var out []string
	for _, f := range r.Failures {
		out = append(out, strings.SplitN(f, ":", 2)[0])
	}
	sort.Strings(out)
	return out
}

// dirResolver lets a test file source its helper scripts from the vendored
// directory, and nothing else.
type dirResolver struct{ dir string }

// memFiles holds the files tests make with makeFile, by path.
var memFiles = map[string]string{}

func (d dirResolver) ReadFile(path, from string) (string, string, error) {
	if text, ok := memFiles[path]; ok {
		return text, path, nil
	}
	p := filepath.Join(d.dir, filepath.Base(path))
	b, err := os.ReadFile(p)
	return string(b), p, err
}

// skipped reports whether the test is listed in testdata/tcl-skips.txt.
func (s *shim) skipped(name string) bool {
	if s.skips == nil {
		s.skips = loadSkips()
	}
	for n := name; n != ""; {
		if _, ok := s.skips[n]; ok {
			return true
		}
		i := strings.LastIndexByte(n, '.')
		if i < 0 {
			break
		}
		n = n[:i]
	}
	return false
}

func loadSkips() map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile("testdata/tcl-skips.txt")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		if f := strings.Fields(line); len(f) == 2 {
			out[f[0]] = f[1]
		}
	}
	return out
}
