package tickle

import (
	"encoding/base64"
	"encoding/binary"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// Binary data in Tcl is a string whose characters are all in U+0000..U+00FF,
// one per byte.

func bytesOf(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		out = append(out, byte(r))
	}
	return out
}

func stringOf(b []byte) string {
	r := make([]rune, len(b))
	for i, x := range b {
		r[i] = rune(x)
	}
	return string(r)
}

func cmdBinary(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 2 {
		return "", wrongArgs("binary subcommand ?arg ...?")
	}
	subs := []string{"decode", "encode", "format", "scan"}
	sub, err := matchSub(c.Args[1], subs, "subcommand")
	if err != nil {
		return "", err
	}
	switch sub {
	case "format":
		return binaryFormat(c)
	case "scan":
		return binaryScan(in, c)
	case "encode":
		return binaryEncode(c)
	default:
		return binaryDecode(c)
	}
}

// matchSub resolves a unique abbreviation, as Tcl does for subcommands.
func matchSub(s string, subs []string, what string) (string, error) {
	var hits []string
	for _, x := range subs {
		if x == s {
			return x, nil
		}
		if strings.HasPrefix(x, s) && s != "" {
			hits = append(hits, x)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	list := strings.Join(subs[:len(subs)-1], ", ") + ", or " + subs[len(subs)-1]
	if len(hits) > 1 {
		e := errorf("unknown or ambiguous %s %q: must be %s", what, s, list)
		e.ErrorCode = "TCL LOOKUP SUBCOMMAND " + s
		return "", e
	}
	e := errorf("unknown or ambiguous %s %q: must be %s", what, s, list)
	e.ErrorCode = "TCL LOOKUP SUBCOMMAND " + s
	return "", e
}

// fmtItem is one parsed element of a binary format or scan string.
type fmtItem struct {
	c     byte
	count int  // -1 for "*"
	given bool // an explicit count was written
	u     bool // scan: unsigned
}

func parseBinFmt(f string, scan bool) ([]fmtItem, error) {
	var out []fmtItem
	for i := 0; i < len(f); {
		ch := f[i]
		i++
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' || ch == '\v' || ch == '\f' {
			continue
		}
		it := fmtItem{c: ch, count: 1}
		if scan && i < len(f) && f[i] == 'u' && strings.IndexByte("cstSiInwWmqQ", ch) >= 0 {
			it.u = true
			i++
		}
		if i < len(f) && f[i] == '*' {
			it.count, it.given = -1, true
			i++
		} else if i < len(f) && f[i] >= '0' && f[i] <= '9' {
			n := 0
			for i < len(f) && f[i] >= '0' && f[i] <= '9' {
				n = n*10 + int(f[i]-'0')
				if n > 1<<30 {
					n = 1 << 30
				}
				i++
			}
			it.count, it.given = n, true
		}
		out = append(out, it)
	}
	return out, nil
}

func badBinType(c byte) error {
	e := errorf("bad field specifier %q", string(c))
	e.ErrorCode = "TCL BINARY BADFIELD"
	return e
}

// intWidth gives the byte width and byte order of an integer field letter.
func intWidth(c byte) (int, binary.ByteOrder, bool) {
	switch c {
	case 'c':
		return 1, binary.LittleEndian, true
	case 's', 't':
		return 2, binary.LittleEndian, true
	case 'S':
		return 2, binary.BigEndian, true
	case 'i', 'n':
		return 4, binary.LittleEndian, true
	case 'I':
		return 4, binary.BigEndian, true
	case 'w', 'm':
		return 8, binary.LittleEndian, true
	case 'W':
		return 8, binary.BigEndian, true
	}
	return 0, nil, false
}

func floatWidth(c byte) (int, binary.ByteOrder, bool) {
	switch c {
	case 'f', 'r':
		return 4, binary.LittleEndian, true
	case 'R':
		return 4, binary.BigEndian, true
	case 'd', 'q':
		return 8, binary.LittleEndian, true
	case 'Q':
		return 8, binary.BigEndian, true
	}
	return 0, nil, false
}

func binaryFormat(c *Call) (string, error) {
	if len(c.Args) < 3 {
		return "", wrongArgs("binary format formatString ?arg ...?")
	}
	items, err := parseBinFmt(c.Args[2], false)
	if err != nil {
		return "", err
	}
	args := c.Args[3:]
	next := 0
	var out []byte
	wp := 0
	put := func(b ...byte) {
		for _, x := range b {
			if wp < len(out) {
				out[wp] = x
			} else {
				out = append(out, x)
			}
			wp++
		}
	}
	needArg := func() (string, error) {
		if next >= len(args) {
			e := errorf("not enough arguments for all format specifiers")
			e.ErrorCode = "TCL BINARY FORMAT"
			return "", e
		}
		a := args[next]
		next++
		return a, nil
	}
	for _, it := range items {
		switch it.c {
		case 'a', 'A', 'b', 'B', 'h', 'H':
			a, err := needArg()
			if err != nil {
				return "", err
			}
			if it.c == 'a' || it.c == 'A' {
				data := bytesOf(a)
				n := it.count
				if n < 0 {
					n = len(data)
				}
				pad := byte(0)
				if it.c == 'A' {
					pad = ' '
				}
				for i := 0; i < n; i++ {
					if i < len(data) {
						put(data[i])
					} else {
						put(pad)
					}
				}
				continue
			}
			n := it.count
			if n < 0 || n > len(a) {
				if n >= 0 && !it.given {
					n = 1
				}
				if n < 0 || n > len(a) {
					if n < 0 {
						n = len(a)
					} else {
						n = len(a)
					}
				}
			}
			digits := a[:n]
			switch it.c {
			case 'b', 'B':
				var cur byte
				for i := 0; i < len(digits); i++ {
					d := digits[i]
					if d != '0' && d != '1' {
						e := errorf("expected binary string but got %q instead", a)
						e.ErrorCode = "TCL BINARY FORMAT"
						return "", e
					}
					bit := d - '0'
					if it.c == 'b' {
						cur |= bit << (i % 8)
					} else {
						cur |= bit << (7 - i%8)
					}
					if i%8 == 7 {
						put(cur)
						cur = 0
					}
				}
				if len(digits)%8 != 0 {
					put(cur)
				}
			default:
				var cur byte
				for i := 0; i < len(digits); i++ {
					v, ok := hexNibble(digits[i])
					if !ok {
						e := errorf("expected hexadecimal string but got %q instead", a)
						e.ErrorCode = "TCL BINARY FORMAT"
						return "", e
					}
					if (it.c == 'h') == (i%2 == 0) {
						cur |= v
					} else {
						cur |= v << 4
					}
					if i%2 == 1 {
						put(cur)
						cur = 0
					}
				}
				if len(digits)%2 == 1 {
					put(cur)
				}
			}
		case 'c', 's', 'S', 't', 'i', 'I', 'n', 'w', 'W', 'm':
			w, order, _ := intWidth(it.c)
			var vals []string
			if it.count < 0 {
				// "*": all remaining list elements of the next argument.
				a, err := needArg()
				if err != nil {
					return "", err
				}
				vals, err = SplitList(a)
				if err != nil {
					return "", err
				}
			} else if it.count == 1 && !it.given {
				a, err := needArg()
				if err != nil {
					return "", err
				}
				vals = []string{a}
			} else {
				a, err := needArg()
				if err != nil {
					return "", err
				}
				l, err := SplitList(a)
				if err != nil {
					return "", err
				}
				if len(l) < it.count {
					e := errorf("number of elements in list does not match count")
					e.ErrorCode = "TCL BINARY FORMAT"
					return "", e
				}
				vals = l[:it.count]
			}
			for _, v := range vals {
				n, ok := parseNumber(v)
				if !ok || !n.isInt() {
					e := errorf("expected integer but got %q", v)
					e.ErrorCode = "TCL VALUE NUMBER"
					return "", e
				}
				var u uint64
				b := n.big()
				m := new(big.Int).Lsh(big.NewInt(1), 64)
				u = new(big.Int).Mod(b, m).Uint64()
				buf := make([]byte, 8)
				switch w {
				case 1:
					buf[0] = byte(u)
				case 2:
					order.PutUint16(buf, uint16(u))
				case 4:
					order.PutUint32(buf, uint32(u))
				default:
					order.PutUint64(buf, u)
				}
				put(buf[:w]...)
			}
		case 'f', 'r', 'R', 'd', 'q', 'Q':
			w, order, _ := floatWidth(it.c)
			var vals []string
			a, err := needArg()
			if err != nil {
				return "", err
			}
			if it.count < 0 || (it.given && it.count != 1) {
				l, err := SplitList(a)
				if err != nil {
					return "", err
				}
				if it.count >= 0 {
					if len(l) < it.count {
						e := errorf("number of elements in list does not match count")
						e.ErrorCode = "TCL BINARY FORMAT"
						return "", e
					}
					l = l[:it.count]
				}
				vals = l
			} else {
				vals = []string{a}
			}
			for _, v := range vals {
				n, ok := parseNumber(v)
				if !ok {
					e := errorf("expected floating-point number but got %q", v)
					e.ErrorCode = "TCL VALUE NUMBER"
					return "", e
				}
				f := n.float()
				buf := make([]byte, 8)
				if w == 4 {
					order.PutUint32(buf, math.Float32bits(float32(f)))
				} else {
					order.PutUint64(buf, math.Float64bits(f))
				}
				put(buf[:w]...)
			}
		case 'x':
			n := it.count
			if n < 0 {
				n = 0
			}
			put(make([]byte, n)...)
		case 'X':
			n := it.count
			if n < 0 || n > wp {
				n = wp
			}
			wp -= n
		case '@':
			if it.count < 0 {
				wp = len(out)
				continue
			}
			if it.count > len(out) {
				out = append(out, make([]byte, it.count-len(out))...)
			}
			wp = it.count
		default:
			return "", badBinType(it.c)
		}
	}
	return stringOf(out), nil
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func binaryScan(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 4 {
		return "", wrongArgs("binary scan value formatString ?varName ...?")
	}
	data := bytesOf(c.Args[2])
	items, err := parseBinFmt(c.Args[3], true)
	if err != nil {
		return "", err
	}
	vars := c.Args[4:]
	vi := 0
	pos := 0
	count := 0
	set := func(v string) error {
		if vi >= len(vars) {
			e := errorf("not enough arguments for all format specifiers")
			e.ErrorCode = "TCL BINARY FORMAT"
			return e
		}
		name := vars[vi]
		vi++
		count++
		return in.SetVar(name, v)
	}
	// Every specifier that stores a value needs a variable.
	need := 0
	for _, it := range items {
		if strings.IndexByte("xX@", it.c) < 0 {
			need++
		}
	}
	if need > len(vars) {
		e := errorf("not enough arguments for all format specifiers")
		e.ErrorCode = "TCL BINARY FORMAT"
		return "", e
	}
	for _, it := range items {
		rem := len(data) - pos
		switch it.c {
		case 'a', 'A':
			n := it.count
			if n < 0 {
				n = rem
			} else if n > rem {
				return strconv.Itoa(count), nil
			}
			s := data[pos : pos+n]
			pos += n
			if it.c == 'A' {
				e := len(s)
				for e > 0 && (s[e-1] == 0 || s[e-1] == ' ' || s[e-1] == '\t' || s[e-1] == '\n' || s[e-1] == '\r' || s[e-1] == '\v' || s[e-1] == '\f') {
					e--
				}
				s = s[:e]
			}
			if err := set(stringOf(s)); err != nil {
				return "", err
			}
		case 'b', 'B':
			n := it.count
			if n < 0 {
				n = rem * 8
			} else if n > rem*8 {
				return strconv.Itoa(count), nil
			}
			var sb strings.Builder
			for i := 0; i < n; i++ {
				by := data[pos+i/8]
				var bit byte
				if it.c == 'b' {
					bit = by >> (i % 8) & 1
				} else {
					bit = by >> (7 - i%8) & 1
				}
				sb.WriteByte('0' + bit)
			}
			pos += (n + 7) / 8
			if err := set(sb.String()); err != nil {
				return "", err
			}
		case 'h', 'H':
			n := it.count
			if n < 0 {
				n = rem * 2
			} else if n > rem*2 {
				return strconv.Itoa(count), nil
			}
			var sb strings.Builder
			for i := 0; i < n; i++ {
				by := data[pos+i/2]
				var v byte
				if (it.c == 'h') == (i%2 == 0) {
					v = by & 0xf
				} else {
					v = by >> 4
				}
				sb.WriteByte("0123456789abcdef"[v])
			}
			pos += (n + 1) / 2
			if err := set(sb.String()); err != nil {
				return "", err
			}
		case 'c', 's', 'S', 't', 'i', 'I', 'n', 'w', 'W', 'm':
			w, order, _ := intWidth(it.c)
			n := it.count
			single := n == 1 && !it.given
			if n < 0 {
				n = rem / w
			}
			if !single && !it.given {
				n = 1
			}
			if n*w > rem && (it.given && it.count >= 0 || single) {
				return strconv.Itoa(count), nil
			}
			var vals []string
			for i := 0; i < n; i++ {
				chunk := data[pos : pos+w]
				pos += w
				var u uint64
				switch w {
				case 1:
					u = uint64(chunk[0])
				case 2:
					u = uint64(order.Uint16(chunk))
				case 4:
					u = uint64(order.Uint32(chunk))
				default:
					u = order.Uint64(chunk)
				}
				var s string
				if it.u {
					s = strconv.FormatUint(u, 10)
				} else {
					switch w {
					case 1:
						s = strconv.FormatInt(int64(int8(u)), 10)
					case 2:
						s = strconv.FormatInt(int64(int16(u)), 10)
					case 4:
						s = strconv.FormatInt(int64(int32(u)), 10)
					default:
						s = strconv.FormatInt(int64(u), 10)
					}
				}
				vals = append(vals, s)
			}
			if single {
				if err := set(vals[0]); err != nil {
					return "", err
				}
			} else if err := set(JoinList(vals)); err != nil {
				return "", err
			}
		case 'f', 'r', 'R', 'd', 'q', 'Q':
			w, order, _ := floatWidth(it.c)
			n := it.count
			single := n == 1 && !it.given
			if n < 0 {
				n = rem / w
			}
			if n*w > rem {
				return strconv.Itoa(count), nil
			}
			var vals []string
			for i := 0; i < n; i++ {
				chunk := data[pos : pos+w]
				pos += w
				var f float64
				if w == 4 {
					f = float64(math.Float32frombits(order.Uint32(chunk)))
				} else {
					f = math.Float64frombits(order.Uint64(chunk))
				}
				vals = append(vals, FormatFloat(f))
			}
			if single {
				if err := set(vals[0]); err != nil {
					return "", err
				}
			} else if err := set(JoinList(vals)); err != nil {
				return "", err
			}
		case 'x':
			n := it.count
			if n < 0 || n > rem {
				n = rem
			}
			pos += n
		case 'X':
			n := it.count
			if n < 0 || n > pos {
				n = pos
			}
			pos -= n
		case '@':
			if it.count < 0 {
				pos = len(data)
			} else if it.count > len(data) {
				return strconv.Itoa(count), nil
			} else {
				pos = it.count
			}
		default:
			return "", badBinType(it.c)
		}
	}
	return strconv.Itoa(count), nil
}

func binaryEncode(c *Call) (string, error) {
	return binaryCodec(c, true)
}

func binaryDecode(c *Call) (string, error) {
	return binaryCodec(c, false)
}

func binaryCodec(c *Call, enc bool) (string, error) {
	verb := "decode"
	if enc {
		verb = "encode"
	}
	usage := "binary " + verb + " format ?-option value ...? data"
	if len(c.Args) < 4 {
		return "", wrongArgs(usage)
	}
	kind, err := matchSub(c.Args[2], []string{"base64", "hex", "uuencode"}, "subcommand")
	if err != nil {
		e := err.(*Exception)
		e.Value = strings.Replace(e.Value, "unknown or ambiguous", "unknown", 1)
		return "", e
	}
	data := c.Args[len(c.Args)-1]
	maxlen, wrap, strict := 0, "\n", false
	opts := c.Args[3 : len(c.Args)-1]
	for i := 0; i < len(opts); i++ {
		o := opts[i]
		allowed := []string{"-maxlen", "-wrapchar"}
		if !enc {
			allowed = []string{"-strict"}
		}
		if kind == "hex" {
			allowed = nil
			if !enc {
				allowed = []string{"-strict"}
			}
		}
		if !enc && kind == "uuencode" {
			allowed = []string{"-strict"}
		}
		if kind == "hex" && enc {
			allowed = nil
		}
		m := ""
		for _, a := range allowed {
			if strings.HasPrefix(a, o) && len(o) > 1 {
				m = a
			}
		}
		if m == "" {
			e := errorf("bad option %q: must be %s", o, joinOr(allowed))
			e.ErrorCode = "TCL LOOKUP INDEX option"
			return "", e
		}
		if m == "-strict" {
			strict = true
			continue
		}
		if i+1 >= len(opts) {
			return "", errorf("missing value for option %q", m)
		}
		i++
		switch m {
		case "-maxlen":
			n, err := strconv.Atoi(opts[i])
			if err != nil || n < 0 {
				e := errorf("expected integer but got %q", opts[i])
				return "", e
			}
			maxlen = n
		case "-wrapchar":
			wrap = opts[i]
		}
	}
	raw := bytesOf(data)
	if enc {
		switch kind {
		case "hex":
			const hx = "0123456789abcdef"
			var sb strings.Builder
			for _, b := range raw {
				sb.WriteByte(hx[b>>4])
				sb.WriteByte(hx[b&15])
			}
			return sb.String(), nil
		case "base64":
			s := base64.StdEncoding.EncodeToString(raw)
			return wrapText(s, maxlen, wrap), nil
		default:
			return uuEncode(raw, maxlen, wrap), nil
		}
	}
	switch kind {
	case "hex":
		var out []byte
		var cur byte
		half := false
		for i := 0; i < len(raw); i++ {
			ch := raw[i]
			if isSpaceByte(ch) && !strict {
				continue
			}
			v, ok := hexNibble(ch)
			if !ok {
				if strict {
					e := errorf("invalid hexadecimal digit %q (U+%06X) at position %d", string(rune(ch)), ch, i)
					e.ErrorCode = "TCL BINARY DECODE INVALID"
					return "", e
				}
				continue
			}
			if half {
				out = append(out, cur<<4|v)
				half = false
			} else {
				cur = v
				half = true
			}
		}
		if half && strict {
			e := errorf("truncated hexadecimal data")
			e.ErrorCode = "TCL BINARY DECODE TRUNCATED"
			return "", e
		}
		return stringOf(out), nil
	case "base64":
		return decodeBase64(raw, strict)
	default:
		return uuDecode(raw, strict)
	}
}

func joinOr(l []string) string {
	switch len(l) {
	case 0:
		return ""
	case 1:
		return l[0]
	case 2:
		return l[0] + " or " + l[1]
	}
	return strings.Join(l[:len(l)-1], ", ") + ", or " + l[len(l)-1]
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

func wrapText(s string, maxlen int, wrap string) string {
	if maxlen <= 0 || len(s) <= maxlen {
		return s
	}
	var sb strings.Builder
	for i := 0; i < len(s); i += maxlen {
		if i > 0 {
			sb.WriteString(wrap)
		}
		e := i + maxlen
		if e > len(s) {
			e = len(s)
		}
		sb.WriteString(s[i:e])
	}
	return sb.String()
}

func decodeBase64(raw []byte, strict bool) (string, error) {
	var out []byte
	var acc uint32
	bits := 0
	pad := 0
	for i, ch := range raw {
		if ch == '=' {
			pad++
			continue
		}
		if pad > 0 && strict {
			e := errorf("invalid base64 character %q (U+%06X) at position %d", string(rune(ch)), ch, i)
			e.ErrorCode = "TCL BINARY DECODE INVALID"
			return "", e
		}
		v := strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", ch)
		if v < 0 {
			if isSpaceByte(ch) || !strict {
				continue
			}
			e := errorf("invalid base64 character %q (U+%06X) at position %d", string(rune(ch)), ch, i)
			e.ErrorCode = "TCL BINARY DECODE INVALID"
			return "", e
		}
		acc = acc<<6 | uint32(v)
		bits += 6
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(acc>>uint(bits)))
			acc &= 1<<uint(bits) - 1
		}
	}
	return stringOf(out), nil
}

func uuEncode(raw []byte, maxlen int, wrap string) string {
	line := 45
	if maxlen > 0 {
		line = maxlen / 4 * 3
		if line > 45 {
			line = 45
		}
		if line < 3 {
			line = 3
		}
	}
	enc := func(v byte) byte {
		if v == 0 {
			return '`'
		}
		return v + ' '
	}
	var sb strings.Builder
	for i := 0; i < len(raw); i += line {
		e := i + line
		if e > len(raw) {
			e = len(raw)
		}
		chunk := raw[i:e]
		sb.WriteByte(enc(byte(len(chunk))))
		for j := 0; j < len(chunk); j += 3 {
			var t [3]byte
			copy(t[:], chunk[j:])
			sb.WriteByte(enc(t[0] >> 2))
			sb.WriteByte(enc((t[0]<<4 | t[1]>>4) & 63))
			sb.WriteByte(enc((t[1]<<2 | t[2]>>6) & 63))
			sb.WriteByte(enc(t[2] & 63))
		}
		sb.WriteString(wrap)
	}
	return sb.String()
}

func uuDecode(raw []byte, strict bool) (string, error) {
	var out []byte
	for _, ln := range strings.Split(string(raw), "\n") {
		ln = strings.TrimRight(ln, "\r")
		if ln == "" {
			continue
		}
		n := int((ln[0] - ' ') & 63)
		body := []byte(ln[1:])
		var chunk []byte
		for j := 0; j+3 < len(body)+0 && j < len(body); j += 4 {
			var q [4]byte
			for k := 0; k < 4 && j+k < len(body); k++ {
				q[k] = (body[j+k] - ' ') & 63
			}
			chunk = append(chunk, q[0]<<2|q[1]>>4, q[1]<<4|q[2]>>2, q[2]<<6|q[3])
		}
		if n > len(chunk) {
			n = len(chunk)
		}
		out = append(out, chunk[:n]...)
	}
	return stringOf(out), nil
}
