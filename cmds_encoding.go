package tickle

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The encoding command converts between strings and byte sequences, where a
// byte sequence is a string whose characters are all at most U+00FF.

type codec struct {
	// encode appends the bytes of r; ok is false when r cannot be encoded.
	encode func(out []byte, r rune) ([]byte, bool)
	// decode reads one character from b, returning its size; size 0 means an
	// invalid sequence.
	decode func(b []byte) (rune, int)
	// repl is the byte sequence written for a character that cannot be encoded.
	repl []byte
}

var cp1252High = [32]rune{0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0x017D, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0x017E, 0x0178}

func wideCodec(unit int, big bool) *codec {
	put := func(out []byte, v uint32, n int) []byte {
		for i := 0; i < n; i++ {
			shift := uint(8 * i)
			if big {
				shift = uint(8 * (n - 1 - i))
			}
			out = append(out, byte(v>>shift))
		}
		return out
	}
	get := func(b []byte, n int) uint32 {
		var v uint32
		for i := 0; i < n; i++ {
			shift := uint(8 * i)
			if big {
				shift = uint(8 * (n - 1 - i))
			}
			v |= uint32(b[i]) << shift
		}
		return v
	}
	c := &codec{}
	if unit == 4 {
		c.encode = func(out []byte, r rune) ([]byte, bool) { return put(out, uint32(r), 4), true }
		c.decode = func(b []byte) (rune, int) {
			if len(b) < 4 {
				return 0, 0
			}
			v := get(b, 4)
			if v > utf8.MaxRune || (v >= 0xD800 && v < 0xE000) {
				return 0, 0
			}
			return rune(v), 4
		}
		c.repl = put(nil, 0xFFFD, 4)
		return c
	}
	c.encode = func(out []byte, r rune) ([]byte, bool) {
		if r >= 0x10000 {
			r -= 0x10000
			out = put(out, uint32(0xD800+(r>>10)), 2)
			return put(out, uint32(0xDC00+(r&0x3FF)), 2), true
		}
		return put(out, uint32(r), 2), true
	}
	c.decode = func(b []byte) (rune, int) {
		if len(b) < 2 {
			return 0, 0
		}
		v := get(b, 2)
		switch {
		case v >= 0xD800 && v < 0xDC00:
			if len(b) < 4 {
				return 0, 0
			}
			lo := get(b[2:], 2)
			if lo < 0xDC00 || lo >= 0xE000 {
				return 0, 0
			}
			return rune(0x10000 + (v-0xD800)<<10 + (lo - 0xDC00)), 4
		case v >= 0xDC00 && v < 0xE000:
			return 0, 0
		}
		return rune(v), 2
	}
	c.repl = put(nil, 0xFFFD, 2)
	return c
}

var codecs = map[string]*codec{
	"utf-8": {
		encode: func(out []byte, r rune) ([]byte, bool) { return utf8.AppendRune(out, r), true },
		decode: func(b []byte) (rune, int) {
			r, n := utf8.DecodeRune(b)
			if r == utf8.RuneError && n <= 1 {
				return 0, 0
			}
			return r, n
		},
		repl: []byte("\xef\xbf\xbd"),
	},
	"ascii": {
		encode: func(out []byte, r rune) ([]byte, bool) {
			if r > 0x7F {
				return out, false
			}
			return append(out, byte(r)), true
		},
		decode: func(b []byte) (rune, int) {
			if b[0] > 0x7F {
				return 0, 0
			}
			return rune(b[0]), 1
		},
		repl: []byte("?"),
	},
	"iso8859-1": {
		encode: func(out []byte, r rune) ([]byte, bool) {
			if r > 0xFF {
				return out, false
			}
			return append(out, byte(r)), true
		},
		decode: func(b []byte) (rune, int) { return rune(b[0]), 1 },
		repl:   []byte("?"),
	},
	"cp1252": {
		encode: func(out []byte, r rune) ([]byte, bool) {
			if r < 0x80 || (r >= 0xA0 && r <= 0xFF) {
				return append(out, byte(r)), true
			}
			for i, v := range cp1252High {
				if v == r && v != 0xFFFD {
					return append(out, byte(0x80+i)), true
				}
			}
			return out, false
		},
		decode: func(b []byte) (rune, int) {
			if b[0] >= 0x80 && b[0] < 0xA0 {
				if v := cp1252High[b[0]-0x80]; v != 0xFFFD {
					return v, 1
				}
				return 0, 0
			}
			return rune(b[0]), 1
		},
		repl: []byte("?"),
	},
	"utf-16le": wideCodec(2, false), "utf-16be": wideCodec(2, true),
	"utf-32le": wideCodec(4, false), "utf-32be": wideCodec(4, true),
}

var encodingAlias = map[string]string{
	"utf-16": "utf-16le", "utf-32": "utf-32le", "unicode": "utf-16le", "ucs-2le": "utf-16le", "ucs-2be": "utf-16be",
	"ucs-2": "utf-16le", "utf8": "utf-8", "latin1": "iso8859-1", "us-ascii": "ascii",
}

func lookupEncoding(name string) (*codec, bool) {
	if a, ok := encodingAlias[name]; ok {
		name = a
	}
	c, ok := codecs[name]
	return c, ok
}

