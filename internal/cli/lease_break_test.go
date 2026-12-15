package cli

import (
	"strings"
	"testing"
)

func TestLeaseBreak(t *testing.T) {
	h := newHarness(t)
	h.ensemble() // pm leads at t1; engineer at t2
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "src/**")
	h.ok("lease", "docs/**")
	h.fails("only the conductor (pm) or you can break a lease", "lease", "break", "src/**")

	h.env["HC_TERMINAL_ID"] = "t1"
	h.fails("no live lease on lib/**", "lease", "break", "lib/**")
	h.fails("pm holds no lease", "lease", "break", "pm")
	h.fails(leaseBreakUsage, "lease", "break")
	h.fails(leaseBreakUsage, "lease", "break", "x", "--player", "--glob")
	if out := h.ok("lease", "break", "src/**"); out != "Broke engineer's lease on src/**. Told engineer in #1.\n" {
		t.Fatalf("break by glob said %q", out)
	}
	if read := h.ok("read", "1"); !strings.Contains(read, "@engineer I broke your lease on src/**") {
		t.Fatalf("the board lacks the notice: %s", read)
	}
	if out := h.ok("lease", "src/**"); !strings.HasPrefix(out, "pm holds src/**") {
		t.Fatalf("pm could not take the freed path: %q", out)
	}
	h.ok("unlease")

	// By player name, and as you: every lease the player holds goes in one notice.
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "src/**")
	h.env["HC_TERMINAL_ID"] = ""
	if out := h.ok("lease", "break", "engineer"); out != "Broke engineer's lease on docs/**, src/**. Told engineer in #2.\n" && out != "Broke engineer's lease on src/**, docs/**. Told engineer in #2.\n" {
		t.Fatalf("break by name said %q", out)
	}
	if st := h.ok("status"); strings.Contains(st, "docs/**") || strings.Contains(st, "src/**") {
		t.Fatalf("leases survived:\n%s", st)
	}

	// A pattern spelled like a player's name needs --player or --glob.
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "engineer")
	h.env["HC_TERMINAL_ID"] = ""
	h.fails("engineer is both a player and a leased pattern; add --player or --glob", "lease", "break", "engineer")
	if _, errs, code := h.run("lease", "break", "engineer", "--unknown"); code == 0 || !strings.Contains(errs, "flag provided but not defined: -unknown") {
		t.Fatalf("break --unknown: %d %q", code, errs)
	}
	h.ok("lease", "break", "engineer", "--player")
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "engineer")
	h.env["HC_TERMINAL_ID"] = ""
	if out := h.ok("lease", "break", "engineer", "--glob"); !strings.HasPrefix(out, "Broke engineer's lease on engineer.") {
		t.Fatalf("break --glob said %q", out)
	}
}

func TestCueSuggestsTheNearestName(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.fails("@egnineer is not in the ensemble; did you mean @engineer? Players: engineer, pm", "cue", "@egnineer hi")
	h.fails("@Engneer is not in the ensemble; did you mean @engineer?", "cue", "@Engneer hi")
	if _, errs, _ := h.run("cue", "@zed hi"); strings.Contains(errs, "did you mean") {
		t.Fatalf("suggested a far name: %s", errs)
	}
}

func TestPassToAReadonlyPlayerSaysSo(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.core.AddTerminal("t3", nil)
	h.ok("add", "qa", "--agent", "pi", "--mode", "readonly", "--terminal", "t3")
	if out := h.ok("pass", "qa"); !strings.Contains(out, "qa is read-only: it was told not to edit files") {
		t.Fatalf("pass to readonly said %q", out)
	}
	h.env["HC_TERMINAL_ID"] = "t3"
	if out := h.ok("pass", "engineer"); strings.Contains(out, "read-only") {
		t.Fatalf("pass to engineer said %q", out)
	}
}
