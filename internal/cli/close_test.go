package cli

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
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

func TestCloseStopEndsWhatBatonStartedAfterAsking(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.crew() // pm (t1) and engineer (t2) joined with their own terminals
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	dev := h.core.Runs[0].Address
	h.core.AddTerminal("t7", map[string]string{"maestro.crew": id, "maestro.kind": "courier"})

	h.env["HC_TERMINAL_ID"] = "t2"
	h.fails("only the lead (pm) or you", "close", "--stop", "--yes")
	// The lead is an agent: it is never asked, even where a prompt could be answered.
	h.env["HC_TERMINAL_ID"] = "t1"
	h.answer = func(string) bool { return true }
	h.fails("run it again with --yes", "close", "--stop")
	if len(h.asked) != 0 {
		t.Fatalf("asked the lead %q", h.asked)
	}
	h.env["HC_TERMINAL_ID"] = ""
	h.answer = nil
	h.fails("run it again with --yes", "close", "--stop")
	h.answer = func(string) bool { return false }
	h.fails("nothing was stopped or closed", "close", "--stop")
	if len(h.asked) != 2 || !strings.Contains(h.asked[1], "Stop dev ("+dev+") in crew "+id+" (Checkout)?") {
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
		"Crew " + id + " (Checkout) is closed.",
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
	h.crew()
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
		t.Fatalf("the lead's own terminal was not stopped last:\n%s", out)
	}
}

