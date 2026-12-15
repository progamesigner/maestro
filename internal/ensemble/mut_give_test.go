package ensemble

import (
	"context"
	"testing"
)

// Giving a task to the player who already holds it takes it from no one, so the notice names no previous owner.
func TestGiveTaskToItsOwnerHasNoPreviousOwner(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	s.AddTask(ctx, c.ID, "pm", "Build the cart", "")
	if _, _, _, err := s.GiveTask(ctx, c.ID, 1, "pm", "engineer"); err != nil {
		t.Fatal(err)
	}
	got, prev, c2, err := s.GiveTask(ctx, c.ID, 1, "pm", "engineer")
	if err != nil || got.Owner != "engineer" || prev != "" {
		t.Fatalf("give again = %+v, prev %q, %v; want no previous owner", got, prev, err)
	}
	if n := GiveNotice(c2, got, prev, "pm"); n != "@engineer task #1 is engineer's now: Build the cart" {
		t.Errorf("notice = %q", n)
	}
}
