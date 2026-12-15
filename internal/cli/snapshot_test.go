package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

func TestSnapshotCommand(t *testing.T) {
	h := newHarness(t)
	if out := h.ok("snapshot", "--json"); !strings.Contains(out, `"crew":null`) || !strings.Contains(out, `"members":[]`) {
		t.Fatalf("no ensemble: %s", out)
	}
	if out := h.ok("snapshot"); !strings.Contains(out, "No ensemble is open") {
		t.Fatalf("no ensemble, human: %s", out)
	}
	h.crew()
	h.core.SetStatus("t2", "blocked")
	h.ok("cue", "@you ship it?")
	out := h.ok("snapshot")
	for _, want := range []string{"Checkout (ensemble ", "Needs you (2):", "! engineer is waiting for you", "@ #1 from pm: @you ship it?", "Players: engineer blocked, pm working"} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	var snap crew.Snapshot
	if err := json.Unmarshal([]byte(h.ok("snapshot", "--json", "--posts", "1")), &snap); err != nil || snap.Crew == nil || len(snap.Posts) != 1 || snap.Me != "pm" {
		t.Fatalf("snapshot --json = %+v, %v", snap, err)
	}
}

func TestStatusListsWhatNeedsYou(t *testing.T) {
	h := newHarness(t)
	h.crew()
	if out := h.ok("status"); !strings.Contains(out, "Nothing needs you.") {
		t.Fatalf("status with nothing to do:\n%s", out)
	}
	h.ok("cue", "@you ship it?")
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("cue", "@you which flag?")
	h.env["HC_TERMINAL_ID"] = ""
	h.ok("cue", "@pm yes")
	out := h.ok("status")
	if !strings.Contains(out, "Needs you (1):\n  @ #2 from engineer: @you which flag?") || strings.Contains(out, "#1 from pm") {
		t.Fatalf("status should list only engineer's unanswered post:\n%s", out)
	}
}

func TestNeedsSayHowLongTheyWaited(t *testing.T) {
	h := newHarness(t)
	h.crew()
	now := h.with(nil, nil).Now()
	h.core.Report("t2", hc.AgentStatus{State: "blocked", Kind: "permission", Msg: "run npm test"}, now.Add(-12*time.Minute))
	h.core.Report("t1", hc.AgentStatus{State: "idle"}, now.Add(-125*time.Minute))
	out := h.ok("status")
	for _, want := range []string{"! engineer is waiting for you: permission run npm test (12m)", "○ pm has been idle for 2h05m"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}
