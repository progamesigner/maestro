package ensemble

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Overlap reports whether some path matches both lease patterns, and returns the shortest such path it finds.
// It is exact for the syntax Match accepts: `**` segments, path.Match segments, and wildcard-free patterns that
// cover a file or folder. Both patterns must pass ValidGlob.
func Overlap(a, b string) (string, bool) {
	A, B := globSegments(a), globSegments(b)
	type state struct {
		i, j int
		used bool // at least one segment consumed, so the witness is not the empty path
	}
	type step struct {
		from state
		seg  string
	}
	start := state{}
	prev := map[state]step{start: {}}
	queue := []state{start}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if s.i == len(A) && s.j == len(B) && s.used {
			var parts []string
			for ; s != start; s = prev[s].from {
				if seg := prev[s].seg; seg != "" {
					parts = append(parts, seg)
				}
			}
			for l, r := 0, len(parts)-1; l < r; l, r = l+1, r-1 {
				parts[l], parts[r] = parts[r], parts[l]
			}
			return strings.Join(parts, "/"), true
		}
		visit := func(n state, seg string) {
			if _, seen := prev[n]; !seen {
				prev[n] = step{s, seg}
				queue = append(queue, n)
			}
		}
		starA, starB := s.i < len(A) && A[s.i] == nil, s.j < len(B) && B[s.j] == nil
		if starA {
			visit(state{s.i + 1, s.j, s.used}, "")
		}
		if starB {
			visit(state{s.i, s.j + 1, s.used}, "")
		}
		if s.i == len(A) || s.j == len(B) {
			continue
		}
		seg, ok := segmentOverlap(A[s.i], B[s.j])
		if !ok {
			continue
		}
		n := state{s.i + 1, s.j + 1, true}
		if starA {
			n.i = s.i
		}
		if starB {
			n.j = s.j
		}
		visit(n, seg)
	}
	return "", false
}

// globSegments splits a lease pattern into segments of tokens; a nil segment is `**`.
func globSegments(glob string) [][]token {
	g := cleanPath(glob)
	literal := !strings.ContainsAny(g, "*?[")
	var out [][]token
	for _, part := range strings.Split(g, "/") {
		switch {
		case literal:
			var seg []token
			for _, r := range part {
				seg = append(seg, token{set: charSet{ranges: [][2]rune{{r, r}}}})
			}
			out = append(out, seg)
		case part == "**":
			out = append(out, nil)
		default:
			out = append(out, segmentTokens(part))
		}
	}
	if literal {
		out = append(out, nil) // a plain path also covers everything under it
	}
	return out
}

// token is one step of a path.Match segment: a single character from set, or with star any run of characters.
type token struct {
	star bool
	set  charSet
}

// charSet is the characters in ranges, or with neg every character outside them. '/' is never in a segment.
type charSet struct {
	neg    bool
	ranges [][2]rune
}

var anyChar = charSet{neg: true}

func (c charSet) has(r rune) bool {
	if r == '/' {
		return false
	}
	for _, rg := range c.ranges {
		if rg[0] <= r && r <= rg[1] {
			return !c.neg
		}
	}
	return c.neg
}

// segmentTokens parses a path.Match pattern that ValidGlob accepted.
func segmentTokens(p string) []token {
	var out []token
	for p != "" {
		switch p[0] {
		case '*':
			out, p = append(out, token{star: true, set: anyChar}), p[1:]
		case '?':
			out, p = append(out, token{set: anyChar}), p[1:]
		case '[':
			p = p[1:]
			var cs charSet
			if p != "" && p[0] == '^' {
				cs.neg, p = true, p[1:]
			}
			for first := true; p != "" && (first || p[0] != ']'); first = false {
				var lo, hi rune
				lo, p = escRune(p)
				hi = lo
				if p != "" && p[0] == '-' {
					hi, p = escRune(p[1:])
				}
				cs.ranges = append(cs.ranges, [2]rune{lo, hi})
			}
			out, p = append(out, token{set: cs}), strings.TrimPrefix(p, "]")
		default:
			var r rune
			r, p = escRune(p)
			out = append(out, token{set: charSet{ranges: [][2]rune{{r, r}}}})
		}
	}
	return out
}

func escRune(p string) (rune, string) {
	if p != "" && p[0] == '\\' {
		p = p[1:]
	}
	r, n := utf8.DecodeRuneInString(p)
	return r, p[n:]
}

// segmentOverlap returns a path segment that both token lists match, or false. A nil list (`**`) matches any
// segment. The segment is never empty, "." or "..", because a clean path has none of those.
func segmentOverlap(a, b []token) (string, bool) {
	if a == nil {
		a = []token{{star: true, set: anyChar}}
	}
	if b == nil {
		b = []token{{star: true, set: anyChar}}
	}
	// dots: 0 nothing yet, 1 ".", 2 "..", 3 anything else
	type state struct{ i, j, dots int }
	type step struct {
		from state
		r    rune
		eps  bool
	}
	start := state{}
	prev := map[state]step{start: {}}
	queue := []state{start}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if s.i == len(a) && s.j == len(b) && s.dots == 3 {
			var rs []rune
			for ; s != start; s = prev[s].from {
				if !prev[s].eps {
					rs = append(rs, prev[s].r)
				}
			}
			for l, r := 0, len(rs)-1; l < r; l, r = l+1, r-1 {
				rs[l], rs[r] = rs[r], rs[l]
			}
			return string(rs), true
		}
		visit := func(n state, r rune, eps bool) {
			if _, seen := prev[n]; !seen {
				prev[n] = step{s, r, eps}
				queue = append(queue, n)
			}
		}
		starA, starB := s.i < len(a) && a[s.i].star, s.j < len(b) && b[s.j].star
		if starA {
			visit(state{s.i + 1, s.j, s.dots}, 0, true)
		}
		if starB {
			visit(state{s.i, s.j + 1, s.dots}, 0, true)
		}
		if s.i == len(a) || s.j == len(b) {
			continue
		}
		ni, nj := s.i+1, s.j+1
		if starA {
			ni = s.i
		}
		if starB {
			nj = s.j
		}
		dot, other, ok := commonChars(a[s.i].set, b[s.j].set)
		if dot {
			visit(state{ni, nj, [...]int{1, 2, 3, 3}[s.dots]}, '.', false)
		}
		if ok {
			visit(state{ni, nj, 3}, other, false)
		}
	}
	return "", false
}

// commonChars reports whether '.' is in both sets, and returns some other character in both when there is one.
func commonChars(a, b charSet) (dot bool, other rune, ok bool) {
	// Every non-empty run of the intersection, with '.' and '/' taken out, starts at one of 0, '0', 0xE000
	// or a range bound. The readable ones go first, since the witness ends up in an error message.
	cands := []rune{'a', '0', '_', 0xE000, 0}
	for _, c := range []charSet{a, b} {
		for _, rg := range c.ranges {
			cands = append(cands, rg[0], rg[1]+1)
		}
	}
	dot = a.has('.') && b.has('.')
	for _, readable := range []bool{true, false} {
		for _, r := range cands {
			if r != '.' && (!readable || !unicode.IsControl(r)) && utf8.ValidRune(r) && a.has(r) && b.has(r) {
				return dot, r, true
			}
		}
	}
	return dot, 0, false
}
