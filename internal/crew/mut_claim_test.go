package crew

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// A deliverer that finds the member claimed, and the posts it read already delivered by the holder, asks the
// holder for nothing: a needless request makes the holder read the log again and wakes every panel.
func TestBusyDelivererWithNothingNewAsksNothing(t *testing.T) {
	s, core, c := newCrew(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	raced := false
	core.BeforeSet = func(name string) {
		if name != cursorDoc(c.ID) || raced {
			return
		}
		raced = true // the holder claimed engineer and typed #1 between our read of the log and our claim
		update(context.Background(), core, name, func(cur *cursorState, _ bool) error {
			cur.At = map[string]int{"engineer": 1}
			cur.setClaim("engineer", claim{Holder: "other", Until: t0.Add(time.Second)})
			return nil
		})
	}
	d := s.Deliver(ctx, c, "engineer")
	core.BeforeSet = nil
	if !raced || !d.Busy || d.Posts != 0 {
		t.Fatalf("raced %v, delivery = %+v; want busy with nothing sent", raced, d)
	}
	var cur cursorState
	json.Unmarshal([]byte(core.Doc(cursorDoc(c.ID))), &cur)
	if cl := cur.Claims["engineer"]; cl.Holder != "other" || cl.More {
		t.Fatalf("claim = %+v, want other's with no request to look again", cl)
	}
}
