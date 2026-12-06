package tickle

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode"
)

// scan flags, after Tcl's tclScan.c.
const (
	scSuppress = 1 << iota
	scWidth
	scLonger
	scBig
	scUnsigned
)

// scanSpec is one conversion of a scan format.
type scanSpec struct {
	flags int
	width int
	conv  rune
	index int // 1-based argument index for %n$, else 0
}

// scanValidate checks a scan format against the number of variables and
// returns the number of values it produces.
func scanValidate(format []rune, numVars int) (int, error) {
	gotXpg, gotSeq := false, false
	objIndex, xpgSize := 0, 0
	var nassign []int
	grow := func(n int) {
		for len(nassign) < n {
			nassign = append(nassign, 0)
		}
	}
	badIndex := func() error {
		if gotXpg {
			return errorf("\"%%n$\" argument index out of range")
		}
		return errorf("different numbers of variable names and field specifiers")
	}
	mixed := errorf("cannot mix \"%%\" and \"%%n$\" conversion specifiers")
	i := 0
	next := func() rune {
		if i >= len(format) {
			i++
			return 0
		}
		r := format[i]
		i++
		return r
	}
	for i < len(format) {
		ch := next()
		if ch != '%' {
			continue
		}
		flags := 0
		ch = next()
		if ch == '%' {
			continue
		}
		if ch == '*' {
			flags |= scSuppress
			ch = next()
		} else {
			if ch >= '0' && ch <= '9' {
				j := i - 1
				k := j
				for k < len(format) && format[k] >= '0' && format[k] <= '9' {
					k++
				}
				if k < len(format) && format[k] == '$' {
					v, _ := strconv.Atoi(string(format[j:k]))
					i = k + 1
					ch = next()
					gotXpg = true
					if gotSeq {
						return 0, mixed
					}
					objIndex = v - 1
					if objIndex < 0 || v > math.MaxInt32 || (numVars > 0 && objIndex >= numVars) {
						return 0, badIndex()
					}
					if numVars == 0 && v > xpgSize {
						xpgSize = v
					}
					goto xpgDone
				}
			}
			gotSeq = true
			if gotXpg {
				return 0, mixed
			}
		}
	xpgDone:
		if ch >= '0' && ch <= '9' {
			for ch >= '0' && ch <= '9' {
				ch = next()
			}
			flags |= scWidth
		}
		switch ch {
		case 'h':
			ch = next()
		case 'l':
			if i < len(format) && format[i] == 'l' {
				i++
				flags |= scBig
			} else {
				flags |= scLonger
			}
			ch = next()
		case 'L':
			flags |= scBig
			ch = next()
		case 'j', 'q', 'z', 't':
			flags |= scLonger
			ch = next()
		}
		if flags&scSuppress == 0 && numVars > 0 && objIndex >= numVars {
			return 0, badIndex()
		}
		switch ch {
		case 'n', 'd', 'i', 'o', 'x', 'X', 'b', 'u', 'f', 'e', 'E', 'g', 'G':
		case 'c':
			if flags&scWidth != 0 {
				return 0, errorf("field width may not be specified in %%c conversion")
			}
			fallthrough
		case 's':
			if flags&(scLonger|scBig) != 0 {
				return 0, errorf("field size modifier may not be specified in %%%c conversion", ch)
			}
		case '[':
			if i < len(format) && format[i] == '^' {
				i++
			}
			if i < len(format) && format[i] == ']' {
				i++
			}
			for i < len(format) && format[i] != ']' {
				i++
			}
			if i >= len(format) {
				return 0, errorf("unmatched [ in format string")
			}
			i++
		default:
			return 0, errorf("bad scan conversion character \"%c\"", ch)
		}
		if flags&scSuppress == 0 {
			grow(objIndex + 1)
			nassign[objIndex]++
			objIndex++
		}
	}
	total := numVars
	if total == 0 {
		if xpgSize > 0 {
			total = xpgSize
		} else {
			total = objIndex
		}
	}
	grow(total)
	for k := 0; k < total; k++ {
		if nassign[k] > 1 {
			return 0, errorf("variable is assigned by multiple \"%%n$\" conversion specifiers")
		}
		if xpgSize == 0 && nassign[k] == 0 {
			return 0, errorf("variable is not assigned by any conversion specifiers")
		}
	}
	return total, nil
}

