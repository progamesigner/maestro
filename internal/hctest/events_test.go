package hctest

import (
	"context"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
)

// TestOverflowReportsMissed: like the real core, a subscriber that falls behind is told it missed events.
func TestOverflowReportsMissed(t *testing.T) {
	c := New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch, err := c.Subscribe(ctx, hc.Watch{Docs: []string{"d"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 1000 {
		if _, err := c.DocSet(ctx, "d", i, uint64(i)); err != nil {
			t.Fatal(err)
		}
	}
	var last hc.Event
	for len(ch) > 0 {
		last = <-ch
	}
	if last.Type != "missed" {
		t.Fatalf("the last event of an overflowed subscription is %q, want missed", last.Type)
	}
	c.DocSet(ctx, "d", "after", 1000)
	if e := <-ch; e.Type != "doc" {
		t.Fatalf("after catching up, got %q, want doc", e.Type)
	}
}
