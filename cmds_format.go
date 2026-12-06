package tickle

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxFormatWidth bounds the padding one conversion may ask for, so a script
// cannot make format build gigabytes of text.
const maxFormatWidth = 1 << 28

func fmtErr(msg, code string) error {
	e := errorf("%s", msg)
	e.ErrorCode = "TCL FORMAT " + code
	return e
}

var errFmtOverflow = fmtErr("max size for a Tcl value exceeded", "OVERFLOW")

// fmtWide reads an integer argument as 64 bits, keeping the low bits of
// anything larger as Tcl does.
func fmtWide(arg string) (int64, error) {
	n, ok := parseNumber(arg)
	if !ok || !n.isInt() {
		return 0, expectedInt(arg)
	}
	b := n.big()
	if b.IsInt64() {
		return b.Int64(), nil
	}
	low := new(big.Int).And(b, new(big.Int).SetUint64(math.MaxUint64))
	return int64(low.Uint64()), nil
}

// formatString implements format after Tcl_AppendFormatToObj.
func formatString(f string, args []string) (string, error) {
	var out strings.Builder
	gotXpg, gotSeq := false, false
	objIndex := 0
	mixed := fmtErr("cannot mix \"%\" and \"%n$\" conversion specifiers", "MIXEDSPECTYPES")
	badIndex := func() error {
		if gotXpg {
			return fmtErr("\"%n$\" argument index out of range", "INDEXRANGE")
		}
		return fmtErr("not enough arguments for all format specifiers", "FIELDVARMISMATCH")
	}
	rs := []rune(f)
	i := 0
	ch := func() rune {
		if i < len(rs) {
			return rs[i]
		}
		return 0
	}
	pad := func(n int, c byte) error {
		if n > maxFormatWidth {
			return errFmtOverflow
		}
		for ; n > 0; n-- {
			out.WriteByte(c)
		}
		return nil
	}
	number := func(from int) (int64, int, error) {
		j := from
		for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
			j++
		}
		v, err := strconv.ParseUint(string(rs[from:j]), 10, 64)
		if err != nil || v >= math.MaxInt64 {
			return 0, j, errFmtOverflow
		}
		return int64(v), j, nil
	}
	for i < len(rs) {
		if rs[i] != '%' {
			out.WriteRune(rs[i])
			i++
			continue
		}
		i++
		if ch() == '%' {
			out.WriteByte('%')
			i++
			continue
		}
		newXpg := false
		if c := ch(); c >= '0' && c <= '9' {
			j := i
			for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
				j++
			}
			if j < len(rs) && rs[j] == '$' {
				pos, err := strconv.Atoi(string(rs[i:j]))
				if err != nil {
					pos = math.MaxInt32
				}
				newXpg = true
				objIndex = pos - 1
				i = j + 1
			}
		}
		if newXpg {
			if gotSeq {
				return "", mixed
			}
			gotXpg = true
		} else {
			if gotXpg {
				return "", mixed
			}
			gotSeq = true
		}
		if objIndex < 0 || objIndex >= len(args) {
			return "", badIndex()
		}
		var minus, hash, zero, space, plus bool
	flags:
		for {
			switch ch() {
			case '-':
				minus = true
			case '#':
				hash = true
			case '0':
				zero = true
			case ' ':
				space = true
			case '+':
				plus = true
			default:
				break flags
			}
			i++
		}
		var width, precision int64
		if c := ch(); c >= '0' && c <= '9' {
			var err error
			if width, i, err = number(i); err != nil {
				return "", err
			}
		} else if c == '*' {
			if objIndex >= len(args)-1 {
				return "", badIndex()
			}
			w, err := fmtWide(args[objIndex])
			if err != nil {
				return "", err
			}
			if w < 0 {
				w = -w
				minus = true
			}
			width = w
			objIndex++
			i++
		}
		gotPrec := false
		if ch() == '.' {
			gotPrec = true
			i++
		}
		if c := ch(); c >= '0' && c <= '9' {
			var err error
			if precision, i, err = number(i); err != nil {
				return "", err
			}
		} else if c == '*' {
			if objIndex >= len(args)-1 {
				return "", badIndex()
			}
			p, err := fmtWide(args[objIndex])
			if err != nil {
				return "", err
			}
			if p < 0 {
				p = 0
			}
			precision = p
			objIndex++
			i++
		}
		var short, wide, bigv bool
		switch ch() {
		case 'h':
			short = true
			i++
		case 'l':
			i++
			if ch() == 'l' {
				bigv = true
				i++
			} else {
				wide = true
			}
		case 'I':
			if i+2 < len(rs) && rs[i+1] == '6' && rs[i+2] == '4' {
				i += 3
				wide = true
			} else if i+2 < len(rs) && rs[i+1] == '3' && rs[i+2] == '2' {
				i += 3
			} else {
				i++
			}
		case 'q', 'j', 't', 'z':
			i++
			wide = true
		case 'L':
			i++
			bigv = true
		}
		conv := ch()
		i++
		if conv == 'i' {
			conv = 'd'
		}
		arg := args[objIndex]
		var seg string
		numChars := -1
		switch conv {
		case 0:
			return "", fmtErr("format string ended in middle of field specifier", "INCOMPLETE")
		case 's':
			seg = arg
			if gotPrec {
				numChars = utf8.RuneCountInString(seg)
				if precision < int64(numChars) {
					seg = firstRunes(seg, int(precision))
					numChars = int(precision)
				}
			}
		case 'c':
			n, ok := parseNumber(arg)
			if !ok || !n.isInt() {
				return "", expectedInt(arg)
			}
			code := int64(0xFFFD)
			if b := n.big(); b.IsInt64() && b.Int64() >= 0 && b.Int64() <= 0x10FFFF {
				code = b.Int64()
			}
			if code >= 0xD800 && code < 0xE000 {
				code += 0x10F800 - 0xD800
			}
			seg = string(rune(code))
		case 'u', 'd', 'o', 'p', 'x', 'X', 'b':
			var (
				neg   bool
				zeroV bool
				mag   *big.Int // magnitude for decimal and bignum output
				bits  uint64
			)
			if conv == 'p' {
				wide = true
			}
			switch {
			case bigv:
				n, ok := parseNumber(arg)
				if !ok || !n.isInt() {
					return "", expectedInt(arg)
				}
				v := n.big()
				neg = v.Sign() < 0
				zeroV = v.Sign() == 0
				if conv == 'u' {
					if neg {
						return "", fmtErr("unsigned bignum format is invalid", "BADUNSIGNED")
					}
					conv = 'd'
				}
				mag = new(big.Int).Abs(v)
			case wide:
				w, err := fmtWide(arg)
				if err != nil {
					return "", err
				}
				neg, zeroV = w < 0, w == 0
				bits = uint64(w)
				if w < 0 {
					mag = new(big.Int).Neg(big.NewInt(w))
				} else {
					mag = big.NewInt(w)
				}
			default:
				w, err := fmtWide(arg)
				if err != nil {
					return "", err
				}
				l := int32(w)
				if short {
					s := int16(l)
					neg, zeroV = s < 0, s == 0
					bits = uint64(uint16(s))
					mag = big.NewInt(int64(s))
					mag.Abs(mag)
				} else {
					neg, zeroV = l < 0, l == 0
					bits = uint64(uint32(l))
					mag = big.NewInt(int64(l))
					mag.Abs(mag)
				}
			}
			if zeroV {
				hash = false
			}
			var sb strings.Builder
			if (neg || plus || space) && (bigv || conv == 'd') {
				switch {
				case neg:
					sb.WriteByte('-')
				case plus:
					sb.WriteByte('+')
				default:
					sb.WriteByte(' ')
				}
			}
			if hash || conv == 'p' {
				switch conv {
				case 'o':
					sb.WriteString("0o")
				case 'p', 'x', 'X':
					sb.WriteString("0x")
				case 'b':
					sb.WriteString("0b")
				case 'd':
					sb.WriteString("0d")
				}
			}
			var digits string
			switch conv {
			case 'd':
				digits = mag.String()
			default:
				base := 16
				switch conv {
				case 'u':
					base = 10
				case 'o':
					base = 8
				case 'b':
					base = 2
				}
				if bigv {
					digits = mag.Text(base)
				} else {
					digits = strconv.FormatUint(bits, base)
				}
				if conv == 'X' {
					digits = strings.ToUpper(digits)
				}
			}
			length := len(digits)
			if gotPrec {
				if precision > maxFormatWidth {
					return "", errFmtOverflow
				}
				for int64(length) < precision {
					sb.WriteByte('0')
					length++
				}
				zero = false
			}
			if zero {
				length += sb.Len()
				if int64(length) < width {
					if width > maxFormatWidth {
						return "", errFmtOverflow
					}
					for int64(length) < width {
						sb.WriteByte('0')
						length++
					}
				}
			}
			sb.WriteString(digits)
			seg = sb.String()
		case 'a', 'A', 'e', 'E', 'f', 'g', 'G':
			n, ok := parseNumber(arg)
			if !ok {
				return "", errorf("expected floating-point number but got %q", arg)
			}
			d := n.float()
			if math.IsNaN(d) {
				return "", errorf("floating point value is Not a Number")
			}
			if math.IsInf(d, 0) {
				var sb strings.Builder
				switch {
				case d < 0:
					sb.WriteByte('-')
				case plus:
					sb.WriteByte('+')
				case space:
					sb.WriteByte(' ')
				}
				if conv == 'A' || conv == 'E' || conv == 'G' {
					sb.WriteString("INF")
				} else {
					sb.WriteString("inf")
				}
				seg = sb.String()
				zero = false
				break
			}
			if width > maxFormatWidth || precision > maxFormatWidth {
				return "", errFmtOverflow
			}
			seg = formatFloatC(d, conv, minus, hash, zero, space, plus, int(width), gotPrec, int(precision))
		default:
			return "", fmtErr(fmt.Sprintf("bad field specifier %q", string(conv)), "BADTYPE")
		}
		if width > 0 && numChars < 0 {
			numChars = utf8.RuneCountInString(seg)
		}
		padc := byte(' ')
		if zero {
			padc = '0'
		}
		if !minus && width > 0 && int64(numChars) < width {
			if err := pad(int(width)-numChars, padc); err != nil {
				return "", err
			}
		}
		out.WriteString(seg)
		if minus && width > 0 && int64(numChars) < width {
			if err := pad(int(width)-numChars, padc); err != nil {
				return "", err
			}
		}
		if gotSeq {
			objIndex++
		}
	}
	return out.String(), nil
}

