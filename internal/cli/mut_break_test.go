package cli

import (
	"strings"
	"testing"
)

// --player breaks a player's leases even when one of them is a pattern spelled like the player's name.
func TestLeaseBreakPlayerWhoseNameIsAlsoAPattern(t *testing.T) {
	h := newHarness(t)
	h.ensemble() // pm leads at t1; engineer at t2
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "engineer")
	h.ok("lease", "src/**")
	h.env["HC_TERMINAL_ID"] = "t1"
	out := h.ok("lease", "break", "engineer", "--player")
	if !strings.HasPrefix(out, "Broke engineer's lease on ") || !strings.Contains(out, "src/**") {
		t.Fatalf("break --player said %q", out)
	}
}

// The conductor breaking its own lease tells nobody: there is no one else to tell.
func TestLeaseBreakOfYourOwnLeasePostsNothing(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.ok("lease", "src/**") // as pm, the conductor
	if out := h.ok("lease", "break", "src/**"); out != "Broke pm's lease on src/**.\n" {
		t.Fatalf("break of the conductor's own lease said %q", out)
	}
	if log := h.ok("log"); strings.Contains(log, "broke your lease") {
		t.Fatalf("the conductor was told about its own lease:\n%s", log)
	}
}
