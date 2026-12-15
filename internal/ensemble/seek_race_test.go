package ensemble

import (
	"context"
	"fmt"
	"testing"
)

// A seek that skips a short segment, which then fills before its successor is read, still finds the post.
func TestPostsAfterASegmentThatFilledDuringTheSeek(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	for range 199 {
		if _, err := s.Post(ctx, c, "pm", "@engineer hi"); err != nil {
			t.Fatal(err)
		}
	}
	fired := false
	s.Core = getHook{Core: core, before: func(name string) {
		if !fired && name == segmentDoc(c.ID, 2) {
			fired = true
			writer := &Store{Core: core}
			for range 2 {
				if _, err := writer.Post(ctx, c, "pm", "@engineer new"); err != nil {
					t.Fatal(err)
				}
			}
		}
	}}
	got, err := s.Posts(ctx, c, 199)
	if err != nil || len(got) != 2 || got[0].Seq != 200 || got[1].Seq != 201 {
		t.Fatalf("Posts(199) = %d posts, %v; want #200 and #201", len(got), err)
	}
}

// Segments cut short by size cost O(log segments) reads to seek, not one read per segment. Small posts in short
// segments stand in for big posts: the reader only sees how many posts each segment holds.
func TestSeekOverSizeCutSegmentsIsLogarithmic(t *testing.T) {
	ctx := context.Background()
	for _, total := range []int{100, 1000, 10000} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			s, core, c := newEnsemble(t)
			segments, seq := 0, 1
			for n := 1; seq <= total; n++ {
				g := segment{First: seq}
				for range 1 + n%7 {
					if seq > total {
						break
					}
					g.Posts = append(g.Posts, Post{Seq: seq, From: "pm", To: []string{"engineer"}, Text: "p", At: t0})
					seq++
				}
				if _, err := core.DocSet(ctx, segmentDoc(c.ID, n), g, 0); err != nil {
					t.Fatal(err)
				}
				segments = n
			}
			c.Segments = segments // as Post records it
			budget := 4
			for n := 1; n < segments; n *= 2 {
				budget += 2
			}
			counted := &countingCore{Core: core}
			s.Core = counted
			for _, seq := range []int{1, total / 2, total} {
				counted.read = map[string]bool{}
				p, _, err := s.Read(ctx, c, seq)
				if err != nil || p.Seq != seq {
					t.Fatalf("Read(%d) = #%d, %v", seq, p.Seq, err)
				}
				if len(counted.read) > budget {
					t.Errorf("Read(%d) over %d segments read %d documents, want at most %d", seq, segments, len(counted.read), budget)
				}
			}
			// Reading the newest posts, as delivery does, costs the same at any length.
			for _, since := range []int{total - 1, total} {
				counted.read = map[string]bool{}
				if got, err := s.Posts(ctx, c, since); err != nil || len(got) != total-since {
					t.Fatalf("Posts(%d) = %d posts, %v", since, len(got), err)
				}
				if len(counted.read) > 4 {
					t.Errorf("Posts(%d) read %d documents, want at most 4", since, len(counted.read))
				}
			}
		})
	}
}
