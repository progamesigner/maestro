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
	h.fails("ghost is not in the ensemble", "peek", "ghost")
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

func TestPeekChecksLabels(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.core.Label(t.Context(), "t2", map[string]string{"maestro.member": "pm"})
	h.fails("t2 belongs to pm of ensemble "+id+", not to engineer", "peek", "engineer")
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
