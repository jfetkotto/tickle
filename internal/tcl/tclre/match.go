package tclre

import "unicode"

const stepLimit = 20_000_000

type matcher struct {
	re    *Regexp
	in    []rune
	caps  []int
	steps int
	dead  bool
	// start is where this search began, and origin where the whole
	// command's search began; text before start is not visible to word
	// boundaries, and \A matches at origin.
	start, origin int
}

func (m *matcher) eq(a, b rune) bool {
	if a == b {
		return true
	}
	if !m.re.fold {
		return false
	}
	for f := unicode.SimpleFold(a); f != a; f = unicode.SimpleFold(f) {
		if f == b {
			return true
		}
	}
	return false
}

func (s *charSet) has(r rune) bool {
	for _, g := range s.ranges {
		if r >= g.lo && r <= g.hi {
			return true
		}
	}
	for _, f := range s.classes {
		if f(r) {
			return true
		}
	}
	return false
}

func (m *matcher) inSet(s *charSet, r rune) bool {
	ok := s.has(r)
	if !ok && m.re.fold {
		for f := unicode.SimpleFold(r); f != r && !ok; f = unicode.SimpleFold(f) {
			ok = s.has(f)
		}
	}
	if s.neg {
		if r == '\n' && m.re.lineStop {
			return false
		}
		return !ok
	}
	return ok
}

// one reports whether the single-character node n matches r.
func (m *matcher) one(n *node, r rune) bool {
	switch n.kind {
	case kLit:
		return m.eq(n.r, r)
	case kAny:
		return !(r == '\n' && m.re.lineStop)
	}
	return m.inSet(n.set, r)
}

func single(n *node) bool { return n.kind == kLit || n.kind == kAny || n.kind == kSet }

func (m *matcher) wordAt(i int) bool { return i >= m.origin && i < len(m.in) && isWord(m.in[i]) }

func (m *matcher) assert(a assertKind, pos int) bool {
	switch a {
	case aBOL:
		return pos == 0 || (m.re.lineAnch && m.in[pos-1] == '\n')
	case aEOL:
		return pos == len(m.in) || (m.re.lineAnch && m.in[pos] == '\n')
	case aStart:
		return pos == m.origin
	case aEnd:
		return pos == len(m.in)
	}
	before, after := m.wordAt(pos-1), m.wordAt(pos)
	switch a {
	case aWordStart:
		return !before && after
	case aWordEnd:
		return before && !after
	case aWordBound:
		return before != after
	}
	return before == after
}

func (m *matcher) run(n *node, pos int, k func(int) bool) bool {
	m.steps++
	if m.steps > stepLimit {
		m.dead = true
	}
	if m.dead {
		return false
	}
	switch n.kind {
	case kEmpty:
		return k(pos)
	case kLit, kAny, kSet:
		if pos < len(m.in) && m.one(n, m.in[pos]) {
			return k(pos + 1)
		}
		return false
	case kCat:
		return m.cat(n.subs, 0, pos, k)
	case kAlt:
		for _, s := range n.subs {
			if m.run(s, pos, k) {
				return true
			}
		}
		return false
	case kGroup:
		return m.run(n.sub, pos, func(e int) bool {
			os, oe := m.caps[2*n.idx], m.caps[2*n.idx+1]
			m.caps[2*n.idx], m.caps[2*n.idx+1] = pos, e
			if k(e) {
				return true
			}
			m.caps[2*n.idx], m.caps[2*n.idx+1] = os, oe
			return false
		})
	case kRepeat:
		if single(n.sub) {
			return m.repeatSingle(n, pos, k)
		}
		return m.rep(n, 0, pos, k)
	case kBackref:
		s, e := m.caps[2*n.idx], m.caps[2*n.idx+1]
		if s < 0 {
			return false
		}
		l := e - s
		if pos+l > len(m.in) {
			return false
		}
		for i := 0; i < l; i++ {
			if !m.eq(m.in[s+i], m.in[pos+i]) {
				return false
			}
		}
		return k(pos + l)
	case kAssert:
		return m.assert(n.assert, pos) && k(pos)
	case kLook:
		saved := append([]int(nil), m.caps...)
		ok := m.run(n.sub, pos, func(int) bool { return true })
		if n.neg {
			copy(m.caps, saved)
			return !ok && !m.dead && k(pos)
		}
		if !ok {
			return false
		}
		if k(pos) {
			return true
		}
		copy(m.caps, saved)
		return false
	}
	return false
}