func encodingNames() []string {
	set := map[string]bool{}
	for n := range codecs {
		set[n] = true
	}
	for n := range encodingAlias {
		if n != "utf8" && n != "latin1" && n != "us-ascii" {
			set[n] = true
		}
	}
	var out []string
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func unknownEncoding(name string) error {
	e := errorf("unknown encoding %q", name)
	e.ErrorCode = "TCL LOOKUP ENCODING " + name
	return e
}

var encodingSubs = []string{"convertfrom", "convertto", "dirs", "names", "profiles", "system"}

func cmdEncoding(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("encoding subcommand ?arg ...?")
	}
	sub, err := ensembleSub(c.Args[1], encodingSubs)
	if err != nil {
		return "", err
	}
	a := c.Args[2:]
	switch sub {
	case "names":
		if len(a) != 0 {
			return "", wrongArgs("encoding names")
		}
		return JoinList(encodingNames()), nil
	case "profiles":
		if len(a) != 0 {
			return "", wrongArgs("encoding profiles")
		}
		return "replace strict tcl8", nil
	case "dirs":
		if len(a) > 1 {
			return "", wrongArgs("encoding dirs ?dirList?")
		}
		return "", nil
	case "system":
		if len(a) > 1 {
			return "", wrongArgs("encoding system ?encoding?")
		}
		if len(a) == 1 {
			if _, ok := lookupEncoding(a[0]); !ok {
				return "", unknownEncoding(a[0])
			}
			in.sysEncoding = a[0]
			return "", nil
		}
		if in.sysEncoding == "" {
			return "utf-8", nil
		}
		return in.sysEncoding, nil
	}
	// convertto / convertfrom
	usage := "encoding " + sub + " ?-profile profile? ?-failindex var? ?encoding? data"
	profile, failVar, hasFail := "strict", "", false
	for len(a) > 2 || (len(a) == 2 && strings.HasPrefix(a[0], "-")) {
		switch {
		case strings.HasPrefix(a[0], "-") && len(a[0]) > 1 && strings.HasPrefix("-profile", a[0]) && len(a) >= 2:
			p, err := matchWord(a[1], []string{"replace", "strict", "tcl8"}, "profile", true)
			if err != nil {
				e := errorf("bad profile %q. Must be replace, strict, or tcl8.", a[1])
				e.ErrorCode = "TCL VALUE ENCODING PROFILE " + a[1]
				return "", e
			}
			profile, a = p, a[2:]
		case strings.HasPrefix(a[0], "-") && len(a[0]) > 1 && strings.HasPrefix("-failindex", a[0]) && len(a) >= 2:
			failVar, hasFail, a = a[1], true, a[2:]
		default:
			return "", wrongArgs(usage)
		}
	}
	name := in.sysEncoding
	if name == "" {
		name = "utf-8"
	}
	switch len(a) {
	case 1:
	case 2:
		name, a = a[0], a[1:]
	default:
		return "", wrongArgs(usage)
	}
	cd, ok := lookupEncoding(name)
	if !ok {
		return "", unknownEncoding(name)
	}
	data := a[0]
	var out string
	fail := -1
	if sub == "convertto" {
		var b []byte
		idx := 0
		for _, r := range data {
			nb, ok := cd.encode(b, r)
			if !ok {
				if profile == "strict" {
					fail = idx
					break
				}
				b = append(b, cd.repl...)
			} else {
				b = nb
			}
			idx++
		}
		out = bytesToString(b)
	} else {
		var b []byte
		for _, r := range data {
			b = append(b, byte(r))
		}
		var sb strings.Builder
		for i := 0; i < len(b); {
			r, n := cd.decode(b[i:])
			if n == 0 {
				switch profile {
				case "strict":
					fail = i
				case "replace":
					sb.WriteRune(0xFFFD)
					i++
					continue
				default: // tcl8: take the byte as a Latin-1 character
					sb.WriteRune(rune(b[i]))
					i++
					continue
				}
				break
			}
			sb.WriteRune(r)
			i += n
		}
		out = sb.String()
	}
	if fail >= 0 {
		if hasFail {
			if err := in.SetVar(failVar, strconv.Itoa(fail)); err != nil {
				return "", err
			}
			return out, nil
		}
		var msg string
		if sub == "convertto" {
			rs := []rune(data)
			msg = fmt.Sprintf("unexpected character at index %d: 'U+%06X'", fail, rs[fail])
			e := errorf("%s", msg)
			e.ErrorCode = "TCL ENCODING PROFILE_STRICT " + strconv.Itoa(fail)
			return "", e
		}
		msg = fmt.Sprintf("unexpected byte sequence starting at index %d: '\\x%02X'", fail, []rune(data)[fail]&0xFF)
		e := errorf("%s", msg)
		e.ErrorCode = "TCL ENCODING PROFILE_STRICT " + strconv.Itoa(fail)
		return "", e
	}
	if hasFail {
		if err := in.SetVar(failVar, "-1"); err != nil {
			return "", err
		}
	}
	return out, nil
}

func bytesToString(b []byte) string {
	rs := make([]rune, len(b))
	for i, x := range b {
		rs[i] = rune(x)
	}
	return string(rs)
}

func registerEncoding(in *Interp) { in.Register("encoding", cmdEncoding) }