// scanCharSet reads a [set] conversion from format at i (just after '[').
func scanCharSet(format []rune, i int) (func(rune) bool, int) {
	neg := false
	if i < len(format) && format[i] == '^' {
		neg = true
		i++
	}
	var set []rune
	if i < len(format) && format[i] == ']' {
		set = append(set, ']')
		i++
	}
	for i < len(format) && format[i] != ']' {
		set = append(set, format[i])
		i++
	}
	i++
	match := func(r rune) bool {
		for k := 0; k < len(set); k++ {
			if k+2 < len(set) && set[k+1] == '-' {
				lo, hi := set[k], set[k+2]
				if lo > hi {
					lo, hi = hi, lo
				}
				if r >= lo && r <= hi {
					return true
				}
				k += 2
			} else if set[k] == r {
				return true
			}
		}
		return false
	}
	return func(r rune) bool { return match(r) != neg }, i
}

var (
	i31 = big.NewInt(1 << 31)
	i32 = big.NewInt(1 << 32)
	i63 = new(big.Int).Lsh(big.NewInt(1), 63)
	i64 = new(big.Int).Lsh(big.NewInt(1), 64)
)

// scanClamp narrows a scanned integer to the size of its conversion the way
// Tcl does, and returns it as text.
func scanClamp(v *big.Int, flags int) (string, error) {
	if flags&scBig != 0 {
		if flags&scUnsigned != 0 && v.Sign() < 0 {
			return "", errorf("unsigned bignum scans are invalid")
		}
		return v.String(), nil
	}
	var r *big.Int
	if flags&scLonger != 0 {
		switch {
		case v.Cmp(new(big.Int).Sub(i63, big.NewInt(1))) > 0:
			r = new(big.Int).Sub(i63, big.NewInt(1))
		case v.Cmp(new(big.Int).Neg(i63)) < 0:
			r = new(big.Int).Neg(i63)
		default:
			r = v
		}
	} else {
		maxI := big.NewInt(math.MaxInt32)
		minI := big.NewInt(math.MinInt32)
		switch {
		case v.Cmp(minI) >= 0 && v.Cmp(maxI) <= 0:
			r = v
		case v.Sign() > 0 && v.Cmp(i32) < 0:
			r = new(big.Int).Sub(v, i32)
		case v.Sign() > 0 && v.Cmp(i63) >= 0 && v.Cmp(i64) < 0:
			w := new(big.Int).Sub(v, i64)
			if w.Cmp(minI) >= 0 && w.Cmp(maxI) <= 0 {
				r = w
			} else {
				r = maxI
			}
		case v.Sign() > 0:
			r = maxI
		default:
			r = minI
		}
	}
	if flags&scUnsigned != 0 && r.Sign() < 0 {
		r = new(big.Int).Add(r, i64)
	}
	return r.String(), nil
}

