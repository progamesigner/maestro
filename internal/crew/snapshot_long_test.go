package crew

import (
	"context"
	"slices"
	"testing"
)

// wantNeeds computes undelivered counts and the posts to you the plain way, over every post given.
func wantNeeds(posts []Post, c *Crew, cur cursors) (map[string]int, []int) {
	undelivered := map[string]int{}
	answered := 0
	for _, p := range posts {
		for name := range c.Members {
			if p.Seq > cur[name] && p.Addressed(name) {
				undelivered[name]++
			}
		}
		if p.From == You {
			answered = p.Seq
		}
	}
	var toYou []int
	for _, p := range posts {
		if p.Seq > answered && p.From != You && slices.Contains(p.To, You) {
			toYou = append(toYou, p.Seq)
		}
	}
	return undelivered, toYou
}

func TestSnapshotReadsBackOnlyAsFarAsItNeeds(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name            string
		posts, youEvery int
		engineer        int // the engineer's cursor; -1 leaves it five posts behind
		window          int // how many of the newest posts the needs come from
		unread          []int
	}{
		{"cursors near the head", 1000, 10, -1, 1000, []int{1, 2, 3, 4}},
		{"one member far behind", 1000, 10, 450, 1000, []int{1, 2}},
		{"you never posted", 1500, 0, -1, NeedsLookback, []int{1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, core, c := longCrew(t, tc.posts, tc.youEvery)
			if tc.engineer >= 0 {
				update(ctx, core, cursorDoc(c.ID), func(cur *cursors, _ bool) error {
					(*cur)["engineer"] = tc.engineer
					return nil
				})
			}
			all, err := s.Posts(ctx, c, 0)
			if err != nil {
				t.Fatal(err)
			}
			cur, _, _ := get[cursors](ctx, core, cursorDoc(c.ID))
			undelivered, toYou := wantNeeds(all[len(all)-tc.window:], c, cur)

			core.read = map[string]bool{}
			snap, err := s.Snapshot(ctx, core, SnapshotOptions{Crew: c.ID})
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range tc.unread {
				if core.read[segmentDoc(c.ID, n)] {
					t.Errorf("read segment %d", n)
				}
			}
			for _, m := range snap.Members {
				if m.Undelivered != undelivered[m.Name] {
					t.Errorf("%s undelivered = %d, want %d", m.Name, m.Undelivered, undelivered[m.Name])
				}
			}
			var got []int
			for _, n := range snap.NeedsYou {
				if n.Type == NeedPost {
					got = append(got, n.Seq)
				}
			}
			if !slices.Equal(got, toYou) {
				t.Errorf("posts to you = %v, want %v", got, toYou)
			}
			if snap.LastSeq != tc.posts || len(snap.Posts) != DefaultSnapshotPosts || snap.Posts[0].Seq != tc.posts-DefaultSnapshotPosts+1 {
				t.Errorf("last_seq %d, %d posts from #%d", snap.LastSeq, len(snap.Posts), snap.Posts[0].Seq)
			}
		})
	}
}