func (m *matcher) cat(subs []*node, i, pos int, k func(int) bool) bool {
	if i == len(subs) {
		return k(pos)
	}
	return m.run(subs[i], pos, func(e int) bool { return m.cat(subs, i+1, e, k) })
}

func (m *matcher) repeatSingle(n *node, pos int, k func(int) bool) bool {
	max := n.max
	if max < 0 || pos+max > len(m.in) {
		max = len(m.in) - pos
	}
	if n.greedy {
		c := 0
		for c < max && m.one(n.sub, m.in[pos+c]) {
			c++
		}
		for ; c >= n.min; c-- {
			m.steps++
			if m.steps > stepLimit {
				m.dead = true
			}
			if m.dead {
				return false
			}
			if k(pos + c) {
				return true
			}
		}
		return false
	}
	c := 0
	for c < n.min {
		if c >= max || !m.one(n.sub, m.in[pos+c]) {
			return false
		}
		c++
	}
	for {
		if k(pos + c) {
			return true
		}
		if m.dead || c >= max || !m.one(n.sub, m.in[pos+c]) {
			return false
		}
		c++
	}
}

func (m *matcher) rep(n *node, count, pos int, k func(int) bool) bool {
	more := func() bool {
		if n.max >= 0 && count >= n.max {
			return false
		}
		return m.run(n.sub, pos, func(e int) bool {
			if e == pos && count >= n.min {
				return false
			}
			return m.rep(n, count+1, e, k)
		})
	}
	if n.greedy {
		if more() {
			return true
		}
		return count >= n.min && k(pos)
	}
	if count >= n.min && k(pos) {
		return true
	}
	return more()
}

// better reports whether capture set a should replace b for the same overall
// length: earlier groups win by being longer, as in POSIX.
func better(a, b []int) bool {
	for g := 2; g+1 < len(a); g += 2 {
		la, lb := a[g+1]-a[g], b[g+1]-b[g]
		if a[g] < 0 {
			la = -1
		}
		if b[g] < 0 {
			lb = -1
		}
		if la != lb {
			return la > lb
		}
	}
	return false
}

// Find returns the leftmost match at or after start, as a slice of 2*(n+1)
// rune indices (-1 for groups that did not take part), or nil.
func (r *Regexp) Find(in []rune, start, origin int) []int {
	if start < 0 {
		start = 0
	}
	if r.literal != nil {
		return r.findLiteral(in, start)
	}
	m := &matcher{re: r, in: in, caps: make([]int, 2*(r.nsub+1)), start: start, origin: origin}
	for s := start; s <= len(in); s++ {
		if r.anchored && s > origin {
			break
		}
		for i := range m.caps {
			m.caps[i] = -1
		}
		var best []int
		final := func(e int) bool {
			if !r.longest {
				best = append([]int(nil), m.caps...)
				best[0], best[1] = s, e
				return true
			}
			if best == nil || e > best[1] {
				best = append(best[:0], m.caps...)
				best[0], best[1] = s, e
			} else if e == best[1] && r.nsub > 0 {
				cur := append([]int(nil), m.caps...)
				cur[0], cur[1] = s, e
				if better(cur, best) {
					best = cur
				}
			}
			return r.nsub == 0 && e == len(in)
		}
		m.run(r.root, s, final)
		if best != nil {
			return best
		}
		if m.dead {
			return nil
		}
	}
	return nil
}

func (r *Regexp) findLiteral(in []rune, start int) []int {
	lit := r.literal
	for s := start; s+len(lit) <= len(in); s++ {
		ok := true
		for i, c := range lit {
			a, b := in[s+i], c
			if a != b && !(r.fold && unicode.ToLower(a) == unicode.ToLower(b)) {
				ok = false
				break
			}
		}
		if ok {
			return []int{s, s + len(lit)}
		}
	}
	return nil
}

// FindAll returns successive matches the way regexp -all and regsub -all
// step through a string: after an empty match the search moves on one
// character.
func (r *Regexp) FindAll(in []rune, start int) [][]int {
	var out [][]int
	origin := start
	for start <= len(in) {
		m := r.Find(in, start, origin)
		if m == nil {
			break
		}
		out = append(out, m)
		if m[1] == m[0] {
			start = m[1] + 1
		} else {
			start = m[1]
		}
	}
	return out
}
