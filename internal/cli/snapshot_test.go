package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
)

func TestSnapshotCommand(t *testing.T) {
	h := newHarness(t)
	if out := h.ok("snapshot", "--json"); !strings.Contains(out, `"ensemble":null`) || !strings.Contains(out, `"players":[]`) {
		t.Fatalf("no ensemble: %s", out)
	}
	if out := h.ok("snapshot"); !strings.Contains(out, "No ensemble is open") {
		t.Fatalf("no ensemble, human: %s", out)
	}
	h.ensemble()
	h.core.SetStatus("t2", "blocked")
	h.ok("cue", "@you ship it?")
	out := h.ok("snapshot")
	for _, want := range []string{"Checkout (ensemble ", "Needs you (2):", "! engineer is waiting for you", "@ #1 from pm: @you ship it?", "Players: engineer blocked, pm working"} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	var snap ensemble.Snapshot
	if err := json.Unmarshal([]byte(h.ok("snapshot", "--json", "--posts", "1")), &snap); err != nil || snap.Ensemble == nil || len(snap.Posts) != 1 || snap.Me != "pm" {
		t.Fatalf("snapshot --json = %+v, %v", snap, err)
	}
}

func TestStatusListsWhatNeedsYou(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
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
	h.ensemble()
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

func TestSnoozeOnlyTheCurrentNeed(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	h.ok("cue", "@you ship?")
	delete(h.env, "HC_TERMINAL_ID")
	now := h.with(nil, nil).Now()
	h.core.Report("t2", hc.AgentStatus{State: "blocked"}, now.Add(-time.Minute))
	for _, args := range [][]string{{"blocked:engineer", "--for", "15m"}, {"post:1", "--for", "30m"}, {"post:1"}, {"post:99", "--for", "1h"}, {"--clear", "post:1", "--for", "1d"}} {
		if _, _, code := h.run(append([]string{"snooze"}, args...)...); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
	type need struct {
		Key   string
		Since int64 `json:"since_ms"`
		Until time.Time
	}
	var snap struct {
		Active  []need `json:"needs_you"`
		Snoozed []need
	}
	read := func() {
		snap.Active = nil
		snap.Snoozed = nil
		if err := json.Unmarshal([]byte(h.ok("snapshot", "--json")), &snap); err != nil {
			t.Fatal(err)
		}
	}
	for label, d := range map[string]time.Duration{"15m": 15 * time.Minute, "1h": time.Hour, "1d": 24 * time.Hour} {
		h.ok("snooze", "post:1", "--for", label, "--ensemble", id)
		read()
		if len(snap.Active) != 1 || snap.Active[0].Key != "blocked:engineer" || len(snap.Snoozed) != 1 || snap.Snoozed[0].Key != "post:1" || snap.Snoozed[0].Since != now.UnixMilli() || !snap.Snoozed[0].Until.Equal(now.Add(d)) {
			t.Fatalf("%+v", snap)
		}
		h.ok("snooze", "--clear", "post:1")
		read()
		if len(snap.Snoozed) != 0 || len(snap.Active) != 2 {
			t.Fatalf("%+v", snap)
		}
	}
	h.core.Report("t2", hc.AgentStatus{State: "idle"}, now.Add(-time.Hour))
	h.ok("snooze", "idle:engineer", "--for", "1d")
	h.core.Report("t2", hc.AgentStatus{State: "working"}, now.Add(-11*time.Minute))
	h.core.Report("t2", hc.AgentStatus{State: "idle"}, now.Add(-10*time.Minute))
	read()
	if len(snap.Snoozed) != 0 || len(snap.Active) != 2 || snap.Active[1].Key != "idle:engineer" {
		t.Fatalf("new idle spell hidden: %+v", snap)
	}
}
