package conformance

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// baseline maps a test file to the number of tests that must pass. The count
// only goes up: a regression fails the test, and an improvement is recorded
// here on purpose, with the baseline lines' reasons kept current.
func loadBaseline(t *testing.T, path string) map[string]int {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]int{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			t.Fatalf("bad baseline line %q", sc.Text())
		}
		n, err := strconv.Atoi(fields[1])
		if err != nil {
			t.Fatalf("bad baseline line %q", sc.Text())
		}
		out[fields[0]] = n
	}
	return out
}

func TestTclSuite(t *testing.T) {
	files, _ := filepath.Glob("testdata/tcl/*.test")
	if len(files) == 0 {
		t.Skip("no Tcl test files")
	}
	base := loadBaseline(t, "testdata/tcl-baseline.txt")
	totalPass, totalFail := 0, 0
	for _, f := range files {
		name := filepath.Base(f)
		if only := os.Getenv("TCL_FILE"); only != "" && name != only {
			continue // development aid: TCL_FILE=scan.test go test -run TestTclSuite
		}
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		res := RunTclFile(name, string(text))
		totalPass += res.Passed
		totalFail += res.Failed
		t.Logf("%-16s pass %4d fail %4d skip %4d %s", name, res.Passed, res.Failed, res.Skipped, abortNote(res))
		if testing.Verbose() {
			for _, fl := range res.Failures {
				t.Logf("    FAIL %s", fl)
			}
		}
		want, ok := base[name]
		if !ok {
			t.Errorf("%s has no baseline entry (it passes %d)", name, res.Passed)
			continue
		}
		if res.Passed < want {
			t.Errorf("%s: %d passed, baseline requires %d", name, res.Passed, want)
		}
		if res.Passed > want {
			t.Logf("%s: %d passed, baseline is %d: raise it", name, res.Passed, want)
		}
	}
	t.Logf("total pass %d fail %d", totalPass, totalFail)
}

func abortNote(r *Result) string {
	if r.Aborted == "" {
		return ""
	}
	a := strings.ReplaceAll(r.Aborted, "\n", " ")
	if len(a) > 90 {
		a = a[:90]
	}
	return "ABORTED: " + a
}
