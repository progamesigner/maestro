package ensemble

import (
	"context"
	"strings"
	"testing"
)

func TestGiveTask(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	s.AddTask(ctx, c.ID, "pm", "Build the cart", "")
	got, prev, c2, err := s.GiveTask(ctx, c.ID, 1, "pm", "engineer")
	if err != nil || got.State != Claimed || got.Owner != "engineer" || prev != "" {
		t.Fatalf("give open = %+v, prev %q, %v", got, prev, err)
	}
	if n := GiveNotice(c2, got, prev, "pm"); n != "@engineer task #1 is engineer's now: Build the cart" {
		t.Errorf("notice = %q", n)
	}
	got, prev, c2, err = s.GiveTask(ctx, c.ID, 1, You, "qa")
	if err != nil || got.Owner != "qa" || prev != "engineer" {
		t.Fatalf("give claimed = %+v, prev %q, %v", got, prev, err)
	}
	if n := GiveNotice(c2, got, prev, You); n != "@qa @engineer @pm task #1 is qa's now (was engineer's): Build the cart" {
		t.Errorf("notice = %q", n)
	}
	for _, tc := range []struct{ by, to, want string }{
		{"engineer", "engineer", "only the conductor (pm) or you can give a task"},
		{"pm", "ghost", "ghost is not in the ensemble"},
	} {
		if _, _, _, err := s.GiveTask(ctx, c.ID, 1, tc.by, tc.to); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("give by %s to %s: %v, want %q", tc.by, tc.to, err, tc.want)
		}
	}
	s.FinishTask(ctx, c.ID, 1, "qa", "")
	if _, _, _, err := s.GiveTask(ctx, c.ID, 1, "pm", "engineer"); err == nil || !strings.Contains(err.Error(), "reopen it first") {
		t.Errorf("give done: %v", err)
	}
}

func TestReopenTask(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	s.AddTask(ctx, c.ID, "pm", "Build the cart", "engineer")
	if _, _, err := s.ReopenTask(ctx, c.ID, 1, "pm", ""); err == nil || !strings.Contains(err.Error(), "task #1 is claimed, not done") {
		t.Errorf("reopen claimed: %v", err)
	}
	s.FinishTask(ctx, c.ID, 1, "engineer", "reducer merged")
	got, c2, err := s.ReopenTask(ctx, c.ID, 1, "qa", " totals are off ") // qa reviews: readonly
	if err != nil || got.State != Claimed || got.Owner != "engineer" || got.Note != "totals are off" {
		t.Fatalf("reopen = %+v, %v", got, err)
	}
	if n := ReopenNotice(c2, got, "qa"); n != "@engineer @pm task #1 reopened: totals are off" {
		t.Errorf("notice = %q", n)
	}
	if n := ReopenNotice(c2, Task{ID: 1, Title: "Build the cart", Owner: "engineer"}, "engineer"); n != "@pm task #1 reopened: Build the cart" {
		t.Errorf("notice without a note = %q", n)
	}

	// A shared player that neither owns nor leads may not reopen someone else's task.
	s.AddTask(ctx, c.ID, "pm", "Test the cart", "qa")
	s.FinishTask(ctx, c.ID, 2, "qa", "")
	if _, _, err := s.ReopenTask(ctx, c.ID, 2, "engineer", ""); err == nil || !strings.Contains(err.Error(), "only qa, the conductor (pm), you or a readonly player") {
		t.Errorf("reopen by engineer: %v", err)
	}
	// The reopen note replaces the done note, so a reopen without one leaves none.
	s.FinishTask(ctx, c.ID, 1, "engineer", "fixed the totals")
	if got, _, _ := s.ReopenTask(ctx, c.ID, 1, You, ""); got.Note != "" {
		t.Errorf("reopen without a note kept %q", got.Note)
	}
	for _, who := range []string{"qa", "pm", You} {
		s.FinishTask(ctx, c.ID, 2, "qa", "")
		if _, _, err := s.ReopenTask(ctx, c.ID, 2, who, ""); err != nil {
			t.Errorf("reopen by %s: %v", who, err)
		}
	}
}

// A reopen note is cleaned and capped like a done note.
func TestReopenNoteIsCappedAndCleaned(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	s.AddTask(ctx, c.ID, "pm", "Build the cart", "engineer")
	s.FinishTask(ctx, c.ID, 1, "engineer", "")
	long := strings.Repeat("x", MaxNote+1)
	if _, _, err := s.ReopenTask(ctx, c.ID, 1, "pm", long); err == nil || !strings.Contains(err.Error(), "the limit is") {
		t.Errorf("reopen with a long note: %v", err)
	}
	got, _, err := s.ReopenTask(ctx, c.ID, 1, "pm", " totals\x1b[31m are off ")
	if err != nil || got.Note != "totals[31m are off" {
		t.Fatalf("reopen = %q, %v", got.Note, err)
	}
}

func TestReopenRespectsTheOpenTaskCap(t *testing.T) {
	open := MaxOpenTasks
	MaxOpenTasks = 2
	t.Cleanup(func() { MaxOpenTasks = open })
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	for _, title := range []string{"one", "two"} {
		task, _ := s.AddTask(ctx, c.ID, "pm", title, "engineer")
		s.FinishTask(ctx, c.ID, task.ID, "engineer", "")
	}
	s.AddTask(ctx, c.ID, "pm", "three", "")
	if _, _, err := s.ReopenTask(ctx, c.ID, 1, "pm", ""); err != nil {
		t.Fatalf("reopen below the cap: %v", err)
	}
	// At the cap a new reopen is refused.
	if _, _, err := s.ReopenTask(ctx, c.ID, 2, "pm", ""); err == nil || !strings.Contains(err.Error(), "open tasks") {
		t.Errorf("reopen at the cap: %v", err)
	}
	// A task added between the reopen's read and its write fills the cap; the retried write is refused.
	s.FinishTask(ctx, c.ID, 1, "engineer", "")
	added := false
	core.BeforeSet = func(name string) {
		if name == ensembleDoc(c.ID) && !added {
			added = true
			if _, err := s.AddTask(ctx, c.ID, "pm", "four", ""); err != nil {
				t.Errorf("racing add: %v", err)
			}
		}
	}
	if _, _, err := s.ReopenTask(ctx, c.ID, 2, "pm", ""); err == nil || !strings.Contains(err.Error(), "open tasks") {
		t.Errorf("reopen racing an add past the cap: %v", err)
	}
}
