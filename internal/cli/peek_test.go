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
	if out := h.ok("peek", "dev"); out != "one\ntwo\nthree\n" {
		t.Errorf("peek = %q", out)
	}
	if out := h.ok("peek", "dev", "--lines", "2"); out != "two\nthree\n" {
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
	h.crew()
	// qa and dev run on box; the crew's addresses are relative to the hub.
	h.ok("add", "qa", "--agent", "codex", "--terminal", "box/t7")
	h.ok("add", "dev", "--agent", "codex", "--terminal", "box/t8")
	h.env["MAESTRO_OUTBOX"] = "1"
	h.env["MAESTRO_MEMBER"] = "qa"
	h.env["MAESTRO_HUB"] = "hub"
	h.core.AddTerminal("t8", nil)
	h.core.Screens["t8"] = "dev here"
	if out := h.ok("peek", "dev"); out != "dev here\n" {
		t.Errorf("same machine = %q", out)
	}
	h.core.AddTerminal("hub/t2", nil)
	h.core.Screens["hub/t2"] = "engineer here"
	if out := h.ok("peek", "engineer"); out != "engineer here\n" {
		t.Errorf("hub member = %q", out)
	}
	// On the hub nothing is rewritten.
	for _, k := range []string{"MAESTRO_OUTBOX", "MAESTRO_MEMBER", "MAESTRO_HUB"} {
		delete(h.env, k)
	}
	h.core.Screens["t2"] = "local engineer"
	if out := h.ok("peek", "engineer"); out != "local engineer\n" {
		t.Errorf("on the hub = %q", out)
	}
}
