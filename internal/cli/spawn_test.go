package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

func (h *harness) player(id, name string) *ensemble.Player {
	h.t.Helper()
	var c ensemble.Ensemble
	if err := json.Unmarshal([]byte(h.core.Doc("maestro-v2-"+id)), &c); err != nil {
		h.t.Fatal(err)
	}
	return c.Players[name]
}

func (h *harness) fails(want string, args ...string) {
	h.t.Helper()
	_, errs, code := h.run(args...)
	if code == 0 || !strings.Contains(errs, want) {
		h.t.Fatalf("baton %s: exit %d, %q; want an error with %q", strings.Join(args, " "), code, errs, want)
	}
}

// repo makes h.dir a git repository with one commit; ignore lists .worktrees/ in .gitignore.
func (h *harness) repo(ignore bool) {
	h.git("-c", "init.defaultBranch=main", "init", "-q")
	os.WriteFile(filepath.Join(h.dir, "README.md"), []byte("shop\n"), 0o644)
	if ignore {
		os.WriteFile(filepath.Join(h.dir, ".gitignore"), []byte(".worktrees/\n"), 0o644)
	}
	h.git("add", ".")
	h.git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "start")
	h.core.ExecFunc = hctest.LocalExec
}

func TestSpawnStartsTheAgent(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	out := h.ok("add", "reviewer", "--agent", "claude", "--role", "review", "--spawn", "--model", "opus-5")
	if len(h.core.Runs) != 1 {
		t.Fatalf("runs = %+v", h.core.Runs)
	}
	run := h.core.Runs[0]
	s := run.Spec
	if len(s.Argv) != 6 || strings.Join(s.Argv[3:5], " ") != "--model opus-5" || !strings.HasPrefix(s.Argv[5], "You are reviewer, the review in") {
		t.Errorf("argv = %q", s.Argv)
	}
	wantEnv := map[string]string{"MAESTRO_ENSEMBLE": id, "MAESTRO_PLAYER": "reviewer"}
	wantLabels := map[string]string{"maestro.ensemble": id, "maestro.player": "reviewer", "maestro.role": "review"}
	if !mapsEqual(s.Env, wantEnv) || !mapsEqual(s.Labels, wantLabels) {
		t.Errorf("env = %v, labels = %v", s.Env, s.Labels)
	}
	if s.Name != "reviewer" || !s.OutliveParent || s.Cwd != h.dir || s.On != "" {
		t.Errorf("spec = %+v", s)
	}
	m := h.player(id, "reviewer")
	if m == nil || m.Terminal != run.Address || m.Cwd != h.dir || m.Model != "opus-5" || m.Mode != ensemble.Shared {
		t.Errorf("player = %+v", m)
	}
	if !strings.Contains(out, "reviewer joined ensemble "+id) || !strings.Contains(out, run.Address) {
		t.Errorf("add said %q", out)
	}
	// It receives posts like any player.
	h.core.SetStatus(run.Address, "idle")
	h.ok("cue", "@reviewer", "look at the cart")
	if sent := h.core.SentTo(run.Address); len(sent) != 1 || !strings.Contains(sent[0], "look at the cart") {
		t.Errorf("typed %q", sent)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestSpawnRefusesBadRequests(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.ensemble()
	h.fails("known agents: agy, claude, codex, pi", "add", "x", "--agent", "gemini", "--spawn")
	h.fails("either --terminal or --spawn", "add", "x", "--agent", "claude", "--spawn", "--terminal", "t9")
	h.fails("need --spawn", "add", "x", "--agent", "claude", "--terminal", "t9", "--model", "m")
	h.fails("engineer is already in the ensemble", "add", "engineer", "--agent", "claude", "--spawn")
	h.fails("player name", "add", "Bad_Name", "--agent", "claude", "--spawn")
	h.fails("flag provided but not defined: -on", "add", "x", "--agent", "claude", "--spawn", "--on", "box")
	h.fails("every player runs on the machine that holds the ensemble", "add", "x", "--agent", "claude", "--terminal", "box/t1")
	if len(h.core.Runs) != 0 {
		t.Fatalf("started %+v", h.core.Runs)
	}
}

func TestSpawnPicksAFreeTerminalName(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.roomFor("5")
	ctx := context.Background()
	h.core.Run(ctx, hc.RunSpec{Name: "qa"})
	h.core.Run(ctx, hc.RunSpec{Name: "pi"})
	h.core.Run(ctx, hc.RunSpec{Name: "pi-" + id})
	h.ok("add", "qa", "--agent", "agy", "--spawn")
	h.ok("add", "pi", "--agent", "pi", "--spawn")
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	var names []string
	for _, r := range h.core.Runs[3:] {
		names = append(names, r.Spec.Name)
	}
	if want := []string{"qa-" + id, "pi-" + id + "-2", "dev"}; !slices.Equal(names, want) {
		t.Fatalf("names = %q, want %q", names, want)
	}
}

func TestSpawnWorktree(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.repo(false)
	h.fails("git does not ignore .worktrees/", "add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")
	if len(h.core.Runs) != 0 || h.player(id, "dev") != nil {
		t.Fatal("spawned without an ignored .worktrees")
	}
	os.WriteFile(filepath.Join(h.dir, ".gitignore"), []byte(".worktrees/\n"), 0o644)
	h.git("add", ".gitignore")
	h.git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "ignore")
	os.Mkdir(filepath.Join(h.dir, "src"), 0o755)
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree", "--cwd", "src")
	m := h.player(id, "dev")
	root, _ := filepath.EvalSymlinks(h.dir)
	want := filepath.Join(root, ".worktrees", "maestro-"+id+"-dev")
	if m == nil || m.Cwd != want || len(m.Base) != 40 || h.core.Runs[0].Spec.Cwd != want {
		t.Fatalf("player = %+v, want cwd %s", m, want)
	}
	if argv := h.core.Runs[0].Spec.Argv; !strings.Contains(argv[len(argv)-1], "own git worktree on branch maestro/"+id+"/dev") {
		t.Errorf("brief = %s", argv[len(argv)-1])
	}
	head, err := hctest.LocalExec(context.Background(), hc.ExecSpec{Argv: []string{"git", "-C", want, "branch", "--show-current"}})
	if err != nil || strings.TrimSpace(string(head.Stdout)) != "maestro/"+id+"/dev" {
		t.Fatalf("worktree branch = %q %v", head.Stdout, err)
	}

	// diff covers commits and edits since the branch point.
	os.WriteFile(filepath.Join(want, "cart.go"), []byte("package cart\n"), 0o644)
	run := func(args ...string) {
		if _, err := hctest.LocalExec(context.Background(), hc.ExecSpec{Argv: append([]string{"git", "-C", want}, args...)}); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "cart.go")
	run("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "cart")
	os.WriteFile(filepath.Join(want, "README.md"), []byte("shop\nmore\n"), 0o644)
	stat := h.ok("diff", "dev", "--stat")
	if !strings.Contains(stat, "cart.go") || !strings.Contains(stat, "README.md") {
		t.Errorf("diff --stat = %q", stat)
	}
	if d := h.ok("diff", "dev"); !strings.Contains(d, "+package cart") {
		t.Errorf("diff = %q", d)
	}
	h.fails("not started by baton", "diff", "engineer")
	if _, errs, _ := h.run("diff", "dev"); strings.Contains(errs, "everyone's") {
		t.Errorf("a worktree diff carries the shared note: %q", errs)
	}

	os.WriteFile(filepath.Join(want, "new.go"), []byte("package cart\n"), 0o644)
	if stat := h.ok("diff", "dev", "--stat"); !strings.Contains(stat, "Untracked, not in the diff:\n  new.go\n") {
		t.Errorf("diff --stat with an untracked file = %q", stat)
	}
}

func TestSharedDiffAgainstHead(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.ensemble()
	h.repo(true)
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	os.WriteFile(filepath.Join(h.dir, "README.md"), []byte("shop\nedit\n"), 0o644)
	if d := h.ok("diff", "dev"); !strings.Contains(d, "+edit") {
		t.Errorf("diff = %q", d)
	}
	if _, errs, _ := h.run("diff", "dev", "--stat"); !strings.Contains(errs, "dev works in a shared checkout, so this is everyone's uncommitted change") {
		t.Errorf("shared diff note = %q", errs)
	}
	os.WriteFile(filepath.Join(h.dir, "README.md"), []byte("shop\n"), 0o644)
	if d, errs, code := h.run("diff", "dev"); code != 0 || d != "" || !strings.Contains(errs, "No uncommitted changes in "+h.dir+".\n") {
		t.Errorf("clean diff: exit %d, stdout %q, stderr %q", code, d, errs)
	}
	h.fails("nobody is not in the ensemble; players: dev, engineer, pm", "diff", "nobody")
}

func TestKillAndRevive(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.ok("add", "dev", "--agent", "codex", "--role", "impl", "--spawn")
	first := h.core.Runs[0].Address
	h.core.SetStatus(first, "working")
	h.fails("dev is still running", "revive", "dev")
	h.ok("kill", "dev")
	if st := h.ok("status"); !regexp.MustCompile(first + ` +gone`).MatchString(st) {
		t.Errorf("status after kill:\n%s", st)
	}
	if h.player(id, "dev") == nil {
		t.Fatal("kill dropped the player")
	}
	h.fails("dev is not running", "kill", "dev")
	h.ok("revive", "dev")
	if len(h.core.Runs) != 2 {
		t.Fatalf("runs = %d", len(h.core.Runs))
	}
	r := h.core.Runs[1]
	if r.Spec.Name != "dev" || r.Spec.Cwd != h.dir || r.Spec.Labels["maestro.role"] != "impl" || r.Spec.Env["MAESTRO_PLAYER"] != "dev" {
		t.Errorf("revive spec = %+v", r.Spec)
	}
	if b := r.Spec.Argv[len(r.Spec.Argv)-1]; !strings.Contains(b, "restarted") || !strings.Contains(b, "baton read --me") {
		t.Errorf("revive brief = %q", b)
	}
	if m := h.player(id, "dev"); m.Terminal != r.Address {
		t.Errorf("terminal = %s, want %s", m.Terminal, r.Address)
	}
	h.fails("baton did not start engineer", "kill", "engineer")
	if got, _ := h.core.Get(context.Background(), "t2"); got.State != "live" {
		t.Fatal("refused kill still ended engineer")
	}
	if out := h.ok("kill", "engineer", "--force"); strings.Contains(out, "revive") {
		t.Errorf("forced kill said %q", out)
	}
	h.fails("engineer was not started by baton", "revive", "engineer")
}

func TestReviveRaceKeepsOneTerminal(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	h.ok("kill", "dev")
	// Another revive records its terminal between this revive's read and its write.
	st := &ensemble.Store{Core: h.core}
	raced := false
	h.core.BeforeSet = func(name string) {
		if name == "maestro-v2-"+id && !raced {
			raced = true
			st.SetTerminal(context.Background(), id, "dev", h.core.Runs[0].Address, "t999")
		}
	}
	h.fails("dev moved to t999 meanwhile", "revive", "dev")
	h.core.BeforeSet = nil
	if got, _ := h.core.Get(context.Background(), h.core.Runs[1].Address); got.State != "finished" {
		t.Errorf("the losing revive left %s %s", h.core.Runs[1].Address, got.State)
	}
	if m := h.player(id, "dev"); m.Terminal != "t999" {
		t.Errorf("terminal = %s", m.Terminal)
	}
}

func TestRemoveUnbindsAnAgentBatonDidNotStart(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	out := h.ok("remove", "engineer")
	if !strings.Contains(out, "Its terminal t2 keeps running") {
		t.Errorf("remove said %q", out)
	}
	got, _ := h.core.Get(context.Background(), "t2")
	if got.State != "live" || len(got.Labels) != 0 {
		t.Errorf("t2 = %s %v", got.State, got.Labels)
	}
	if h.player(id, "engineer") != nil {
		t.Error("engineer is still in the ensemble")
	}
}

func TestSpawnWorktreeErrors(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.repo(true)
	var timeouts []float64
	h.core.ExecFunc = func(ctx context.Context, s hc.ExecSpec) (hc.ExecResult, error) {
		if slices.Contains(s.Argv, "worktree") {
			timeouts = append(timeouts, s.Timeout)
		}
		return hctest.LocalExec(ctx, s)
	}
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")
	if len(timeouts) != 1 || timeouts[0] < 600 {
		t.Errorf("worktree add timeouts = %v", timeouts)
	}
	h.ok("remove", "dev")
	// Re-adding finds the kept branch and worktree; git's own reason reaches the user.
	h.fails("already exists", "add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")

	// When the seat is taken away during the start, the message says where the worktree stays.
	later := &ensemble.Store{Core: h.core, Now: func() time.Time { return time.Now().Add(time.Hour) }}
	writes := 0
	h.core.BeforeSet = func(name string) {
		if name == "maestro-v2-"+id {
			if writes++; writes == 2 { // the first write reserved the seat; this one seats the player
				later.Remove(context.Background(), id, "rev")
			}
		}
	}
	h.fails("its worktree stays at", "add", "rev", "--agent", "codex", "--spawn", "--mode", "worktree")
	h.core.BeforeSet = nil
	if got, _ := h.core.Get(context.Background(), h.core.Runs[len(h.core.Runs)-1].Address); got.State != "finished" {
		t.Error("the terminal of a failed join is still running")
	}
}

func TestRemove(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	addr := h.core.Runs[0].Address
	h.env["MAESTRO_PLAYER"] = "dev"
	h.env["HC_TERMINAL_ID"] = "" // not pm's terminal, which would contradict MAESTRO_PLAYER
	h.ok("lease", "src/**")
	h.env["MAESTRO_PLAYER"] = "engineer"
	h.ok("lease", "docs/**")
	delete(h.env, "MAESTRO_PLAYER")
	h.fails("pm conducts the ensemble", "remove", "pm")
	out := h.ok("remove", "dev")
	if !strings.Contains(out, "Removed dev") {
		t.Errorf("remove said %q", out)
	}
	if got, _ := h.core.Get(context.Background(), addr); got.State != "finished" {
		t.Errorf("terminal state = %s", got.State)
	}
	if h.player(id, "dev") != nil {
		t.Error("dev is still in the ensemble")
	}
	if doc := h.core.Doc("maestro-v2-" + id); strings.Contains(doc, `"player":"dev"`) || !strings.Contains(doc, `"player":"engineer"`) {
		t.Errorf("leases = %s", doc)
	}
	h.fails("dev is not in the ensemble", "remove", "dev")
}

// With the courier running, as init starts it by default, spawn, kill, revive and close keep it apart from
// the players.
func TestPlayerLifecycleWithACourier(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensembleWith()
	h.repo(true)
	if len(h.core.Runs) != 1 || len(h.started()) != 0 {
		t.Fatalf("runs after init = %+v", h.core.Runs)
	}
	courier := h.core.Runs[0].Address
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")
	dev := h.started()[0]
	if m := h.player(id, "dev"); m.Terminal != dev.Address || dev.Address == courier {
		t.Fatalf("dev at %s, ran %s, courier %s", m.Terminal, dev.Address, courier)
	}
	h.ok("kill", "dev", "--force")
	h.ok("revive", "dev")
	again := h.started()[1]
	if m := h.player(id, "dev"); m.Terminal != again.Address || again.Address == courier {
		t.Fatalf("revived dev at %s, ran %s", m.Terminal, again.Address)
	}
	if got, _ := h.core.Get(t.Context(), courier); got.State != "live" {
		t.Fatalf("the courier is %s after kill and revive", got.State)
	}
	out := h.ok("close", "--cleanup")
	if !strings.Contains(out, "Stopped courier "+courier) || !strings.Contains(out, "worktree remove '"+h.player(id, "dev").Cwd+"'") {
		t.Fatalf("close said:\n%s", out)
	}
	if got, _ := h.core.Get(t.Context(), again.Address); got.State != "live" {
		t.Fatalf("close ended dev: %s", got.State)
	}
}

func TestReviveRepeatsThePostsTypedLastIntoTheOldTerminal(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.ensemble()
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	first := h.core.Runs[0].Address
	h.core.SetStatus(first, "idle")
	for i := 1; i <= 6; i++ {
		h.ok("cue", fmt.Sprintf("@dev step %d", i))
	}
	h.ok("cue", "@engineer not for dev")
	if typed := strings.Join(h.core.SentTo(first), "\n"); !strings.Contains(typed, "step 6") {
		t.Fatalf("dev's terminal got %q", typed)
	}
	h.ok("kill", "dev")
	h.ok("cue", "@dev after the kill")
	h.ok("revive", "dev")
	b := h.core.Runs[1].Spec.Argv[len(h.core.Runs[1].Spec.Argv)-1]
	for i := 2; i <= 6; i++ {
		if !strings.Contains(b, fmt.Sprintf("] @dev step %d\n", i)) && !strings.HasSuffix(b, fmt.Sprintf("] @dev step %d", i)) {
			t.Errorf("the revive brief lacks step %d:\n%s", i, b)
		}
	}
	for _, not := range []string{"step 1", "not for dev", "after the kill"} {
		if strings.Contains(b, not) {
			t.Errorf("the revive brief repeats %q:\n%s", not, b)
		}
	}
}
