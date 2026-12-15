package ensemble

import (
	"context"
	"slices"
	"testing"
)

// TestPostsSeekToTheirSegment checks every read against a log whose segments the byte limit cut short.
func TestPostsSeekToTheirSegment(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	var all []Post
	seq := 1
	checks := []int{-1, 0}
	for n, size := range []int{50, SegmentMaxPosts, 3, 1, SegmentMaxPosts, 120, 0} {
		g := segment{First: seq, Posts: []Post{}}
		checks = append(checks, seq-2, seq-1, seq, seq+1)
		for range size {
			p := Post{Seq: seq, From: "pm", To: []string{"engineer"}, Text: "@engineer hi", At: t0}
			g.Posts = append(g.Posts, p)
			all = append(all, p)
			seq++
		}
		if _, err := core.DocSet(ctx, segmentDoc(c.ID, n+1), g, 0); err != nil {
			t.Fatal(err)
		}
	}
	reads := &countingCore{Core: core, read: map[string]bool{}}
	s.Core = reads
	checks = append(checks, len(all)+SegmentMaxPosts+1, 10*SegmentMaxPosts)
	for _, since := range checks {
		got, err := s.Posts(ctx, c, since)
		if err != nil {
			t.Fatal(err)
		}
		if want := all[min(max(since, 0), len(all)):]; !slices.EqualFunc(got, want, func(a, b Post) bool { return a.Seq == b.Seq }) {
			t.Fatalf("Posts(%d) = %d posts, want %d", since, len(got), len(want))
		}
		p, text, err := s.Read(ctx, c, since)
		if since < 1 || since > len(all) {
			if err == nil {
				t.Fatalf("Read(%d) = #%d, want an error", since, p.Seq)
			}
			continue
		}
		if err != nil || p.Seq != since || text != "@engineer hi" {
			t.Fatalf("Read(%d) = #%d %q, %v", since, p.Seq, text, err)
		}
	}
	// In a log of full segments, reading one post reads only its segment.
	s2, core2, c2 := longEnsemble(t, 1000, 10)
	core2.read = map[string]bool{}
	if p, _, err := s2.Read(ctx, c2, 601); err != nil || p.Seq != 601 {
		t.Fatal(p.Seq, err)
	}
	if len(core2.read) != 1 || !core2.read[segmentDoc(c2.ID, 4)] {
		t.Errorf("read %v, want only segment 4", core2.read)
	}
}
