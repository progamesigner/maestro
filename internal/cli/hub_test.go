package cli

import (
	"context"
	"strings"
	"testing"
)

// hubHarness has a crew whose hub is machine vps: this machine's core reaches the hub's terminals as vps/tN,
// and has local terminals of its own with the same numbers.
func hubHarness(t *testing.T) (*harness, string) {
	h := newHarness(t)
	id := h.crew()
	for _, a := range []string{"vps/t1", "vps/t2"} {
		h.core.AddTerminal(a, map[string]string{"maestro.crew": id})
	}
	h.core.Statuses = map[string]string{"t1": "idle", "t2": "idle", "vps/t1": "working", "vps/t2": "idle"}
	h.env["MAESTRO_HUB"] = "vps"
	h.env["MAESTRO_MEMBER"] = "pm"
	h.env["HC_TERMINAL_ID"] = "t2" // a local terminal whose number is engineer's on the hub
	return h, id
}

func TestHubTerminalCallsReachTheHub(t *testing.T) {
	h, _ := hubHarness(t)
	if out := h.ok("cue", "@engineer the cart is yours"); !strings.Contains(out, "Delivered to engineer") {
		t.Fatalf("cue said %q", out)
	}
	if got := h.core.SentTo("vps/t2"); len(got) != 1 || !strings.Contains(got[0], "from pm]") {
		t.Fatalf("hub's t2 got %q", got)
	}
	if got := h.core.SentTo("t2"); len(got) != 0 {
		t.Fatalf("the local t2 got %q", got)
	}
	if st := h.ok("status"); !strings.Contains(st, "pm        claude  lead  shared  t1  working") {
		t.Fatalf("status read the wrong terminals:\n%s", st)
	}

	h.ok("kill", "engineer", "--force")
	if hub, _ := h.core.Get(context.Background(), "vps/t2"); hub.State != "finished" {
		t.Fatalf("the hub's t2 is %s", hub.State)
	}
	if local, _ := h.core.Get(context.Background(), "t2"); local.State != "live" {
		t.Fatalf("the local t2 is %s", local.State)
	}
}

func TestHubSpawnRunsOnTheHub(t *testing.T) {
	h, id := hubHarness(t)
	out := h.ok("add", "qa", "--agent", "codex", "--spawn", "--mode", "readonly", "--cwd", "/srv/shop")
	run := h.core.Runs[len(h.core.Runs)-1]
	if run.Spec.On != "vps" || !strings.HasPrefix(run.Address, "vps/") {
		t.Fatalf("run = %+v", run)
	}
	if _, set := run.Spec.Env["MAESTRO_HUB"]; set {
		t.Errorf("an agent on the hub got MAESTRO_HUB: %v", run.Spec.Env)
	}
	if m := h.member(id, "qa"); m.Terminal != strings.TrimPrefix(run.Address, "vps/") {
		t.Fatalf("recorded %q for %s; %s", m.Terminal, run.Address, out)
	}
	h.fails("run this on the hub", "add", "far", "--agent", "codex", "--spawn", "--on", "lap", "--mode", "readonly", "--cwd", "/srv")
}

func TestHubIgnoresTheLocalTerminalID(t *testing.T) {
	h, _ := hubHarness(t)
	delete(h.env, "MAESTRO_MEMBER")
	// HC_TERMINAL_ID=t2 is a local terminal; it must not make this caller engineer.
	h.ok("cue", "@engineer from whoever runs here")
	if got := h.core.SentTo("vps/t2"); len(got) != 1 || !strings.Contains(got[0], "from you]") {
		t.Fatalf("hub's t2 got %q", got)
	}
	h.fails("run it on the hub", "init", "--title", "X", "--lead-self", "--no-courier")
}
