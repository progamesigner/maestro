package cli

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
)

func TestCloseCleanup(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	h.roomFor("5")
	h.git("init", "-q")
	os.WriteFile(filepath.Join(h.dir, "a"), []byte("a"), 0o644)
	h.git("add", "a")
	h.git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "a")
	h.git("worktree", "add", "-q", "-b", "wt", filepath.Join(h.dir, "wt"))
	builder, _ := h.core.Run(t.Context(), hc.RunSpec{Argv: []string{"codex"}, Cwd: filepath.Join(h.dir, "wt")})
	h.ok("add", "builder", "--agent", "codex", "--mode", "worktree", "--terminal", builder.Address)
	// A shared-mode player in a linked worktree is using someone's checkout, not its own.
	h.git("worktree", "add", "-q", "-b", "shared", filepath.Join(h.dir, "shared"))
	helper, _ := h.core.Run(t.Context(), hc.RunSpec{Argv: []string{"pi"}, Cwd: filepath.Join(h.dir, "shared")})
	h.ok("add", "helper", "--agent", "pi", "--terminal", helper.Address)
	// A worktree player whose terminal the core no longer knows gets a line to check by hand.
	if _, err := (&ensemble.Store{Core: h.core}).Add(t.Context(), id, ensemble.Player{Name: "ghost", Agent: "pi", Mode: ensemble.Worktree, Terminal: "t66"}); err != nil {
		t.Fatal(err)
	}
	h.core.AddTerminal("t7", map[string]string{"maestro.ensemble": id, "maestro.kind": "courier"})
	// A player terminal that somehow carries the courier label is still never killed.
	h.core.Label(t.Context(), "t2", map[string]string{"maestro.kind": "courier"})

	h.env["HC_TERMINAL_ID"] = "t2"
	if _, errs, code := h.run("close"); code != 1 || !strings.Contains(errs, "only the conductor") {
		t.Fatalf("engineer closed the ensemble: %d %s", code, errs)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	out := h.ok("close", "--cleanup")
	for _, want := range []string{
		"Ensemble " + id + " (Checkout) is closed.",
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
			t.Errorf("player terminal %s is %s", term, got.State)
		}
	}
	if got, _ := h.core.Get(t.Context(), "t7"); got.State != "finished" {
		t.Errorf("courier is %s", got.State)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "wt", "a")); err != nil {
		t.Error("close deleted the worktree")
	}
	if _, errs, code := h.run("status"); code != 1 || !strings.Contains(errs, "no ensemble is open") {
		t.Fatalf("status after close: %d %s", code, errs)
	}
}

func TestCloseStopEndsWhatBatonStartedAfterAsking(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble() // pm (t1) and engineer (t2) joined with their own terminals
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	dev := h.core.Runs[0].Address
	h.core.AddTerminal("t7", map[string]string{"maestro.ensemble": id, "maestro.kind": "courier"})

	h.env["HC_TERMINAL_ID"] = "t2"
	h.fails("only the conductor (pm) or you", "close", "--stop", "--yes")
	// The conductor is an agent: it is never asked, even where a prompt could be answered.
	h.env["HC_TERMINAL_ID"] = "t1"
	h.answer = func(string) bool { return true }
	h.fails("run it again with --yes", "close", "--stop")
	if len(h.asked) != 0 {
		t.Fatalf("asked the conductor %q", h.asked)
	}
	h.env["HC_TERMINAL_ID"] = ""
	h.answer = nil
	h.fails("run it again with --yes", "close", "--stop")
	h.answer = func(string) bool { return false }
	h.fails("nothing was stopped or closed", "close", "--stop")
	if len(h.asked) != 2 || !strings.Contains(h.asked[1], "Stop dev ("+dev+") in ensemble "+id+" (Checkout)?") {
		t.Fatalf("asked %q", h.asked)
	}
	if got, _ := h.core.Get(t.Context(), dev); got.State != "live" {
		t.Fatalf("a refused --stop ended dev: %s", got.State)
	}
	h.ok("status") // still open
	h.fails("--yes goes with --stop", "close", "--yes")

	h.answer = func(string) bool { return true }
	out := h.ok("close", "--stop")
	for _, want := range []string{
		"Ensemble " + id + " (Checkout) is closed.",
		"Stopped courier t7.",
		"Left running, because baton did not start them: engineer (t2), pm (t1). Stop them yourself once their work is saved: hc kill t2; hc kill t1\n",
		"Stopped dev (" + dev + ").",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("close --stop lacks %q:\n%s", want, out)
		}
	}
	for term, want := range map[string]string{dev: "finished", "t7": "finished", "t1": "live", "t2": "live"} {
		if got, _ := h.core.Get(t.Context(), term); got.State != want {
			t.Errorf("%s is %s, want %s", term, got.State, want)
		}
	}
}

