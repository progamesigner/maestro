package ensemble

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// wantNeeds computes undelivered counts and the posts to you the plain way, over every post given: a post to you
// is answered by a later post from you, not a notice, to its sender or to @all.
func wantNeeds(posts []Post, c *Ensemble, cur map[string]int) (map[string]int, []int) {
	undelivered := map[string]int{}
	for _, p := range posts {
		for name := range c.Players {
			if p.Seq > cur[name] && p.Addressed(name) {
				undelivered[name]++
			}
		}
	}
	var toYou []int
	for i, p := range posts {
		if p.From == You || !slices.Contains(p.To, You) {
			continue
		}
		if !slices.ContainsFunc(posts[i+1:], func(r Post) bool {
			return r.From == You && !r.Notice && (slices.Contains(r.To, p.From) || slices.Contains(r.To, "all"))
		}) {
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
		{"one player far behind", 1000, 10, 450, 1000, []int{1, 2}},
		{"you never posted", 1500, 0, -1, NeedsLookback, []int{1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, core, c := longEnsemble(t, tc.posts, tc.youEvery)
			if tc.engineer >= 0 {
				update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
					cur.At["engineer"] = tc.engineer
					return nil
				})
			}
			all, err := s.Posts(ctx, c, 0)
			if err != nil {
				t.Fatal(err)
			}
			cur, _, _ := get[cursorState](ctx, core, cursorDoc(c.ID))
			undelivered, toYou := wantNeeds(all[len(all)-tc.window:], c, cur.At)

			core.read = map[string]bool{}
			snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range tc.unread {
				if core.read[segmentDoc(c.ID, n)] {
					t.Errorf("read segment %d", n)
				}
			}
			for _, m := range snap.Players {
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

// Your answers to some players leave older questions from the others waiting: the snapshot reads back past them.
func TestSnapshotKeepsAQuestionOnlyOthersWereAnswered(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	if _, err := s.Post(ctx, c, "qa", "@you may I test the cart now?"); err != nil {
		t.Fatal(err)
	}
	for i := range 300 {
		from, to := "pm", "@engineer"
		if i%2 == 1 {
			from, to = "engineer", "@pm"
		}
		s.Post(ctx, c, from, to+" step")
	}
	s.Post(ctx, c, "pm", "@you ship it?")
	s.Notice(ctx, c, You, "", "@qa task #1 is yours: Test the cart.") // a notice answers no one
	s.Post(ctx, c, You, "@pm yes")
	last, _ := s.Post(ctx, c, You, "@engineer thanks")
	// Everything is delivered, so only your answers decide how far back the snapshot reads.
	update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
		cur.At = map[string]int{"pm": last.Seq, "engineer": last.Seq, "qa": last.Seq}
		return nil
	})
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, n := range snap.NeedsYou {
		if n.Type == NeedPost {
			got = append(got, n.Seq)
		}
	}
	if !slices.Equal(got, []int{1}) {
		t.Fatalf("posts to you = %v, want qa's #1 only", got)
	}
}

// A removed player's unanswered question stays under needs: answering everyone still here does not answer it.
func TestSnapshotKeepsARemovedPlayersQuestion(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "qa", "@you still waiting")
	for range 110 {
		s.Post(ctx, c, "pm", "@engineer hi")
	}
	s.Post(ctx, c, You, "@pm yes")
	last, _ := s.Post(ctx, c, You, "@engineer yes")
	if _, err := s.Remove(ctx, c.ID, "qa"); err != nil {
		t.Fatal(err)
	}
	update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
		cur.At = map[string]int{"pm": last.Seq, "engineer": last.Seq}
		return nil
	})
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range snap.NeedsYou {
		if n.Type == NeedPost && n.Seq == 1 {
			return
		}
	}
	t.Fatalf("qa's unanswered #1 is missing: %+v", snap.NeedsYou)
}

// How many posts a snapshot shows does not change what counts as undelivered or waiting on you.
func TestSnapshotNeedsDoNotDependOnShownPosts(t *testing.T) {
	s, core, c := longEnsemble(t, 1500, 0)
	ctx := context.Background()
	update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
		cur.At = map[string]int{}
		return nil
	})
	a, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID, Posts: 1000})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID, Posts: 1500})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Posts) != 1500 {
		t.Errorf("--posts 1500 showed %d posts", len(b.Posts))
	}
	for i := range a.Players {
		if a.Players[i].Undelivered != b.Players[i].Undelivered {
			t.Errorf("%s undelivered: %d with --posts 1000, %d with --posts 1500", a.Players[i].Name, a.Players[i].Undelivered, b.Players[i].Undelivered)
		}
	}
	if len(a.NeedsYou) != len(b.NeedsYou) {
		t.Errorf("needs_you: %d with --posts 1000, %d with --posts 1500", len(a.NeedsYou), len(b.NeedsYou))
	}
}

func TestActivityLookback(t *testing.T) {
	s, core, c := longEnsemble(t, 1500, 1)
	ctx := t.Context()
	s.Now = func() time.Time { return t0.Add(-time.Hour) }
	if _, err := s.AddTask(ctx, c.ID, "pm", "cart", "engineer"); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return t0 }
	for _, at := range []time.Time{t0.Add(-time.Hour), t0} {
		core.Report("t2", hc.AgentStatus{State: "done"}, at)
		core.Report("t2", hc.AgentStatus{State: "working"}, at)
		core.read = map[string]bool{}
		if _, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID, Posts: 1}); err != nil {
			t.Fatal(err)
		}
		if core.read[segmentDoc(c.ID, 1)] || at == t0 && core.read[segmentDoc(c.ID, 4)] {
			t.Errorf("unbounded lookup at %v: %v", at, core.read)
		}
	}
}
