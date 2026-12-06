package tickle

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

// glob matches without backtracking into earlier stars: a mismatch moves the
// most recent star on by one character, so the work is O(len(p)*len(s)).
func glob(p, s string) bool {
	var starP, starS string
	haveStar := false
	for {
		if len(p) > 0 && p[0] == '*' {
			for len(p) > 0 && p[0] == '*' {
				p = p[1:]
			}
			if p == "" {
				return true
			}
			starP, starS, haveStar = p, s, true
			continue
		}
		if p == "" && s == "" {
			return true
		}
		if rp, rs, ok := globStep(p, s); ok {
			p, s = rp, rs
			continue
		}
		if !haveStar || starS == "" {
			return false
		}
		_, w := utf8.DecodeRuneInString(starS)
		starS = starS[w:]
		p, s = starP, starS
	}
}

// globStep matches one pattern item (not a star) against the front of s.
func globStep(p, s string) (rp, rs string, ok bool) {
	if p == "" || s == "" {
		return "", "", false
	}
	switch p[0] {
	case '?':
		_, w := utf8.DecodeRuneInString(s)
		return p[1:], s[w:], true
	case '[':
		r, w := utf8.DecodeRuneInString(s)
		matched, rest, valid := matchClass(p[1:], r)
		if !valid || !matched {
			return "", "", false
		}
		return rest, s[w:], true
	case '\\':
		if len(p) == 1 {
			return "", "", false
		}
		p = p[1:]
	}
	pr, pw := utf8.DecodeRuneInString(p)
	sr, sw := utf8.DecodeRuneInString(s)
	if pr != sr {
		return "", "", false
	}
	return p[pw:], s[sw:], true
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
