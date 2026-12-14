package hctest

import (
	"context"
	"encoding/json"
	"sync"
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

// TestEventsKeepTheOrderOfChanges: the real core delivers events in order, so racing writers must not make a
// subscriber hear version n+1 before n.
func TestEventsKeepTheOrderOfChanges(t *testing.T) {
	c := New()
	ctx := t.Context()
	ch, err := c.Subscribe(ctx, hc.Watch{Docs: []string{"d"}})
	if err != nil {
		t.Fatal(err)
	}
	<-ch // subscribed
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 40 {
				for {
					d, _ := c.DocGet(ctx, "d")
					if _, err := c.DocSet(ctx, "d", 1, d.Version); err == nil {
						break
					}
				}
			}
		})
	}
	wg.Wait()
	var prev uint64
	for len(ch) > 0 {
		e := <-ch
		var d struct{ Version uint64 }
		json.Unmarshal(e.Data, &d)
		if d.Version != prev+1 {
			t.Fatalf("heard version %d after %d", d.Version, prev)
		}
		prev = d.Version
	}
	if prev != 160 {
		t.Fatalf("heard up to version %d, want 160", prev)
	}
}

// TestEventDataAsTheRealCore: the payloads herdr-core 0.1.23 sent for a labels change, a status change and a
// kill (captured from a scratch core).
func TestEventDataAsTheRealCore(t *testing.T) {
	c := New()
	ctx := t.Context()
	c.AddTerminal("t1", map[string]string{"p": "1"})
	ch, _ := c.Subscribe(ctx, hc.Watch{Labels: map[string]string{"p": "1"}})
	<-ch
	c.Label(ctx, "t1", map[string]string{"q": "2"})
	c.SetStatus("t1", "working")
	c.Kill(ctx, "t1")
	c.Emit("t1", "turn", map[string]any{"state": nil, "turn": 1})
	want := []struct{ typ, keys string }{
		{"labels", `{"labels":{"p":"1","q":"2"}}`},
		{"status", `{"records":{},"reported":true,"status":{"state":"working"},"status_ms":0}`},
		{"status", `{"records":{},"reported":true,"status":null,"status_ms":0}`},
		{"finished", "exit_code finished_ms reason signal"},
		{"turn", `{"state":null,"turn":1}`},
	}
	for _, w := range want {
		e := <-ch
		if e.Type != w.typ || e.Terminal != "t1" {
			t.Fatalf("event %+v, want %s for t1", e, w.typ)
		}
		if w.typ == "finished" {
			var d map[string]any
			json.Unmarshal(e.Data, &d)
			if len(d) != 4 || d["reason"] != "killed" {
				t.Errorf("finished data %s, want %s", e.Data, w.keys)
			}
			continue
		}
		if string(e.Data) != w.keys {
			t.Errorf("%s data %s, want %s", w.typ, e.Data, w.keys)
		}
	}
}
