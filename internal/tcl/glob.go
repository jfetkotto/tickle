package tcl

import (
	"strings"
	"unicode/utf8"
)

// globMatch implements Tcl's "string match": * ? [chars] [a-z] and a
// backslash that quotes the next character.
func globMatch(pattern, s string, nocase bool) bool {
	if nocase {
		pattern, s = strings.ToLower(pattern), strings.ToLower(s)
	}
	return glob(pattern, s)
}

func glob(p, s string) bool {
	for len(p) > 0 {
		switch p[0] {
		case '*':
			for len(p) > 0 && p[0] == '*' {
				p = p[1:]
			}
			if p == "" {
				return true
			}
			for i := 0; i <= len(s); {
				if glob(p, s[i:]) {
					return true
				}
				if i == len(s) {
					break
				}
				_, w := utf8.DecodeRuneInString(s[i:])
				i += w
			}
			return false
		case '?':
			if s == "" {
				return false
			}
			_, w := utf8.DecodeRuneInString(s)
			p, s = p[1:], s[w:]
		case '[':
			if s == "" {
				return false
			}
			r, w := utf8.DecodeRuneInString(s)
			ok, rest, valid := matchClass(p[1:], r)
			if !valid {
				// An unterminated class matches like a literal "[" at its end.
				return false
			}
			if !ok {
				return false
			}
			p, s = rest, s[w:]
		case '\\':
			if len(p) == 1 {
				return false
			}
			p = p[1:]
			fallthrough
		default:
			if s == "" {
				return false
			}
			pr, pw := utf8.DecodeRuneInString(p)
			sr, sw := utf8.DecodeRuneInString(s)
			if pr != sr {
				return false
			}
			p, s = p[pw:], s[sw:]
		}
	}
	return s == ""
}

// matchClass matches r against the class body that follows "[" and returns
// whether it matched and the pattern after the closing "]".
func matchClass(p string, r rune) (matched bool, rest string, valid bool) {
	i := 0
	for i < len(p) && p[i] != ']' {
		lo, w := utf8.DecodeRuneInString(p[i:])
		if lo == '\\' && i+w < len(p) {
			i += w
			lo, w = utf8.DecodeRuneInString(p[i:])
		}
		i += w
		hi := lo
		if i+1 < len(p) && p[i] == '-' && p[i+1] != ']' {
			i++
			hi, w = utf8.DecodeRuneInString(p[i:])
			if hi == '\\' && i+w < len(p) {
				i += w
				hi, w = utf8.DecodeRuneInString(p[i:])
			}
			i += w
			if hi < lo {
				lo, hi = hi, lo
			}
		}
		if r >= lo && r <= hi {
			matched = true
		}
	}
	if i >= len(p) {
		return matched, "", true
	}
	return matched, p[i+1:], true
}
