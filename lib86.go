package tickle

import "embed"

// The procedures that Tcl 8.6 defines in its script library: unknown and the
// auto_* family at start-up, and the word-break and parray files on demand
// through auto_index, as an installed Tcl does.
//
//go:embed lib/unknown.tcl lib/auto.tcl lib/word.tcl lib/parray.tcl
var libFS embed.FS

// libAutoloads maps the commands Tcl loads on first use to the file that
// defines them.
var libAutoloads = map[string]string{
	"tcl_wordBreakAfter":      "word",
	"tcl_wordBreakBefore":     "word",
	"tcl_endOfWord":           "word",
	"tcl_startOfNextWord":     "word",
	"tcl_startOfPreviousWord": "word",
	"parray":                  "parray",
}

func registerLib(in *Interp) {
	for _, f := range []string{"unknown", "auto"} {
		src, _ := libFS.ReadFile("lib/" + f + ".tcl")
		if _, err := in.Eval(string(src)); err != nil {
			panic("library " + f + ": " + err.Error())
		}
	}
	// No tclIndex files exist here, so the index never has anything to load.
	in.Register("auto_load_index", func(in *Interp, c *Call) (string, error) {
		if err := checkArgs(c, 0, 0, "auto_load_index"); err != nil {
			return "", err
		}
		return "0", nil
	})
	in.Register("auto_reset", func(in *Interp, c *Call) (string, error) {
		if err := checkArgs(c, 0, 0, "auto_reset"); err != nil {
			return "", err
		}
		return "", nil
	})
	in.Register("auto_execok", func(in *Interp, c *Call) (string, error) {
		if err := checkArgs(c, 1, 1, "auto_execok name"); err != nil {
			return "", err
		}
		return "", nil
	})
	in.Register("tcl::tickle::loadlib", func(in *Interp, c *Call) (string, error) {
		if err := checkArgs(c, 1, 1, "name"); err != nil {
			return "", err
		}
		src, err := libFS.ReadFile("lib/" + c.Args[1] + ".tcl")
		if err != nil {
			return "", errorf("no library file %q", c.Args[1])
		}
		_, err = in.Eval(string(src))
		return "", err
	})
	for name, file := range libAutoloads {
		_ = in.SetVar("auto_index("+name+")", "::tcl::tickle::loadlib "+file)
	}
}
