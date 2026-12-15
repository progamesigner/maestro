package ensemble

import (
	"context"
	"encoding/json"
	"testing"
)

// An agent that turns blocked between Deliver's status read and the send gets nothing, and the post stays
// undelivered so the next delivery brings it once.
func TestDeliverHoldsPostsWhenStatusChangesBeforeSend(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	if _, err := s.Post(ctx, c, "pm", "@engineer one"); err != nil {
		t.Fatal(err)
	}
	core.BeforeSend = func(terminal, _ string) {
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
	var cur cursorState
	if err := json.Unmarshal([]byte(core.Doc(cursorDoc(c.ID))), &cur); err != nil || cur.At["engineer"] != 0 || len(cur.Claims) != 0 {
		t.Fatalf("cursors moved or a claim stayed: %+v, %v", cur, err)
	}
	core.SetStatus("t2", "idle")
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 1 || d.Err != nil {
		t.Fatalf("retry = %+v", d)
	}
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 0 || len(core.SentTo("t2")) != 1 {
		t.Fatal("delivered twice")
	}
}
