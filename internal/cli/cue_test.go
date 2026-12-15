package cli

import (
	"context"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/ensemble"
)

// TestCueSaysWhatBecameOfEachRecipient: a post another deliverer already typed in is not "waiting", and a
// busy player is told apart from one Maestro cannot reach at all.
func TestCueSaysWhatBecameOfEachRecipient(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	h.core.AddTerminal("t3", nil)
	h.ok("add", "qa", "--agent", "agy", "--terminal", "t3")
	h.core.Statuses["t3"] = "working"
	h.ok("add", "ux", "--agent", "pi")
	ctx := context.Background()
	other := &ensemble.Store{Core: h.core, Now: func() time.Time { return time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) }}
	fired := false
	h.core.BeforeGet = func(name string) {
		if name == "maestro-v2-"+id+"-cur" && !fired {
			fired = true // the courier types the post into the engineer just before the cue tries
			c, err := other.Load(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			other.Deliver(ctx, c, "engineer")
		}
	}
	out := h.ok("cue", "@engineer @qa @ux hello")
	want := "Posted #1. Already delivered to engineer by the courier or another baton. Queued until idle: qa (working). No courier runs, so send it again once they are idle, or start one: baton courier. Waiting: ux (no terminal or status).\n"
	if out != want {
		t.Fatalf("cue said %q\nwant      %q", out, want)
	}
	if sent := h.core.SentTo("t2"); len(sent) != 1 {
		t.Fatalf("engineer got %q", sent)
	}
}

func TestCueBehindAnotherDelivery(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	ctx := context.Background()
	doc := "maestro-v2-" + id + "-cur"
	d, _ := h.core.DocGet(ctx, doc)
	held := map[string]any{"at": map[string]int{}, "claims": map[string]any{
		"engineer": map[string]any{"holder": "courier", "until": "2026-12-13T10:00:15Z"},
	}}
	if _, err := h.core.DocSet(ctx, doc, held, d.Version); err != nil {
		t.Fatal(err)
	}
	if out := h.ok("cue", "@engineer hello"); out != "Posted #1. Queued behind another delivery: engineer.\n" {
		t.Fatalf("cue said %q", out)
	}
	if sent := h.core.SentTo("t2"); len(sent) != 0 {
		t.Fatalf("typed in while another delivery held the engineer: %q", sent)
	}
}

// TestCueCountsTextThatWentInAsDelivered: the claim was taken over between the send and the cursor write, so
// the cursor still sits before the post. The text did go in.
func TestCueCountsTextThatWentInAsDelivered(t *testing.T) {
	p := ensemble.Post{Seq: 3}
	note := deliveryNote(p, []ensemble.Delivery{{Player: "engineer", Posts: 1, Status: "idle", Cursor: 2}}, func() string { return "" })
	if note != " Delivered to engineer." {
		t.Fatalf("note = %q", note)
	}
}
