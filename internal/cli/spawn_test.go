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

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

func (h *harness) member(id, name string) *crew.Member {
	h.t.Helper()
	var c crew.Crew
	if err := json.Unmarshal([]byte(h.core.Doc("maestro-"+id)), &c); err != nil {
		h.t.Fatal(err)
	}
	return c.Members[name]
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
	id := h.crew()
	out := h.ok("add", "reviewer", "--agent", "claude", "--role", "review", "--spawn", "--model", "opus-5")
	if len(h.core.Runs) != 1 {
		t.Fatalf("runs = %+v", h.core.Runs)
	}
	run := h.core.Runs[0]
	s := run.Spec
	if len(s.Argv) != 4 || strings.Join(s.Argv[:3], " ") != "claude --model opus-5" || !strings.HasPrefix(s.Argv[3], "You are reviewer, the review in") {
		t.Errorf("argv = %q", s.Argv)
	}
	wantEnv := map[string]string{"MAESTRO_CREW": id, "MAESTRO_MEMBER": "reviewer"}
	wantLabels := map[string]string{"maestro.crew": id, "maestro.member": "reviewer", "maestro.role": "review"}
	if !mapsEqual(s.Env, wantEnv) || !mapsEqual(s.Labels, wantLabels) {
		t.Errorf("env = %v, labels = %v", s.Env, s.Labels)
	}
	if s.Name != "reviewer" || !s.OutliveParent || s.Cwd != h.dir || s.On != "" {
		t.Errorf("spec = %+v", s)
	}
	m := h.member(id, "reviewer")
	if m == nil || m.Terminal != run.Address || m.Cwd != h.dir || m.Model != "opus-5" || m.Mode != crew.Shared {
		t.Errorf("member = %+v", m)
	}
	if !strings.Contains(out, "reviewer joined crew "+id) || !strings.Contains(out, run.Address) {
		t.Errorf("add said %q", out)
	}
	// It receives posts like any member.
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
	h.crew()
	h.fails("known agents: agy, claude, codex, pi", "add", "x", "--agent", "gemini", "--spawn")
	h.fails("either --terminal or --spawn", "add", "x", "--agent", "claude", "--spawn", "--terminal", "t9")
	h.fails("need --spawn", "add", "x", "--agent", "claude", "--terminal", "t9", "--model", "m")
	h.fails("engineer is already in the crew", "add", "engineer", "--agent", "claude", "--spawn")
	h.fails("member name", "add", "Bad_Name", "--agent", "claude", "--spawn")
	h.fails("cannot share this checkout", "add", "x", "--agent", "claude", "--spawn", "--on", "box")
	h.fails("--on needs --cwd with an absolute folder", "add", "x", "--agent", "claude", "--spawn", "--on", "box", "--mode", "readonly")
	h.fails("--on needs --cwd with an absolute folder", "add", "x", "--agent", "claude", "--spawn", "--on", "box", "--mode", "readonly", "--cwd", "src")
	if len(h.core.Runs) != 0 {
		t.Fatalf("started %+v", h.core.Runs)
	}
}

