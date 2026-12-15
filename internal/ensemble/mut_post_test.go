package ensemble

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// A post of exactly InlineLimit bytes stays in the log; one byte more is stored by reference.
func TestLongPostBoundary(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	head := "@engineer "
	for _, tc := range []struct {
		size int
		ref  bool
	}{{InlineLimit, false}, {InlineLimit + 1, true}} {
		body := head + strings.Repeat("x", tc.size-len(head))
		p, err := s.Post(ctx, c, "pm", body)
		if err != nil {
			t.Fatal(err)
		}
		if (p.Att != "") != tc.ref {
			t.Errorf("%d bytes: att = %q, want by reference = %v", tc.size, p.Att, tc.ref)
		}
	}
}

// Posts whose JSON escaping inflates them fill a segment by bytes before they reach SegmentMaxPosts.
func TestSegmentFullOnBytes(t *testing.T) {
	text := "@qa " + strings.Repeat("<", InlineLimit-len("@qa ")) // each < is 6 bytes as \u003c
	with := func(n int) *segment {
		g := &segment{First: 1}
		for i := range n {
			g.Posts = append(g.Posts, Post{Seq: i + 1, From: "pm", To: []string{"qa"}, Text: text, At: t0})
		}
		return g
	}
	size := func(n int) int { b, _ := json.Marshal(with(n)); return len(b) }
	per := size(2) - size(1)
	n := (SegmentMaxBytes-size(0))/per + 1 // the first count whose segment reaches the cap
	if n >= SegmentMaxPosts {
		t.Fatalf("%d posts needed; the test no longer reaches the byte cap first", n)
	}
	if !with(n).full() {
		t.Errorf("%d posts of %d bytes each: not full", n, per)
	}
	if with(n - 1).full() {
		t.Errorf("%d posts: full below the byte cap", n-1)
	}
}