// formatFloatC formats d like C's printf for the conversions Tcl passes on.
func formatFloatC(d float64, conv rune, minus, hash, zero, space, plus bool, width int, gotPrec bool, prec int) string {
	if conv == 'a' || conv == 'A' {
		p := -1
		if gotPrec {
			p = prec
		}
		s := strconv.FormatFloat(d, 'x', p, 64)
		// Go writes the exponent with at least two digits, C with as few as
		// possible.
		if k := strings.IndexByte(s, 'p'); k >= 0 {
			sign := s[k+1]
			e := strings.TrimLeft(s[k+2:], "0")
			if e == "" {
				e = "0"
			}
			s = s[:k+1] + string(sign) + e
		}
		if hash && !strings.Contains(s, ".") {
			s = strings.Replace(s, "p", ".p", 1)
		}
		neg := strings.HasPrefix(s, "-")
		if neg {
			s = s[1:]
		}
		if conv == 'A' {
			k := strings.IndexByte(s, 'p')
			s = "0x" + strings.ToUpper(s[2:k]) + s[k:]
		}
		switch {
		case neg:
			s = "-" + s
		case plus:
			s = "+" + s
		case space:
			s = " " + s
		}
		if width > len(s) {
			switch {
			case minus:
				s += strings.Repeat(" ", width-len(s))
			case zero:
				sign := ""
				if s[0] == '-' || s[0] == '+' || s[0] == ' ' {
					sign, s = s[:1], s[1:]
				}
				s = sign + s[:2] + strings.Repeat("0", width-len(s)-len(sign)) + s[2:]
			default:
				s = strings.Repeat(" ", width-len(s)) + s
			}
		}
		return s
	}
	var spec strings.Builder
	spec.WriteByte('%')
	if minus {
		spec.WriteByte('-')
	}
	if hash {
		spec.WriteByte('#')
	}
	if zero {
		spec.WriteByte('0')
	}
	if space {
		spec.WriteByte(' ')
	}
	if plus {
		spec.WriteByte('+')
	}
	if width > 0 {
		spec.WriteString(strconv.Itoa(width))
	}
	if gotPrec {
		spec.WriteString("." + strconv.Itoa(prec))
	} else if conv == 'g' || conv == 'G' {
		spec.WriteString(".6")
	}
	spec.WriteRune(conv)
	return fmt.Sprintf(spec.String(), d)
}