func cmdScan(in *Interp, c *Call) (string, error) {
	if len(c.Args) < 3 {
		return "", wrongArgs("scan string format ?varName ...?")
	}
	str := []rune(c.Args[1])
	format := []rune(c.Args[2])
	vars := c.Args[3:]
	total, err := scanValidate(format, len(vars))
	if err != nil {
		return "", err
	}
	objs := make([]string, total)
	set := make([]bool, total)
	objIndex, nconv := 0, 0
	underflow := false
	pos := 0
	store := func(flags int, v string) {
		if flags&scSuppress == 0 && objIndex < total {
			objs[objIndex], set[objIndex] = v, true
			objIndex++
		}
	}
	fi := 0
scan:
	for fi < len(format) {
		ch := format[fi]
		fi++
		if unicode.IsSpace(ch) {
			for pos < len(str) && unicode.IsSpace(str[pos]) {
				pos++
			}
			continue
		}
		literal := func() bool {
			if pos >= len(str) {
				underflow = true
				return false
			}
			sch := str[pos]
			pos++
			return sch == ch
		}
		if ch != '%' {
			if !literal() {
				break scan
			}
			continue
		}
		ch = nextRune(format, &fi)
		if ch == '%' {
			if !literal() {
				break scan
			}
			continue
		}
		flags := 0
		if ch == '*' {
			flags |= scSuppress
			ch = nextRune(format, &fi)
		} else if ch >= '0' && ch <= '9' {
			k := fi - 1
			for k < len(format) && format[k] >= '0' && format[k] <= '9' {
				k++
			}
			if k < len(format) && format[k] == '$' {
				v, _ := strconv.Atoi(string(format[fi-1 : k]))
				objIndex = v - 1
				fi = k + 1
				ch = nextRune(format, &fi)
			}
		}
		width := 0
		if ch >= '0' && ch <= '9' {
			fi--
			for fi < len(format) && format[fi] >= '0' && format[fi] <= '9' {
				width = width*10 + int(format[fi]-'0')
				fi++
			}
			ch = nextRune(format, &fi)
		}
		switch ch {
		case 'h':
			ch = nextRune(format, &fi)
		case 'l':
			if fi < len(format) && format[fi] == 'l' {
				fi++
				flags |= scBig
			} else {
				flags |= scLonger
			}
			ch = nextRune(format, &fi)
		case 'L':
			flags |= scBig
			ch = nextRune(format, &fi)
		case 'j', 'q', 'z', 't':
			flags |= scLonger
			ch = nextRune(format, &fi)
		}
		op, base, noskip := ch, 10, false
		switch ch {
		case 'n':
			store(flags, strconv.Itoa(pos))
			nconv++
			continue
		case 'd':
			op = 'i'
		case 'i':
			op, base = 'i', 0
		case 'o':
			op, base = 'i', 8
		case 'x', 'X':
			op, base = 'i', 16
		case 'b':
			op, base = 'i', 2
		case 'u':
			op, flags = 'i', flags|scUnsigned
		case 'f', 'e', 'E', 'g', 'G':
			op = 'f'
		case 'c', '[':
			noskip = true
		}
		if pos >= len(str) {
			underflow = true
			break scan
		}
		if !noskip {
			for pos < len(str) && unicode.IsSpace(str[pos]) {
				pos++
			}
			if pos >= len(str) {
				underflow = true
				break scan
			}
		}
		limit := func() int {
			if width > 0 && pos+width < len(str) {
				return pos + width
			}
			return len(str)
		}
		switch op {
		case 's':
			end := pos
			for e := limit(); end < e && !unicode.IsSpace(str[end]); end++ {
			}
			store(flags, string(str[pos:end]))
			pos = end
		case '[':
			match, ni := scanCharSet(format, fi)
			fi = ni
			end := pos
			for e := limit(); end < e && match(str[end]); end++ {
			}
			if end == pos {
				break scan
			}
			store(flags, string(str[pos:end]))
			pos = end
		case 'c':
			store(flags, strconv.Itoa(int(str[pos])))
			pos++
		case 'i':
			e := limit()
			var buf []rune
			const signok, nodigits, nozero, xok, bok = 1, 2, 4, 8, 16
			sf := signok | nodigits | nozero
			for pos < e {
				r := str[pos]
				add := false
				switch {
				case r == '0':
					if base == 16 {
						sf |= xok
					}
					if base == 2 {
						sf |= bok
					}
					if base == 0 {
						base = 8
						sf |= xok
					}
					if sf&nozero != 0 {
						sf &^= signok | nodigits | nozero
					} else {
						sf &^= signok | xok | bok | nodigits
					}
					add = true
				case r >= '1' && r <= '7':
					if base == 0 {
						base = 10
					}
					if base == 2 && r > '1' {
						break
					}
					sf &^= signok | xok | bok | nodigits
					add = true
				case r == '8' || r == '9':
					if base == 0 {
						base = 10
					}
					if base <= 8 {
						break
					}
					sf &^= signok | xok | bok | nodigits
					add = true
				case (r == 'b' || r == 'B') && sf&bok != 0:
					if len(buf) == 1 {
						base = 2
						sf &^= bok
						add = true
					}
				case (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
					if base <= 10 {
						break
					}
					sf &^= signok | xok | bok | nodigits
					add = true
				case r == '+' || r == '-':
					if sf&signok != 0 {
						sf &^= signok
						add = true
					}
				case r == 'x' || r == 'X':
					if sf&xok != 0 && len(buf) == 1 {
						base = 16
						sf &^= xok
						add = true
					}
				case r == 'b' || r == 'B':
					if sf&bok != 0 && len(buf) == 1 {
						base = 2
						sf &^= bok
						add = true
					}
				}
				if !add {
					break
				}
				buf = append(buf, r)
				pos++
			}
			if sf&nodigits != 0 {
				if pos >= len(str) {
					underflow = true
				}
				break scan
			}
			if l := buf[len(buf)-1]; l == 'x' || l == 'X' || l == 'b' || l == 'B' {
				if base != 16 || l == 'x' || l == 'X' {
					buf = buf[:len(buf)-1]
					pos--
				}
			}
			text := string(buf)
			neg := false
			if text[0] == '+' || text[0] == '-' {
				neg = text[0] == '-'
				text = text[1:]
			}
			if len(text) > 2 && text[0] == '0' && strings.ContainsAny(text[1:2], "xXbB") {
				text = text[2:]
			}
			v, ok := new(big.Int).SetString(text, base)
			if !ok {
				break scan
			}
			if neg {
				v.Neg(v)
			}
			out, err := scanClamp(v, flags)
			if err != nil {
				return "", err
			}
			store(flags, out)
		case 'f':
			e := limit()
			rest := strings.ToLower(string(str[pos:e]))
			signLen := 0
			if strings.HasPrefix(rest, "+") || strings.HasPrefix(rest, "-") {
				signLen = 1
			}
			for _, w := range []string{"infinity", "inf", "nan"} {
				if strings.HasPrefix(rest[signLen:], w) {
					txt := "Inf"
					if w == "nan" {
						txt = "NaN"
					}
					if signLen == 1 && rest[0] == '-' {
						txt = "-" + txt
					}
					store(flags, txt)
					pos += signLen + len(w)
					continue scan
				}
			}
			const signok, nodigits, ptok, expok = 1, 2, 4, 8
			sf := signok | nodigits | ptok | expok
			var buf []rune
			for pos < e {
				r := str[pos]
				add := false
				switch {
				case r >= '0' && r <= '9':
					sf &^= signok | nodigits
					add = true
				case r == '+' || r == '-':
					if sf&signok != 0 {
						sf &^= signok
						add = true
					}
				case r == '.':
					if sf&ptok != 0 {
						sf &^= signok | ptok
						add = true
					}
				case r == 'e' || r == 'E':
					if sf&(nodigits|expok) == expok {
						sf = (sf &^ (expok | ptok)) | signok | nodigits
						add = true
					}
				}
				if !add {
					break
				}
				buf = append(buf, r)
				pos++
			}
			if sf&nodigits != 0 {
				if sf&expok != 0 {
					if pos >= len(str) {
						underflow = true
					}
					break scan
				}
				last := buf[len(buf)-1]
				buf = buf[:len(buf)-1]
				pos--
				if last != 'e' && last != 'E' {
					buf = buf[:len(buf)-1]
					pos--
				}
			}
			f, _ := strconv.ParseFloat(string(buf), 64)
			store(flags, formatFloat(f))
		}
		nconv++
	}
	if underflow && nconv == 0 {
		if len(vars) == 0 {
			return "", nil
		}
		return "-1", nil
	}
	if len(vars) == 0 {
		return JoinList(objs), nil
	}
	n := 0
	var firstErr error
	for i, v := range vars {
		if !set[i] {
			continue
		}
		if err := in.SetVar(v, objs[i]); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		n++
	}
	if firstErr != nil {
		return "", firstErr
	}
	return strconv.Itoa(n), nil
}

func nextRune(f []rune, i *int) rune {
	if *i >= len(f) {
		*i++
		return 0
	}
	r := f[*i]
	*i++
	return r
}