func TestCloseStopEndsItsOwnTerminalLast(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.ensemble()
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	h.ok("add", "qa", "--agent", "pi", "--spawn")
	dev, qa := h.core.Runs[0].Address, h.core.Runs[1].Address
	h.ok("pass", "dev")
	h.env["HC_TERMINAL_ID"] = dev
	out := h.ok("close", "--stop", "--yes")
	if len(h.asked) != 0 {
		t.Errorf("--yes still asked %q", h.asked)
	}
	i, j := strings.Index(out, "Stopped qa ("+qa+")"), strings.Index(out, "Stopping dev ("+dev+"), this terminal, last.\nStopped dev")
	if i < 0 || j < i {
		t.Fatalf("the conductor's own terminal was not stopped last:\n%s", out)
	}
}

func TestCloseCleanupStopsACourierThatQuitOnTheClose(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	h.core.AddTerminal("t7", map[string]string{"maestro.ensemble": id, "maestro.kind": "courier"})
	// A real courier ends as soon as it reads the closed ensemble, which can be before close lists couriers.
	h.core.AfterSet = func(name string) {
		if c, err := (&ensemble.Store{Core: h.core}).Load(context.Background(), id); name == "maestro-v2-"+id && err == nil && c.Closed {
			h.core.Kill(context.Background(), "t7")
		}
	}
	// The core may refuse to kill a terminal that has already ended; that courier still counts as stopped.
	h.core.FailKill = func(term string) error {
		if got, _ := h.core.Get(context.Background(), term); got.State == "finished" {
			return &hc.Error{Message: "terminal " + term + " has finished", Kind: "finished"}
		}
		return nil
	}
	out, errs, code := h.run("close", "--cleanup")
	if code != 0 || !strings.Contains(out, "Stopped courier t7.") || errs != "" {
		t.Fatalf("close --cleanup lost the courier that quit on the close: %d\n%s\n%s", code, out, errs)
	}
}

func TestCleanupAfterCloseFindsTheClosedEnsemble(t *testing.T) {
	h := newHarness(t)
	old := h.ensemble()
	h.ok("close")
	id := h.ensemble() // a second ensemble led from t1, closed later
	h.core.AddTerminal("t7", map[string]string{"maestro.ensemble": id, "maestro.kind": "courier"})
	h.ok("close")
	h.fails("no ensemble is open", "status")
	out := h.ok("close", "--cleanup")
	if !strings.HasPrefix(out, "Ensemble "+id+" (Checkout) was already closed.\nStopped courier t7.\n") {
		t.Fatalf("cleanup after close said:\n%s", out)
	}
	if out := h.ok("close", "--cleanup", "--ensemble", old); !strings.HasPrefix(out, "Ensemble "+old+" (Checkout) was already closed.") {
		t.Fatalf("cleanup --ensemble said:\n%s", out)
	}
	// From a terminal in neither ensemble it takes the newest closed ensemble.
	h.env["HC_TERMINAL_ID"] = ""
	if out := h.ok("close", "--cleanup"); !strings.HasPrefix(out, "Ensemble "+id+" ") {
		t.Fatalf("cleanup as you said:\n%s", out)
	}
	h.fails("no ensemble is open", "close")
}

func TestCloseStopSparesATerminalThatNowBelongsToAnotherEnsemble(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	a := h.ensemble()
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	h.ok("add", "qa", "--agent", "pi", "--spawn")
	dev, qa := h.core.Runs[0].Address, h.core.Runs[1].Address
	// dev starts ensemble B from its own terminal, which relabels it.
	h.env["HC_TERMINAL_ID"] = dev
	out := h.ok("init", "--title", "Inner", "--conduct-here", "--name", "dev", "--agent", "pi", "--no-courier")
	b := regexp.MustCompile(`Ensemble ([a-z0-9]{6})`).FindStringSubmatch(out)[1]

	h.env["HC_TERMINAL_ID"] = "t1"
	out = h.ok("close", "--ensemble", a, "--stop", "--yes")
	if got, _ := h.core.Get(t.Context(), dev); got.State != "live" {
		t.Fatalf("close --stop of ensemble %s ended %s, the conductor of ensemble %s:\n%s", a, dev, b, out)
	}
	if !strings.Contains(out, "dev ("+dev+", now in ensemble "+b+")") {
		t.Errorf("close --stop does not say where dev went:\n%s", out)
	}
	if got, _ := h.core.Get(t.Context(), qa); got.State != "finished" {
		t.Errorf("qa, still ensemble %s's, is %s", a, got.State)
	}
}

