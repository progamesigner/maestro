package ensemble

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
)

// appendConcurrently has writers post count messages each, every writer with its own copy of the ensemble as a
// separate baton process would have. mk makes the post; it returns the texts in the order each writer sent them.
func appendConcurrently(t *testing.T, s *Store, id string, writers, count int, mk func(w, i int) Post) [][]string {
	t.Helper()
	ctx := context.Background()
	sent := make([][]string, writers)
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for w := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := s.Load(ctx, id)
			if err != nil {
				errs <- err
				return
			}
			for i := range count {
				p := mk(w, i)
				if _, err := s.appendPost(ctx, c, p); err != nil {
					errs <- fmt.Errorf("writer %d post %d: %w", w, i, err)
					return
				}
				sent[w] = append(sent[w], p.Text)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	return sent
}

// checkLog checks the segments and every way of reading them against what the writers sent.
func checkLog(t *testing.T, s *Store, c *Ensemble, sent [][]string) {
	t.Helper()
	ctx := context.Background()
	total := 0
	for _, w := range sent {
		total += len(w)
	}
	// Segments: each starts where the one before ended, and only the newest is not full.
	next := 1
	var segs []segment
	for n := 1; ; n++ {
		g, ok, err := get[segment](ctx, s.Core, segmentDoc(c.ID, n))
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if g.First != next {
			t.Fatalf("segment %d starts at %d, want %d", n, g.First, next)
		}
		for i, p := range g.Posts {
			if p.Seq != g.First+i {
				t.Fatalf("segment %d holds #%d at %d", n, p.Seq, i)
			}
		}
		if len(g.Posts) > SegmentMaxPosts {
			t.Fatalf("segment %d holds %d posts", n, len(g.Posts))
		}
		before := segment{First: g.First, Posts: g.Posts[:max(len(g.Posts)-1, 0)]}
		if before.full() {
			t.Fatalf("segment %d took a post after it was full", n)
		}
		next += len(g.Posts)
		segs = append(segs, g)
	}
	for i, g := range segs[:len(segs)-1] {
		if !g.full() {
			t.Fatalf("segment %d rolled over before it was full", i+1)
		}
	}
	if next-1 != total {
		t.Fatalf("log holds %d posts, %d were sent", next-1, total)
	}

	all, err := s.Posts(ctx, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	pos := make([]int, len(sent))
	for i, p := range all {
		if p.Seq != i+1 {
			t.Fatalf("post %d has #%d", i, p.Seq)
		}
		if seen[p.Text] {
			t.Fatalf("%q is in the log twice", p.Text)
		}
		seen[p.Text] = true
		var w, k int
		fmt.Sscanf(p.Text, "w%d-%d", &w, &k)
		if k != pos[w] {
			t.Fatalf("writer %d: post %d came where %d was due", w, k, pos[w])
		}
		pos[w]++
	}
	// Reading from any point, across segment boundaries, returns the rest once and in order.
	r := rand.New(rand.NewPCG(uint64(total), 7))
	sinces := []int{0, 1, total - 1, total, total + 5}
	for _, g := range segs {
		sinces = append(sinces, g.First-2, g.First-1, g.First, g.First+len(g.Posts)-1)
	}
	for range 20 {
		sinces = append(sinces, r.IntN(total+1))
	}
	for _, since := range sinces {
		since = max(since, 0)
		want := all[min(since, total):]
		for name, read := range map[string]func(context.Context, *Ensemble, int) ([]Post, error){"Posts": s.Posts, "tail": s.tail} {
			got, err := read(ctx, c, since)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(want) || (len(got) > 0 && (got[0].Seq != want[0].Seq || got[len(got)-1].Seq != want[len(want)-1].Seq)) {
				t.Fatalf("%s(since %d) returned %d posts, want %d", name, since, len(got), len(want))
			}
			for i := range got {
				if got[i].Seq != want[i].Seq {
					t.Fatalf("%s(since %d)[%d] = #%d, want #%d", name, since, i, got[i].Seq, want[i].Seq)
				}
			}
		}
	}
}

func TestConcurrentAppendsRollOverByCount(t *testing.T) {
	s, _, c := newEnsemble(t)
	sent := appendConcurrently(t, s, c.ID, 6, 50, func(w, i int) Post {
		return Post{From: "pm", To: []string{"engineer"}, Text: fmt.Sprintf("w%d-%d", w, i), At: t0}
	})
	checkLog(t, s, c, sent)
	if c, _ = s.Load(context.Background(), c.ID); c.Segments != 2 {
		t.Fatalf("ensemble points at segment %d, want 2", c.Segments)
	}
}

func TestConcurrentAppendsRollOverBySize(t *testing.T) {
	s, core, c := newEnsemble(t)
	pad := strings.Repeat("p", 12000)
	sent := appendConcurrently(t, s, c.ID, 4, 25, func(w, i int) Post {
		return Post{From: "pm", To: []string{"engineer"}, Text: fmt.Sprintf("w%d-%d %s", w, i, pad), At: t0}
	})
	checkLog(t, s, c, sent)
	for _, name := range core.Names(segmentDoc(c.ID, 1)[:len(segmentDoc(c.ID, 1))-4]) {
		var g segment
		json.Unmarshal([]byte(core.Doc(name)), &g)
		if len(g.Posts) >= SegmentMaxPosts {
			t.Fatalf("%s rolled over by count, not size", name)
		}
	}
	if len(core.Names(segmentDoc(c.ID, 1)[:len(segmentDoc(c.ID, 1))-4])) < 2 {
		t.Fatal("100 posts of 12 KB stayed in one segment")
	}
}
