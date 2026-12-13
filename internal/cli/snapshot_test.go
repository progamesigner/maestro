package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/crew"
)

func TestSnapshotCommand(t *testing.T) {
	h := newHarness(t)
	if out := h.ok("snapshot", "--json"); !strings.Contains(out, `"crew":null`) || !strings.Contains(out, `"members":[]`) {
		t.Fatalf("no crew: %s", out)
	}
	if out := h.ok("snapshot"); !strings.Contains(out, "No crew is open") {
		t.Fatalf("no crew, human: %s", out)
	}
	h.crew()
	h.core.SetStatus("t2", "blocked")
	h.ok("cue", "@you ship it?")
	out := h.ok("snapshot")
	for _, want := range []string{"Checkout (crew ", "Needs you (2):", "! engineer is waiting for you", "@ #1 from pm: @you ship it?", "Members: engineer blocked, pm working"} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	var snap crew.Snapshot
	if err := json.Unmarshal([]byte(h.ok("snapshot", "--json", "--posts", "1")), &snap); err != nil || snap.Crew == nil || len(snap.Posts) != 1 || snap.Me != "pm" {
		t.Fatalf("snapshot --json = %+v, %v", snap, err)
	}
}
