package tickle

import (
	"sort"
	"strconv"
	"strings"
)

// The package command: version arithmetic is complete; require finds only
// packages the script or host provided, since the sandbox loads no files.

type pkgState struct {
	provided map[string]string
	ifneeded map[string]map[string]string
}

var packageSubs = []string{"forget", "ifneeded", "names", "prefer", "present", "provide", "require",
	"unknown", "vcompare", "versions", "vsatisfies"}

func (in *Interp) pkgs() *pkgState {
	if in.pkg == nil {
		in.pkg = &pkgState{provided: map[string]string{"Tcl": "9.1", "tcl::oo": "1.3.1"}, ifneeded: map[string]map[string]string{"tcl::oo": {"1.3.1": "package provide tcl::oo 1.3.1"}}}
	}
	return in.pkg
}

// parseVersion splits a version into its numeric parts; ok is false when it
// is not a valid version (digits separated by single dots).
func parseVersion(v string) ([]int, bool) {
	if v == "" {
		return nil, false
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil || p == "" || p[0] == '+' || p[0] == '-' {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

func compareVersions(a, b []int) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func badVersion(v string) error {
	e := errorf("expected version number but got %q", v)
	e.ErrorCode = "TCL VALUE VERSION"
	return e
}

// versionSatisfies checks a version against a requirement: "min", "min-",
// "min-max", or "min-max" where max is exclusive.
func versionSatisfies(version, req string) (bool, error) {
	v, ok := parseVersion(version)
	if !ok {
		return false, badVersion(version)
	}
	lo, hi, dash := req, "", false
	if i := strings.IndexByte(req, '-'); i >= 0 {
		lo, hi, dash = req[:i], req[i+1:], true
	}
	l, ok := parseVersion(lo)
	if !ok {
		return false, badVersion(req)
	}
	if compareVersions(v, l) < 0 {
		return false, nil
	}
	if !dash {
		// A bare minimum accepts the same major version only.
		return len(v) > 0 && len(l) > 0 && v[0] == l[0], nil
	}
	if hi == "" {
		return true, nil
	}
	h, ok := parseVersion(hi)
	if !ok {
		return false, badVersion(req)
	}
	return compareVersions(v, h) < 0, nil
}

func cmdPackage(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("package option ?arg ...?")
	}
	sub, err := matchWord(c.Args[1], packageSubs, "option", true)
	if err != nil {
		return "", err
	}
	a := c.Args[2:]
	st := in.pkgs()
	use := func(min, max int, usage string) error {
		if len(a) < min || (max >= 0 && len(a) > max) {
			return wrongArgs("package " + sub + " " + usage)
		}
		return nil
	}
	switch sub {
	case "vcompare":
		if err := use(2, 2, "version1 version2"); err != nil {
			return "", err
		}
		x, ok := parseVersion(a[0])
		if !ok {
			return "", badVersion(a[0])
		}
		y, ok := parseVersion(a[1])
		if !ok {
			return "", badVersion(a[1])
		}
		return strconv.Itoa(compareVersions(x, y)), nil
	case "vsatisfies":
		if err := use(2, -1, "version requirement ..."); err != nil {
			return "", err
		}
		for _, r := range a[1:] {
			ok, err := versionSatisfies(a[0], r)
			if err != nil {
				return "", err
			}
			if ok {
				return "1", nil
			}
		}
		return "0", nil
	case "provide":
		if err := use(1, 2, "package ?version?"); err != nil {
			return "", err
		}
		if len(a) == 1 {
			return st.provided[a[0]], nil
		}
		if _, ok := parseVersion(a[1]); !ok {
			return "", badVersion(a[1])
		}
		if cur, ok := st.provided[a[0]]; ok && cur != a[1] {
			return "", errorf("conflicting versions provided for package %q: %s, then %s", a[0], cur, a[1])
		}
		st.provided[a[0]] = a[1]
		return "", nil
	case "present", "require":
		if err := use(1, -1, "?-exact? package ?requirement ...?"); err != nil {
			return "", err
		}
		exact := false
		if a[0] == "-exact" {
			exact, a = true, a[1:]
			if len(a) < 2 {
				return "", wrongArgs("package " + sub + " ?-exact? package version")
			}
		}
		if len(a) == 0 {
			return "", wrongArgs("package " + sub + " ?-exact? package ?requirement ...?")
		}
		name, reqs := a[0], a[1:]
		if exact {
			reqs = []string{reqs[0] + "-" + reqs[0]}
		}
		check := func(v string) (bool, error) {
			if len(reqs) == 0 {
				return true, nil
			}
			for _, r := range reqs {
				ok, err := versionSatisfies(v, r)
				if err != nil {
					return false, err
				}
				if ok {
					return true, nil
				}
			}
			return false, nil
		}
		if v, ok := st.provided[name]; ok {
			okv, err := check(v)
			if err != nil {
				return "", err
			}
			if okv {
				return v, nil
			}
			return "", errorf("version conflict for package %q: have %s, need %s", name, v, strings.Join(reqs, " "))
		}
		if vs := st.ifneeded[name]; sub == "require" && len(vs) > 0 {
			var versions []string
			for v := range vs {
				versions = append(versions, v)
			}
			sort.Slice(versions, func(i, j int) bool {
				x, _ := parseVersion(versions[i])
				y, _ := parseVersion(versions[j])
				return compareVersions(x, y) > 0
			})
			for _, v := range versions {
				if okv, _ := check(v); okv {
					if _, err := in.Eval(vs[v]); err != nil {
						return "", err
					}
					if got, ok := st.provided[name]; ok {
						return got, nil
					}
					return v, nil
				}
			}
		}
		if sub == "present" {
			e := errorf("package %s not present", name)
			e.ErrorCode = "TCL PACKAGE NOT_PRESENT"
			return "", e
		}
		msg := "can't find package " + name
		if len(reqs) > 0 {
			msg += " " + strings.Join(reqs, " ")
		}
		e := errorf("%s", msg)
		e.ErrorCode = "TCL PACKAGE UNFOUND"
		return "", e
	case "ifneeded":
		if err := use(2, 3, "package version ?script?"); err != nil {
			return "", err
		}
		if _, ok := parseVersion(a[1]); !ok {
			return "", badVersion(a[1])
		}
		if len(a) == 2 {
			return st.ifneeded[a[0]][a[1]], nil
		}
		if st.ifneeded[a[0]] == nil {
			st.ifneeded[a[0]] = map[string]string{}
		}
		st.ifneeded[a[0]][a[1]] = a[2]
		return "", nil
	case "names":
		if err := use(0, 0, ""); err != nil {
			return "", err
		}
		seen := map[string]bool{}
		for n := range st.provided {
			seen[n] = true
		}
		for n := range st.ifneeded {
			seen[n] = true
		}
		var out []string
		for n := range seen {
			out = append(out, n)
		}
		sort.Strings(out)
		return JoinList(out), nil
	case "versions":
		if err := use(1, 1, "package"); err != nil {
			return "", err
		}
		var out []string
		for v := range st.ifneeded[a[0]] {
			out = append(out, v)
		}
		sort.Strings(out)
		return JoinList(out), nil
	case "forget":
		for _, n := range a {
			delete(st.provided, n)
			delete(st.ifneeded, n)
		}
		return "", nil
	case "prefer":
		if err := use(0, 1, "?latest|stable?"); err != nil {
			return "", err
		}
		return "stable", nil
	case "unknown":
		return "", nil
	}
	return "", nil
}