func TestCloseCleanupStopsACourierThatQuitOnTheClose(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.core.AddTerminal("t7", map[string]string{"maestro.crew": id, "maestro.kind": "courier"})
	// A real courier ends as soon as it reads the closed crew, which can be before close lists couriers.
	h.core.AfterSet = func(name string) {
		if c, err := (&crew.Store{Core: h.core}).Load(context.Background(), id); name == "maestro-"+id && err == nil && c.Closed {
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

func TestCleanupAfterCloseFindsTheClosedCrew(t *testing.T) {
	h := newHarness(t)
	old := h.crew()
	h.ok("close")
	id := h.crew() // a second crew led from t1, closed later
	h.core.AddTerminal("t7", map[string]string{"maestro.crew": id, "maestro.kind": "courier"})
	h.ok("close")
	h.fails("no crew is open", "status")
	out := h.ok("close", "--cleanup")
	if !strings.HasPrefix(out, "Crew "+id+" (Checkout) was already closed.\nStopped courier t7.\n") {
		t.Fatalf("cleanup after close said:\n%s", out)
	}
	if out := h.ok("close", "--cleanup", "--crew", old); !strings.HasPrefix(out, "Crew "+old+" (Checkout) was already closed.") {
		t.Fatalf("cleanup --crew said:\n%s", out)
	}
	// From a terminal in neither crew it takes the newest closed crew.
	h.env["HC_TERMINAL_ID"] = ""
	if out := h.ok("close", "--cleanup"); !strings.HasPrefix(out, "Crew "+id+" ") {
		t.Fatalf("cleanup as you said:\n%s", out)
	}
	h.fails("no crew is open", "close")
}

func TestCloseStopSparesATerminalThatNowBelongsToAnotherCrew(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	a := h.crew()
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	h.ok("add", "qa", "--agent", "pi", "--spawn")
	dev, qa := h.core.Runs[0].Address, h.core.Runs[1].Address
	// dev starts crew B from its own terminal, which relabels it.
	h.env["HC_TERMINAL_ID"] = dev
	out := h.ok("init", "--title", "Inner", "--lead-self", "--name", "dev", "--agent", "pi", "--no-courier")
	b := regexp.MustCompile(`Crew ([a-z0-9]{6})`).FindStringSubmatch(out)[1]

	h.env["HC_TERMINAL_ID"] = "t1"
	out = h.ok("close", "--crew", a, "--stop", "--yes")
	if got, _ := h.core.Get(t.Context(), dev); got.State != "live" {
		t.Fatalf("close --stop of crew %s ended %s, the lead of crew %s:\n%s", a, dev, b, out)
	}
	if !strings.Contains(out, "dev ("+dev+", now in crew "+b+")") {
		t.Errorf("close --stop does not say where dev went:\n%s", out)
	}
	if got, _ := h.core.Get(t.Context(), qa); got.State != "finished" {
		t.Errorf("qa, still crew %s's, is %s", a, got.State)
	}
}

func TestRemoveSparesATerminalThatNowBelongsToAnotherCrew(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	a := h.crew()
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	dev := h.core.Runs[0].Address
	h.env["HC_TERMINAL_ID"] = dev
	h.ok("init", "--title", "Inner", "--lead-self", "--name", "dev", "--agent", "pi", "--no-courier")
	h.env["HC_TERMINAL_ID"] = "t1"
	h.ok("remove", "dev", "--crew", a)
	if got, _ := h.core.Get(t.Context(), dev); got.State != "live" {
		t.Fatalf("remove from crew %s ended %s, which leads another crew", a, dev)
	}
}

func TestCloseStopAfterCloseNeedsTheCrewUnlessClosedHere(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.crew()
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	dev := h.core.Runs[0].Address
	h.ok("close")
	h.env["HC_TERMINAL_ID"] = ""
	h.fails("none closed here; the last crew closed on this core is "+id+" (Checkout); add --crew "+id, "close", "--stop", "--yes")
	if got, _ := h.core.Get(t.Context(), dev); got.State != "live" {
		t.Fatal("a guessed --stop ended dev")
	}
	if out := h.ok("close", "--cleanup"); !strings.HasPrefix(out, "Crew "+id+" (Checkout) was already closed.") {
		t.Fatalf("--cleanup alone still guesses: %q", out)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	if out := h.ok("close", "--stop", "--yes"); !strings.Contains(out, "Stopped dev ("+dev+").") {
		t.Fatalf("--stop from the closed crew's terminal said:\n%s", out)
	}
}

func TestAJoinedTerminalNowInAnotherCrewIsLeftAlone(t *testing.T) {
	h := newHarness(t)
	a := h.crew() // engineer joined crew A with --terminal t2
	h.env["HC_TERMINAL_ID"] = "t2"
	out := h.ok("init", "--title", "Inner", "--lead-self", "--name", "engineer", "--agent", "codex", "--no-courier")
	b := regexp.MustCompile(`Crew ([a-z0-9]{6})`).FindStringSubmatch(out)[1]
	h.env["HC_TERMINAL_ID"] = "t1"

	out = h.ok("close", "--crew", a, "--stop", "--yes")
	if !strings.Contains(out, "in another crew now: engineer (t2, now in crew "+b+")") || strings.Contains(out, "hc kill t2") {
		t.Errorf("close of crew %s offers to end crew %s's lead:\n%s", a, b, out)
	}

	h2 := newHarness(t)
	a = h2.crew()
	h2.env["HC_TERMINAL_ID"] = "t2"
	out = h2.ok("init", "--title", "Inner", "--lead-self", "--name", "engineer", "--agent", "codex", "--no-courier")
	b = regexp.MustCompile(`Crew ([a-z0-9]{6})`).FindStringSubmatch(out)[1]
	h2.env["HC_TERMINAL_ID"] = "t1"
	out = h2.ok("remove", "engineer", "--crew", a)
	if strings.Contains(out, "hc kill t2") || !strings.Contains(out, "it is in crew "+b+" now") {
		t.Errorf("remove said:\n%s", out)
	}
	if got, _ := h2.core.Get(t.Context(), "t2"); got.State != "live" || got.Labels["maestro.crew"] != b || got.Labels["maestro.member"] != "engineer" {
		t.Errorf("remove from crew %s touched crew %s's lead: %+v", a, b, got)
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
