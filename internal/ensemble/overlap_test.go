package ensemble

import (
	"context"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
	"unicode"
)

func TestOverlap(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"src/**", "src/cart/**", true},
		{"src/cart/**", "src/**", true},
		{"src/**", "src", true},
		{"src", "src/cart/reducer.ts", true},
		{"src", "srcs", false},
		{"src/*", "src/cart/**", true},
		{"src/*.ts", "src/*.go", false},
		{"src/*.ts", "src/cart*", true},
		{"src/[ab]x", "src/[^ab]x", false},
		{"src/?", "src/ab", false},
		{"**/*.md", "docs/**", true},
		{"**", "README.md", true},
		{"a/**/b", "a/c/**", true},
		{"a/*/b", "a/b", true}, // a/b covers a/b/b
		{"a/*/b", "a/b/c", false},
		{"*", "a/b", false},
		{".*", "?", false},  // only "." matches both, and a clean path never has that segment
		{"?.", ".?", false}, // likewise ".."
		{".*", "??", true},
		{"src/.?", "src/*", true},
		{"src/\\*", "src/x", false},
		{"src/\\*", "src/[*]", true},
		{"src/*", "src/*", true},
		{"**", "**", true},
		{"a/[^a]", "a/[^b]", true},
	} {
		w, got := Overlap(tc.a, tc.b)
		if got != tc.want {
			t.Errorf("Overlap(%q, %q) = %v (witness %q), want %v", tc.a, tc.b, got, w, tc.want)
		}
		if got && (!Match(tc.a, w) || !Match(tc.b, w)) {
			t.Errorf("Overlap(%q, %q) witness %q does not match both", tc.a, tc.b, w)
		}
		if hasControl(w) {
			t.Errorf("Overlap(%q, %q) witness %q has a control character", tc.a, tc.b, w)
		}
	}
}

// hasControl reports whether s has a character that would garble a refusal printed in a terminal.
func hasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}

// TestOverlapProperty checks Overlap against brute force: a path in the set that matches both globs means they
// overlap, and every overlap comes with a witness path that matches both.
func TestOverlapProperty(t *testing.T) {
	segs := []string{"a", "b", "ab", "ba", ".a", "a.b", "*", "?", "[ab]", "[^a]", "a*", "*b", "?a", "[a-b]?", "**", "\\*", ".", "x"}
	names := []string{"a", "b", "ab", "ba", ".a", "a.b", "*", "x"}
	var paths []string
	var grow func(prefix string, depth int)
	grow = func(prefix string, depth int) {
		if depth == 0 {
			return
		}
		for _, n := range names {
			p := n
			if prefix != "" {
				p = prefix + "/" + n
			}
			paths = append(paths, p)
			grow(p, depth-1)
		}
	}
	grow("", 4)
	rng := rand.New(rand.NewPCG(1, 2))
	var globs []string
	var matches [][]bool
	for len(globs) < 120 {
		parts := make([]string, 1+rng.IntN(4))
		for i := range parts {
			parts[i] = segs[rng.IntN(len(segs))]
		}
		g := strings.Join(parts, "/")
		if ValidGlob(g) != nil {
			continue
		}
		m := make([]bool, len(paths))
		for i, p := range paths {
			m[i] = Match(g, p)
		}
		globs, matches = append(globs, g), append(matches, m)
	}
	var yes, no int
	for x, a := range globs {
		for y, b := range globs[x:] {
			y += x
			w, got := Overlap(a, b)
			if w2, got2 := Overlap(b, a); got2 != got {
				t.Fatalf("Overlap is not symmetric on %q, %q: %v (%q) vs %v (%q)", a, b, got, w, got2, w2)
			}
			if got {
				yes++
				if !Match(a, w) || !Match(b, w) {
					t.Fatalf("Overlap(%q, %q) witness %q does not match both", a, b, w)
				}
				if hasControl(w) {
					t.Fatalf("Overlap(%q, %q) witness %q has a control character", a, b, w)
				}
				continue
			}
			no++
			for i, p := range paths {
				if matches[x][i] && matches[y][i] {
					t.Fatalf("Overlap(%q, %q) = false, but %q matches both", a, b, p)
				}
			}
		}
	}
	if yes < 1000 || no < 1000 {
		t.Fatalf("the generator gives too few cases of one kind: %d overlap, %d do not", yes, no)
	}
}

func TestLeaseRefusesOverlap(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	if _, err := s.Lease(ctx, c.ID, "engineer", "src/**", time.Hour); err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{"src/cart/**", "src", "**/*.ts", "src/cart/reducer.ts"} {
		if _, err := s.Lease(ctx, c.ID, "pm", g, time.Hour); err == nil || !strings.Contains(err.Error(), "engineer holds src/** until") || !strings.Contains(err.Error(), "@engineer") {
			t.Errorf("lease %s: %v", g, err)
		}
	}
	if _, err := s.Lease(ctx, c.ID, "pm", "docs/**", time.Hour); err != nil {
		t.Errorf("a disjoint lease: %v", err)
	}
	if _, err := s.Lease(ctx, c.ID, "engineer", "src/cart/**", time.Hour); err != nil {
		t.Errorf("one player may hold overlapping leases of its own: %v", err)
	}
}