func TestRemoveSparesATerminalThatNowBelongsToAnotherEnsemble(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	a := h.ensemble()
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	dev := h.core.Runs[0].Address
	h.env["HC_TERMINAL_ID"] = dev
	h.ok("init", "--title", "Inner", "--conduct-here", "--name", "dev", "--agent", "pi", "--no-courier")
	h.env["HC_TERMINAL_ID"] = "t1"
	h.ok("remove", "dev", "--ensemble", a)
	if got, _ := h.core.Get(t.Context(), dev); got.State != "live" {
		t.Fatalf("remove from ensemble %s ended %s, which leads another ensemble", a, dev)
	}
}

func TestCloseStopAfterCloseNeedsTheEnsembleUnlessClosedHere(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	dev := h.core.Runs[0].Address
	h.ok("close")
	h.env["HC_TERMINAL_ID"] = ""
	h.fails("none closed here; the last ensemble closed on this core is "+id+" (Checkout); add --ensemble "+id, "close", "--stop", "--yes")
	if got, _ := h.core.Get(t.Context(), dev); got.State != "live" {
		t.Fatal("a guessed --stop ended dev")
	}
	if out := h.ok("close", "--cleanup"); !strings.HasPrefix(out, "Ensemble "+id+" (Checkout) was already closed.") {
		t.Fatalf("--cleanup alone still guesses: %q", out)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	if out := h.ok("close", "--stop", "--yes"); !strings.Contains(out, "Stopped dev ("+dev+").") {
		t.Fatalf("--stop from the closed ensemble's terminal said:\n%s", out)
	}
}

func TestAJoinedTerminalNowInAnotherEnsembleIsLeftAlone(t *testing.T) {
	h := newHarness(t)
	a := h.ensemble() // engineer joined ensemble A with --terminal t2
	h.env["HC_TERMINAL_ID"] = "t2"
	out := h.ok("init", "--title", "Inner", "--conduct-here", "--name", "engineer", "--agent", "codex", "--no-courier")
	b := regexp.MustCompile(`Ensemble ([a-z0-9]{6})`).FindStringSubmatch(out)[1]
	h.env["HC_TERMINAL_ID"] = "t1"

	out = h.ok("close", "--ensemble", a, "--stop", "--yes")
	if !strings.Contains(out, "in another ensemble now: engineer (t2, now in ensemble "+b+")") || strings.Contains(out, "hc kill t2") {
		t.Errorf("close of ensemble %s offers to end ensemble %s's conductor:\n%s", a, b, out)
	}

	h2 := newHarness(t)
	a = h2.ensemble()
	h2.env["HC_TERMINAL_ID"] = "t2"
	out = h2.ok("init", "--title", "Inner", "--conduct-here", "--name", "engineer", "--agent", "codex", "--no-courier")
	b = regexp.MustCompile(`Ensemble ([a-z0-9]{6})`).FindStringSubmatch(out)[1]
	h2.env["HC_TERMINAL_ID"] = "t1"
	out = h2.ok("remove", "engineer", "--ensemble", a)
	if strings.Contains(out, "hc kill t2") || !strings.Contains(out, "it is in ensemble "+b+" now") {
		t.Errorf("remove said:\n%s", out)
	}
	if got, _ := h2.core.Get(t.Context(), "t2"); got.State != "live" || got.Labels["maestro.ensemble"] != b || got.Labels["maestro.player"] != "engineer" {
		t.Errorf("remove from ensemble %s touched ensemble %s's conductor: %+v", a, b, got)
	}
}

// close --cleanup finds the worktree baton made from what it recorded, also when the terminal is gone.
func TestCloseCleanupUsesRecordedWorktrees(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.repo(true)
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")
	dev := h.player(id, "dev")
	h.ok("kill", "dev", "--force")
	// The core restarted and no longer knows dev's terminal.
	if _, err := (&ensemble.Store{Core: h.core}).SetTerminal(context.Background(), id, "dev", dev.Terminal, "t99"); err != nil {
		t.Fatal(err)
	}
	out := h.ok("close", "--cleanup")
	if want := "worktree remove '" + dev.Cwd + "'"; !strings.Contains(out, want) {
		t.Errorf("close lacks %q:\n%s", want, out)
	}
}
