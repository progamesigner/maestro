package ensemble

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func typedSeqs(t *testing.T, s *Store, c *Ensemble, name, terminal string) []int {
	t.Helper()
	posts, err := s.LastTyped(context.Background(), c, name, terminal)
	if err != nil {
		t.Fatal(err)
	}
	var seqs []int
	for _, p := range posts {
		seqs = append(seqs, p.Seq)
	}
	return seqs
}

// A post typed in with a long run of others' posts is still the last one typed, however far the cursor moved.
func TestLastTypedFindsAPostAmongOthers(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer the one for you")
	for i := range 2*SegmentMaxPosts + 5 {
		s.Post(ctx, c, "engineer", fmt.Sprintf("@pm note %d", i))
	}
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 1 || d.Err != nil {
		t.Fatalf("delivery = %+v", d)
	}
	gets := 0
	core.BeforeGet = func(string) { gets++ }
	if got := typedSeqs(t, s, c, "engineer", "t2"); !slices.Equal(got, []int{1}) {
		t.Errorf("last typed = %v, want [1]", got)
	}
	if gets > 3 {
		t.Errorf("LastTyped read %d documents for one post", gets)
	}
}

func TestLastTypedKeepsTheNewestInOrder(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	for i := range KeepTyped + 2 {
		s.Post(ctx, c, "pm", fmt.Sprintf("@engineer step %d", i))
		s.Post(ctx, c, "pm", "@qa not for engineer")
		if d := s.Deliver(ctx, c, "engineer"); d.Posts != 1 || d.Err != nil {
			t.Fatalf("delivery %d = %+v", i, d)
		}
	}
	if got, want := typedSeqs(t, s, c, "engineer", "t2"), []int{5, 7, 9, 11, 13}; !slices.Equal(got, want) {
		t.Errorf("last typed = %v, want %v", got, want)
	}
}

// What went into one terminal is never listed for another, as when a player is removed and added again.
func TestLastTypedBelongsToOneTerminal(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer for t2")
	s.Deliver(ctx, c, "engineer")
	if got := typedSeqs(t, s, c, "engineer", "t9"); got != nil {
		t.Errorf("a new terminal that got nothing lists %v", got)
	}
	c.Players["engineer"].Terminal = "t9"
	core.Statuses["t9"] = "idle"
	s.Post(ctx, c, "pm", "@engineer for t9")
	s.Deliver(ctx, c, "engineer")
	if got := typedSeqs(t, s, c, "engineer", "t9"); !slices.Equal(got, []int{2}) {
		t.Errorf("t9 lists %v, want [2]", got)
	}
	if got := typedSeqs(t, s, c, "engineer", "t2"); got != nil {
		t.Errorf("t2 lists %v after t9 took over", got)
	}
}