func TestSpawnPicksAFreeTerminalName(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.crew()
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

func TestSpawnRemote(t *testing.T) {
	h := newHarness(t)
	h.crew()
	var ons []string
	h.core.ExecFunc = func(ctx context.Context, s hc.ExecSpec) (hc.ExecResult, error) {
		ons = append(ons, s.On)
		return hc.ExecResult{Code: 1}, nil // the probe finds no installed baton on box
	}
	h.ok("add", "qa", "--agent", "codex", "--spawn", "--on", "box", "--mode", "readonly", "--cwd", "/srv/shop")
	r := h.core.Runs[0]
	if r.Spec.On != "box" || r.Spec.Cwd != "/srv/shop" || !strings.HasPrefix(r.Address, "box/") {
		t.Fatalf("run = %+v", r)
	}
	if e := r.Spec.Env; e["MAESTRO_OUTBOX"] != "1" || e["MAESTRO_MEMBER"] != "qa" || e["MAESTRO_CREW"] == "" {
		t.Errorf("remote env = %v", e)
	}
	if !slices.Equal(ons, []string{"box"}) {
		t.Errorf("probed on %q", ons)
	}
	h.repo(true)
	h.core.ExecFunc = func(ctx context.Context, s hc.ExecSpec) (hc.ExecResult, error) {
		ons = append(ons, s.On)
		if s.Argv[0] != "git" {
			return hc.ExecResult{Code: 1}, nil
		}
		return hctest.LocalExec(ctx, s)
	}
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--on", "box", "--mode", "worktree", "--cwd", h.dir)
	if len(ons) == 0 || slices.ContainsFunc(ons, func(on string) bool { return on != "box" }) {
		t.Fatalf("git ran on %q", ons)
	}
}

func TestSpawnWorktree(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.crew()
	h.repo(false)
	h.fails("git does not ignore .worktrees/", "add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")
	if len(h.core.Runs) != 0 || h.member(id, "dev") != nil {
		t.Fatal("spawned without an ignored .worktrees")
	}
	os.WriteFile(filepath.Join(h.dir, ".gitignore"), []byte(".worktrees/\n"), 0o644)
	h.git("add", ".gitignore")
	h.git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "ignore")
	os.Mkdir(filepath.Join(h.dir, "src"), 0o755)
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree", "--cwd", "src")
	m := h.member(id, "dev")
	root, _ := filepath.EvalSymlinks(h.dir)
	want := filepath.Join(root, ".worktrees", "maestro-"+id+"-dev")
	if m == nil || m.Cwd != want || len(m.Base) != 40 || h.core.Runs[0].Spec.Cwd != want {
		t.Fatalf("member = %+v, want cwd %s", m, want)
	}
	if !strings.Contains(h.core.Runs[0].Spec.Argv[1], "own git worktree on branch maestro/"+id+"/dev") {
		t.Errorf("brief = %s", h.core.Runs[0].Spec.Argv[1])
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
	h.crew()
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
	h.fails("nobody is not in the crew; members: dev, engineer, pm", "diff", "nobody")
}

func TestKillAndRevive(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.crew()
	h.ok("add", "dev", "--agent", "codex", "--role", "impl", "--spawn")
	first := h.core.Runs[0].Address
	h.core.SetStatus(first, "working")
	h.fails("dev is still running", "revive", "dev")
	h.ok("kill", "dev")
	if st := h.ok("status"); !regexp.MustCompile(first + ` +gone`).MatchString(st) {
		t.Errorf("status after kill:\n%s", st)
	}
	if h.member(id, "dev") == nil {
		t.Fatal("kill dropped the member")
	}
	h.fails("dev is not running", "kill", "dev")
	h.ok("revive", "dev")
	if len(h.core.Runs) != 2 {
		t.Fatalf("runs = %d", len(h.core.Runs))
	}
	r := h.core.Runs[1]
	if r.Spec.Name != "dev" || r.Spec.Cwd != h.dir || r.Spec.Labels["maestro.role"] != "impl" || r.Spec.Env["MAESTRO_MEMBER"] != "dev" {
		t.Errorf("revive spec = %+v", r.Spec)
	}
	if b := r.Spec.Argv[len(r.Spec.Argv)-1]; !strings.Contains(b, "restarted") || !strings.Contains(b, "baton read --me") {
		t.Errorf("revive brief = %q", b)
	}
	if m := h.member(id, "dev"); m.Terminal != r.Address {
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
	id := h.crew()
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	h.ok("kill", "dev")
	// Another revive records its terminal between this revive's read and its write.
	st := &crew.Store{Core: h.core}
	raced := false
	h.core.BeforeSet = func(name string) {
		if name == "maestro-"+id && !raced {
			raced = true
			st.SetTerminal(context.Background(), id, "dev", h.core.Runs[0].Address, "t999", "")
		}
	}
	h.fails("dev moved to t999 meanwhile", "revive", "dev")
	h.core.BeforeSet = nil
	if got, _ := h.core.Get(context.Background(), h.core.Runs[1].Address); got.State != "finished" {
		t.Errorf("the losing revive left %s %s", h.core.Runs[1].Address, got.State)
	}
	if m := h.member(id, "dev"); m.Terminal != "t999" {
		t.Errorf("terminal = %s", m.Terminal)
	}
}

func TestRemoveUnbindsAnAgentBatonDidNotStart(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	out := h.ok("remove", "engineer")
	if !strings.Contains(out, "Its terminal t2 keeps running") {
		t.Errorf("remove said %q", out)
	}
	got, _ := h.core.Get(context.Background(), "t2")
	if got.State != "live" || len(got.Labels) != 0 {
		t.Errorf("t2 = %s %v", got.State, got.Labels)
	}
	if h.member(id, "engineer") != nil {
		t.Error("engineer is still in the crew")
	}
}

func TestSpawnWorktreeErrors(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.crew()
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

	// When joining fails after the worktree exists, the message says where it stays.
	st := &crew.Store{Core: h.core}
	raced := false
	h.core.BeforeSet = func(name string) {
		if name == "maestro-"+id && !raced {
			raced = true
			st.Add(context.Background(), id, crew.Member{Name: "rev", Agent: "pi"})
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
	id := h.crew()
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	addr := h.core.Runs[0].Address
	h.env["MAESTRO_MEMBER"] = "dev"
	h.env["HC_TERMINAL_ID"] = "" // not pm's terminal, which would contradict MAESTRO_MEMBER
	h.ok("lease", "src/**")
	h.env["MAESTRO_MEMBER"] = "engineer"
	h.ok("lease", "docs/**")
	delete(h.env, "MAESTRO_MEMBER")
	h.fails("pm leads the crew", "remove", "pm")
	out := h.ok("remove", "dev")
	if !strings.Contains(out, "Removed dev") {
		t.Errorf("remove said %q", out)
	}
	if got, _ := h.core.Get(context.Background(), addr); got.State != "finished" {
		t.Errorf("terminal state = %s", got.State)
	}
	if h.member(id, "dev") != nil {
		t.Error("dev is still in the crew")
	}
	if doc := h.core.Doc("maestro-" + id); strings.Contains(doc, `"member":"dev"`) || !strings.Contains(doc, `"member":"engineer"`) {
		t.Errorf("leases = %s", doc)
	}
	h.fails("dev is not in the crew", "remove", "dev")
}

// With the courier running, as init starts it by default, spawn, kill, revive and close keep it apart from
// the members.
func TestMemberLifecycleWithACourier(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.crewWith()
	h.repo(true)
	if len(h.core.Runs) != 1 || len(h.started()) != 0 {
		t.Fatalf("runs after init = %+v", h.core.Runs)
	}
	courier := h.core.Runs[0].Address
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")
	dev := h.started()[0]
	if m := h.member(id, "dev"); m.Terminal != dev.Address || dev.Address == courier {
		t.Fatalf("dev at %s, ran %s, courier %s", m.Terminal, dev.Address, courier)
	}
	h.ok("kill", "dev", "--force")
	h.ok("revive", "dev")
	again := h.started()[1]
	if m := h.member(id, "dev"); m.Terminal != again.Address || again.Address == courier {
		t.Fatalf("revived dev at %s, ran %s", m.Terminal, again.Address)
	}
	if got, _ := h.core.Get(t.Context(), courier); got.State != "live" {
		t.Fatalf("the courier is %s after kill and revive", got.State)
	}
	out := h.ok("close", "--cleanup")
	if !strings.Contains(out, "Stopped courier "+courier) || !strings.Contains(out, "worktree remove '"+h.member(id, "dev").Cwd+"'") {
		t.Fatalf("close said:\n%s", out)
	}
	if got, _ := h.core.Get(t.Context(), again.Address); got.State != "live" {
		t.Fatalf("close ended dev: %s", got.State)
	}
}

func TestReviveRepeatsThePostsTypedLastIntoTheOldTerminal(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.crew()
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
