package cli

import (
	"errors"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

func TestAdoptConductor(t *testing.T) {
	h := newHarness(t)
	h.core.AddTerminal("t8", map[string]string{"custom": "keep"})
	h.core.Report("t8", hc.AgentStatus{App: "claude-code", State: "idle"}, time.Now())
	got, _ := h.initJSON("--title", "Review", "--goal", "Read", "--conduct-terminal", "t8", "--no-courier", "--cwd", h.dir)
	c := h.ensembleDoc(got.Ensemble)
	m := c.Players["conductor"]
	if c.Conductor != "conductor" || m == nil || m.Agent != "claude" || m.Terminal != "t8" || m.Cwd != "" || len(h.started()) != 0 || len(h.core.Sent) != 0 {
		t.Fatalf("unexpected adoption: %+v", m)
	}
	term, _ := h.core.Get(t.Context(), "t8")
	if term.Labels["maestro.ensemble"] != c.ID || term.Labels["maestro.player"] != "conductor" {
		t.Fatal(term)
	}
	h.ok("close", "--stop", "--yes")
	term, _ = h.core.Get(t.Context(), "t8")
	if term.State != "live" || len(term.Labels) != 1 || term.Labels["custom"] != "keep" {
		t.Fatal(term)
	}
}

func TestAdoptRefusesUnsafeTerminals(t *testing.T) {
	for _, tc := range []struct{ addr, state, app, label string }{
		{"box/t1", "idle", "codex", ""},
		{"t1", "working", "codex", ""},
		{"t1", "blocked", "codex", ""},
		{"t1", "idle", "", ""},
		{"t1", "done", "pi", "maestro.player"},
		{"t1", "idle", "pi", "maestro.ensemble"},
		{"t1", "idle", "pi", "maestro.kind"},
	} {
		h := newHarness(t)
		h.core.AddTerminal(tc.addr, map[string]string{tc.label: "other"})
		h.core.Report(tc.addr, hc.AgentStatus{App: tc.app, State: tc.state}, time.Now())
		if _, _, code := h.run("init", "--title", "T", "--conduct-terminal", tc.addr); code == 0 || len(h.core.Sent) > 0 || len(h.started()) > 0 {
			t.Errorf("accepted %+v", tc)
		}
	}
}

func TestCloseKeepsChangedExternalPlayer(t *testing.T) {
	h := newHarness(t)
	h.env["HC_TERMINAL_ID"] = "t2"
	h.core.AddTerminal("t2", nil)
	h.ok("init", "--title", "Review", "--conduct-here", "--no-courier")
	h.core.Label(t.Context(), "t2", map[string]string{"maestro.player": "other"})
	h.ok("close")
	term, _ := h.core.Get(t.Context(), "t2")
	if term.Labels["maestro.player"] != "other" {
		t.Fatal(term)
	}
}

func TestAdoptLabelFailure(t *testing.T) {
	h := newHarness(t)
	h.core.AddTerminal("t8", nil)
	h.core.Report("t8", hc.AgentStatus{App: "pi", State: "done"}, time.Now())
	h.core.FailLabel = func(string) error { return errors.New("label failed") }
	if _, _, code := h.run("init", "--title", "T", "--conduct-terminal", "t8"); code == 0 {
		t.Fatal("adopted without labels")
	}
	term, _ := h.core.Get(t.Context(), "t8")
	if term.State != "live" || len(h.core.Sent) != 0 || len(h.started()) != 0 {
		t.Fatal(term)
	}
	if _, _, code := h.run("status"); code == 0 {
		t.Fatal("failed adoption left an open ensemble")
	}
}

func TestAdoptWhileFirstBindPending(t *testing.T) {
	h := newHarness(t)
	h.core.AddTerminal("t7", nil)
	h.core.Report("t7", hc.AgentStatus{App: "codex", State: "idle"}, time.Now())
	attempted := false
	h.core.FailLabel = func(string) error {
		h.core.FailLabel = nil
		attempted = true
		if _, _, code := h.run("init", "--conduct-terminal", "t7", "--title", "Second", "--no-courier"); code == 0 {
			t.Fatal("second init took the terminal")
		}
		return nil
	}
	got, _ := h.initJSON("--conduct-terminal", "t7", "--title", "First", "--no-courier")
	term, _ := h.core.Get(t.Context(), "t7")
	if !attempted || term.Labels["maestro.ensemble"] != got.Ensemble {
		t.Fatal(term)
	}
}
