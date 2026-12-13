package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/crew"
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
	if _, err := (&crew.Store{Core: h.core}).Add(t.Context(), id, crew.Member{Name: "ghost", Agent: "pi", Mode: crew.Worktree, Terminal: "t66"}); err != nil {
		t.Fatal(err)
	}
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
		"Left running: builder (" + builder.Address + "), engineer (t2), helper (" + helper.Address + "), pm (t1).",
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

// close --cleanup finds the worktrees baton made from what it recorded, also when the terminal is gone or
// the worktree is on another machine.
func TestCloseCleanupUsesRecordedWorktrees(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.crew()
	h.repo(true)
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")
	dev := h.member(id, "dev")
	h.ok("kill", "dev", "--force")
	// The core restarted and no longer knows dev's terminal.
	if _, err := (&crew.Store{Core: h.core}).SetTerminal(context.Background(), id, "dev", dev.Terminal, "t99", ""); err != nil {
		t.Fatal(err)
	}
	h.core.AddMachine("box")
	h.core.ExecFunc = func(_ context.Context, s hc.ExecSpec) (hc.ExecResult, error) {
		if s.On == "box" && slices.Contains(s.Argv, "rev-parse") {
			return hc.ExecResult{Stdout: []byte("/srv/shop/.worktrees/qa\n/srv/shop/.git/worktrees/qa\n/srv/shop/.git\n")}, nil
		}
		return hc.ExecResult{Code: 1}, nil
	}
	qa := crew.Member{Name: "qa", Agent: "codex", Mode: crew.Worktree, Terminal: "box/t4", On: "box", Cwd: "/srv/shop/.worktrees/qa"}
	far := crew.Member{Name: "far", Agent: "codex", Mode: crew.Worktree, Terminal: "lap/t2"}
	for _, m := range []crew.Member{qa, far} {
		if _, err := (&crew.Store{Core: h.core}).Add(context.Background(), id, m); err != nil {
			t.Fatal(err)
		}
	}
	out := h.ok("close", "--cleanup")
	for _, want := range []string{
		"worktree remove '" + dev.Cwd + "'",
		"on box: git -C '/srv/shop' worktree remove '/srv/shop/.worktrees/qa'",
		"Could not find the worktree of far on lap; check it there by hand.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("close lacks %q:\n%s", want, out)
		}
	}
}

// Closing reaches the copies on other machines, whose members would otherwise see the crew open.
func TestCloseReachesRemoteCopies(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	lap := h.core.AddMachine("lap")
	st := &crew.Store{Core: h.core}
	c, err := st.Add(context.Background(), id, crew.Member{Name: "lap", Agent: "codex", Mode: crew.Readonly, Terminal: "lap/t7"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Mirror(context.Background(), c, "lap"); err != nil {
		t.Fatal(err)
	}
	h.ok("close")
	got, err := (&crew.Store{Core: lap}).Load(context.Background(), id)
	if err != nil || !got.Closed {
		t.Fatalf("lap's copy: closed %v, %v", got != nil && got.Closed, err)
	}
}
