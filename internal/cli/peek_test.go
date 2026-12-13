package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPeekShowsTheLastLines(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.crew()
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	addr := h.core.Runs[0].Address
	h.core.SetStatus(addr, "working")
	h.core.Screens[addr] = "one\ntwo\r\nthree\n\n   \n\n"
	if out := h.ok("peek", "dev"); out != "  | one\n  | two\n  | three\n" {
		t.Errorf("peek = %q", out)
	}
	if out := h.ok("peek", "dev", "--lines", "2"); out != "  | two\n  | three\n" {
		t.Errorf("peek --lines 2 = %q", out)
	}
	var got struct {
		Member, Terminal, Status string
		Lines                    []string
	}
	if err := json.Unmarshal([]byte(h.ok("peek", "dev", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if got.Member != "dev" || got.Terminal != addr || got.Status != "working" || strings.Join(got.Lines, "|") != "one|two|three" {
		t.Errorf("peek --json = %+v", got)
	}
	h.core.Screens[addr] = "\n\n"
	if out := h.ok("peek", "dev", "--json"); !strings.Contains(out, `"lines":[]`) {
		t.Errorf("blank screen = %s", out)
	}
	h.fails("--lines must be at least 1", "peek", "dev", "--lines", "0")
	h.fails("ghost is not in the crew", "peek", "ghost")
}

func TestPeekRefusesAGoneMember(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.crew()
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	h.ok("kill", "dev")
	h.fails("dev is gone", "peek", "dev")
	h.fails("start it again with baton revive dev", "peek", "dev")
	h.ok("kill", "engineer", "--force")
	h.fails("restart its agent yourself", "peek", "engineer")
}

func TestPeekOffTheHub(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	// qa and dev run on box, vpsdev on vps; the crew's addresses are relative to the hub.
	for _, a := range []string{"box/t7", "box/t8", "vps/t2"} {
		h.core.AddTerminal(a, nil) // add labels each terminal, so the hub must see it
	}
	h.ok("add", "qa", "--agent", "codex", "--terminal", "box/t7")
	h.ok("add", "dev", "--agent", "codex", "--terminal", "box/t8")
	h.ok("add", "vpsdev", "--agent", "codex", "--terminal", "vps/t2")
	labels := func(member string) map[string]string {
		return map[string]string{"maestro.crew": id, "maestro.member": member}
	}
	// The cores of box as seen from box: its own t2 is not the hub's engineer.
	h.core.AddTerminal("t8", labels("dev"))
	h.core.Screens["t8"] = "dev here"
	h.core.AddTerminal("hub/t2", labels("engineer"))
	h.core.Screens["hub/t2"] = "engineer here"
	h.env["MAESTRO_OUTBOX"] = "1"
	h.env["MAESTRO_MEMBER"] = "qa"

	if out := h.ok("peek", "dev"); out != "  | dev here\n" {
		t.Errorf("same machine = %q", out)
	}
	// Without MAESTRO_HUB a hub member cannot be named from box, so peek refuses instead of reading box's t2.
	h.core.Screens["t2"] = "$ export SECRET=hunter2"
	out, errs, code := h.run("peek", "engineer")
	if code == 0 || strings.Contains(out, "hunter2") || !strings.Contains(errs, "peek from the hub, or set MAESTRO_HUB") {
		t.Errorf("hub member without hub: exit %d, %q, %q", code, out, errs)
	}
	h.fails("cannot see vpsdev's screen", "peek", "vpsdev")

	h.env["MAESTRO_HUB"] = "hub"
	if out := h.ok("peek", "engineer"); out != "  | engineer here\n" {
		t.Errorf("hub member = %q", out)
	}
	h.fails("cannot see vpsdev's screen", "peek", "vpsdev")
	// A person on box who is not a member cannot name dev surely either.
	delete(h.env, "MAESTRO_MEMBER")
	delete(h.env, "MAESTRO_OUTBOX")
	h.fails("cannot see dev's screen", "peek", "dev")

	// On the hub nothing is rewritten.
	delete(h.env, "MAESTRO_HUB")
	h.core.Screens["t2"] = "local engineer"
	if out := h.ok("peek", "engineer"); out != "  | local engineer\n" {
		t.Errorf("on the hub = %q", out)
	}
}

func TestPeekUnreachableIsNotGone(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.env["MAESTRO_HUB"] = "hub"
	_, errs, code := h.run("peek", "engineer") // hub/t2 is unknown to this core
	if code == 0 || !strings.Contains(errs, "cannot reach engineer at hub/t2") || strings.Contains(errs, "gone") {
		t.Errorf("exit %d, %q", code, errs)
	}
}

func TestPeekChecksLabels(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.core.Label(t.Context(), "t2", map[string]string{"maestro.member": "pm"})
	h.fails("t2 belongs to pm of crew "+id+", not to engineer", "peek", "engineer")
	h.core.Label(t.Context(), "t2", map[string]string{"maestro.member": "engineer", "maestro.crew": "zzzzzz"})
	h.fails("not to engineer", "peek", "engineer")
	h.core.Label(t.Context(), "t2", map[string]string{"maestro.member": "", "maestro.crew": ""})
	h.fails("carries no maestro labels", "peek", "engineer")
}

func TestPeekCapsLines(t *testing.T) {
	h := newHarness(t)
	h.crew()
	var asked int
	h.core.ReadHook = func(lines int) { asked = lines }
	h.ok("peek", "engineer", "--lines", "100000000")
	if asked != 2000 {
		t.Errorf("asked the core for %d lines", asked)
	}
}
