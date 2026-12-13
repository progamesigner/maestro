package crew

import (
	"context"
	"testing"
)

// An agent that turns blocked between Deliver's status read and the send gets nothing, and the post stays
// undelivered so the next delivery brings it once.
func TestDeliverHoldsPostsWhenStatusChangesBeforeSend(t *testing.T) {
	s, core, c := newCrew(t)
	ctx := context.Background()
	if _, err := s.Post(ctx, c, "pm", "@engineer one"); err != nil {
		t.Fatal(err)
	}
	cursorsBefore := core.Doc(cursorDoc(c.ID))
	core.BeforeSend = func(terminal string) {
		core.BeforeSend = nil
		core.SetStatus(terminal, "blocked")
	}
	d := s.Deliver(ctx, c, "engineer")
	if d.Posts != 0 || d.Err == nil {
		t.Fatalf("delivery = %+v", d)
	}
	if sent := core.SentTo("t2"); len(sent) != 0 {
		t.Fatalf("typed into a blocked agent: %q", sent)
	}
	if got := core.Doc(cursorDoc(c.ID)); got != cursorsBefore && got != `{"engineer":0}` {
		t.Fatalf("cursors moved to %s", got)
	}
	core.SetStatus("t2", "idle")
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 1 || d.Err != nil {
		t.Fatalf("retry = %+v", d)
	}
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 0 || len(core.SentTo("t2")) != 1 {
		t.Fatal("delivered twice")
	}
}
