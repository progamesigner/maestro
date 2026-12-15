package ensemble

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

func TestRecentReadsAcrossSegmentsNewestBack(t *testing.T) {
	s, hub, c := newEnsemble(t)
	ctx := context.Background()
	total := 2*SegmentMaxPosts + 10
	for i := range total {
		from, to := "pm", "engineer"
		if i%3 == 0 {
			from, to = "engineer", "qa"
		}
		if _, err := s.Post(ctx, c, from, fmt.Sprintf("@%s note %d", to, i+1)); err != nil {
			t.Fatal(err)
		}
	}
	c, _ = s.Load(ctx, c.ID)

	var read []string
	hooked := &Store{Core: getHook{hub, func(name string) { read = append(read, name) }}}
	posts, err := hooked.Recent(ctx, c, 0, 5, nil)
	if err != nil || len(posts) != 5 || posts[0].Seq != total-4 || posts[4].Seq != total {
		t.Fatalf("newest 5 = %d posts, %v", len(posts), err)
	}
	if slices.Contains(read, segmentDoc(c.ID, 1)) || slices.Contains(read, segmentDoc(c.ID, 2)) {
		t.Fatalf("read %v for the newest 5", read)
	}

	// A filter that matches across segments keeps order and the limit.
	posts, _ = s.Recent(ctx, c, 0, 0, func(p Post) bool { return p.From == "engineer" })
	if len(posts) != (total+2)/3 || posts[0].Seq != 1 || !slices.IsSortedFunc(posts, func(a, b Post) int { return a.Seq - b.Seq }) {
		t.Fatalf("engineer's posts = %d, first %+v", len(posts), posts[0])
	}
	posts, _ = s.Recent(ctx, c, 0, 3, func(p Post) bool { return strings.HasSuffix(p.Text, "0") })
	if len(posts) != 3 || posts[2].Text != fmt.Sprintf("@engineer note %d", total) {
		t.Fatalf("grep-like = %+v", posts)
	}

	// --since bounds the read from below.
	posts, _ = s.Recent(ctx, c, total-2, 50, nil)
	if len(posts) != 2 || posts[0].Seq != total-1 {
		t.Fatalf("since = %+v", posts)
	}
	if posts, _ := s.Recent(ctx, c, total, 50, nil); len(posts) != 0 {
		t.Fatalf("since the end = %+v", posts)
	}
}

func TestRecentOnAnEmptyLog(t *testing.T) {
	s, _, c := newEnsemble(t)
	if posts, err := s.Recent(context.Background(), c, 0, 50, nil); err != nil || len(posts) != 0 {
		t.Fatalf("empty = %+v, %v", posts, err)
	}
}

// getHook is a core that runs a function before a document read.
type getHook struct {
	*hctest.Core
	before func(name string)
}

func (g getHook) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	if g.before != nil {
		g.before(name)
	}
	return g.Core.DocGet(ctx, name)
}
