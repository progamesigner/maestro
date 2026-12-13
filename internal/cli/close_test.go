package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
)

func TestCloseCleanup(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.git("init", "-q")
	os.WriteFile(filepath.Join(h.dir, "a"), []byte("a"), 0o644)
	h.git("add", "a")
	h.git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "a")
	h.git("worktree", "add", "-q", "-b", "wt", filepath.Join(h.dir, "wt"))
	builder, _ := h.core.Run(t.Context(), hc.RunSpec{Argv: []string{"codex"}, Cwd: filepath.Join(h.dir, "wt")})
	h.ok("add", "builder", "--agent", "codex", "--mode", "worktree", "--terminal", builder.Address)
	// A shared-mode member in a linked worktree is using someone's checkout, not its own.
	h.git("worktree", "add", "-q", "-b", "shared", filepath.Join(h.dir, "shared"))
	helper, _ := h.core.Run(t.Context(), hc.RunSpec{Argv: []string{"pi"}, Cwd: filepath.Join(h.dir, "shared")})
	h.ok("add", "helper", "--agent", "pi", "--terminal", helper.Address)
	// A worktree member whose terminal the core no longer knows gets a line to check by hand.
	h.ok("add", "ghost", "--agent", "pi", "--mode", "worktree", "--terminal", "t66")
	h.core.AddTerminal("t7", map[string]string{"maestro.crew": id, "maestro.kind": "courier"})
	// A member terminal that somehow carries the courier label is still never killed.
	h.core.Label(t.Context(), "t2", map[string]string{"maestro.kind": "courier"})

	h.env["HC_TERMINAL_ID"] = "t2"
	if _, errs, code := h.run("close"); code != 1 || !strings.Contains(errs, "only the lead") {
		t.Fatalf("engineer closed the crew: %d %s", code, errs)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	out := h.ok("close", "--cleanup")
	for _, want := range []string{
		"Crew " + id + " (Checkout) is closed.",
		"Stopped courier t7.",
		"worktree remove '" + filepath.Join(h.dir, "wt") + "'",
		"Could not find the worktree of ghost (terminal t66 is gone); check it by hand.",
		"Left running: builder (" + builder.Address + "), engineer (t2), helper (" + helper.Address + "), pm (t1). Stop them once their work is saved: hc kill " + builder.Address + "; hc kill t2; hc kill " + helper.Address + "; hc kill t1\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("close lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "shared'") {
		t.Errorf("suggested removing a shared checkout:\n%s", out)
	}
	for _, term := range []string{"t1", "t2", builder.Address, helper.Address} {
		if got, _ := h.core.Get(t.Context(), term); got.State != "live" {
			t.Errorf("member terminal %s is %s", term, got.State)
		}
	}
	if got, _ := h.core.Get(t.Context(), "t7"); got.State != "finished" {
		t.Errorf("courier is %s", got.State)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "wt", "a")); err != nil {
		t.Error("close deleted the worktree")
	}
	if _, errs, code := h.run("status"); code != 1 || !strings.Contains(errs, "no crew is open") {
		t.Fatalf("status after close: %d %s", code, errs)
	}
}
