package ensemble

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// A deliverer that finds the player claimed, and the posts it read already delivered by the holder, asks the
// holder for nothing: a needless request makes the holder read the log again and wakes every panel.
func TestBusyDelivererWithNothingNewAsksNothing(t *testing.T) {
	s, core, c := newEnsemble(t)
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

// A deliverer whose claim was taken over while it typed stops there: it neither asks the taker to look again
// nor reports the player busy, since its own post went in.
func TestDelivererThatLostItsClaimStops(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	core.BeforeSend = func(string, string) {
		core.BeforeSend = nil
		update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
			cur.setClaim("engineer", claim{Holder: "taker", Until: t0.Add(time.Minute)})
			return nil
		})
	}
	d := s.Deliver(ctx, c, "engineer")
	var cur cursorState
	json.Unmarshal([]byte(core.Doc(cursorDoc(c.ID))), &cur)
	if d.Busy || d.Posts != 1 || cur.Claims["engineer"].Holder != "taker" || cur.Claims["engineer"].More {
		t.Fatalf("delivery = %+v, claim = %+v; want one post, not busy, and the taker's claim left alone", d, cur.Claims["engineer"])
	}
}
