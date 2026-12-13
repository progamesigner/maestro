package cli

import (
	"strings"
	"testing"
)

func TestHelpListsEveryCommandAndStartsWithAnExample(t *testing.T) {
	h := newHarness(t)
	out := h.ok("help")
	if !strings.Contains(out, "Start here:\n  baton init --shape trio --title") {
		t.Fatalf("help does not start with an example:\n%s", out)
	}
	for name := range commands {
		if !strings.Contains(out, "baton "+name+" ") && !strings.Contains(out, "baton "+name+"\n") {
			t.Errorf("help does not list baton %s", name)
		}
	}
	if _, errs, code := h.run("status"); code != 1 || !strings.Contains(errs, `baton init --shape trio --title "T" --goal "G"`) {
		t.Fatalf("status with no crew: exit %d, %s", code, errs)
	}
}

func TestPostAndTaskMessagesSayWhatHappensNext(t *testing.T) {
	h := newHarness(t)
	id := h.crew()               // pm at t1 (working), engineer at t2 (idle)
	h.env["HC_TERMINAL_ID"] = "" // the person
	if out := h.ok("cue", "@pm the plan?"); out != "Posted #1. Queued until idle: pm (working). No courier runs, so send it again once they are idle, or start one: baton courier.\n" {
		t.Fatalf("cue to a working member without a courier said %q", out)
	}
	h.core.AddTerminal("t9", map[string]string{"maestro.crew": id, "maestro.kind": "courier"})
	if out := h.ok("cue", "@pm and now?"); !strings.HasSuffix(out, "Queued until idle: pm (working). The courier delivers it once they are idle.\n") {
		t.Fatalf("cue with a courier said %q", out)
	}
	h.core.Kill(t.Context(), "t9")
	if _, errs, code := h.run("cue", "no names here"); code != 1 || !strings.Contains(errs, `baton cue "@engineer the cart is yours"; baton tutti "text" posts to everyone`) {
		t.Fatalf("cue without @: exit %d, %s", code, errs)
	}
	h.core.Kill(t.Context(), "t2")
	if out := h.ok("cue", "@engineer still there?"); !strings.Contains(out, "Waiting: engineer (its terminal has ended; baton revive engineer).") || strings.Contains(out, "courier") {
		t.Fatalf("cue to an ended terminal said %q", out)
	}
	if out := h.ok("task", "add", "Write the note", "--to", "pm"); !strings.Contains(out, "Queued until idle: pm (working). No courier runs") {
		t.Fatalf("task add --to said %q", out)
	}
	h.ok("task", "add", "Spare")
	if out := h.ok("task", "claim", "2"); out != "You have task #2: Spare\n" {
		t.Fatalf("claim as you said %q", out)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	h.ok("lease", "src/**")
	h.env["HC_TERMINAL_ID"] = ""
	if _, errs, code := h.run("lease", "src/**"); code != 1 || !strings.Contains(errs, `pm holds src/** until`) || !strings.Contains(errs, `ask: baton cue "@pm may I take src/**?"`) {
		t.Fatalf("lease conflict: exit %d, %s", code, errs)
	}
}

func TestHintsNameHubTerminalsWithTheHub(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	for _, a := range []string{"hub/t1", "hub/t2"} {
		h.core.AddTerminal(a, map[string]string{"maestro.crew": id})
	}
	h.env["MAESTRO_HUB"] = "hub"
	h.env["HC_TERMINAL_ID"] = ""
	if out := h.ok("close"); !strings.Contains(out, "hc kill hub/t2; hc kill hub/t1\n") {
		t.Fatalf("close under a hub said %q", out)
	}
}

func TestLogFiltersARemovedMembersPosts(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("cue", "@pm done with the cart")
	h.env["HC_TERMINAL_ID"] = "t1"
	h.ok("cue", "@engineer thanks")
	h.ok("tutti", "standup at ten")
	h.ok("remove", "engineer")
	from, errs, _ := h.run("log", "--from", "engineer")
	if !strings.Contains(from, "done with the cart") || strings.Count(from, "\n") != 1 || !strings.Contains(errs, "engineer is not in the crew now") {
		t.Fatalf("log --from a removed member: %q %q", from, errs)
	}
	if to, _, _ := h.run("log", "--to", "engineer"); !strings.Contains(to, "thanks") || strings.Contains(to, "standup") {
		t.Fatalf("log --to a removed member: %q", to)
	}
}
