package cli

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

// hubHarness has a crew whose hub is machine vps: this machine's core reaches the hub's terminals as vps/tN,
// and has local terminals of its own with the same numbers.
func hubHarness(t *testing.T) (*harness, string) {
	h := newHarness(t)
	id := h.crew()
	for _, a := range []string{"vps/t1", "vps/t2"} {
		h.core.AddTerminal(a, map[string]string{"maestro.crew": id})
	}
	h.core.Statuses = map[string]string{"t1": "idle", "t2": "idle", "vps/t1": "working", "vps/t2": "idle"}
	h.env["MAESTRO_HUB"] = "vps"
	h.env["MAESTRO_MEMBER"] = "pm"
	h.env["HC_TERMINAL_ID"] = "t2" // a local terminal whose number is engineer's on the hub
	return h, id
}

func TestHubTerminalCallsReachTheHub(t *testing.T) {
	h, _ := hubHarness(t)
	if out := h.ok("cue", "@engineer the cart is yours"); !strings.Contains(out, "Delivered to engineer") {
		t.Fatalf("cue said %q", out)
	}
	if got := h.core.SentTo("vps/t2"); len(got) != 1 || !strings.Contains(got[0], "from pm]") {
		t.Fatalf("hub's t2 got %q", got)
	}
	if got := h.core.SentTo("t2"); len(got) != 0 {
		t.Fatalf("the local t2 got %q", got)
	}
	if st := h.ok("status"); !regexp.MustCompile(`pm +claude +lead +shared +t1 +working`).MatchString(st) {
		t.Fatalf("status read the wrong terminals:\n%s", st)
	}

	h.ok("kill", "engineer", "--force")
	if hub, _ := h.core.Get(context.Background(), "vps/t2"); hub.State != "finished" {
		t.Fatalf("the hub's t2 is %s", hub.State)
	}
	if local, _ := h.core.Get(context.Background(), "t2"); local.State != "live" {
		t.Fatalf("the local t2 is %s", local.State)
	}
}

func TestHubSpawnRunsOnTheHub(t *testing.T) {
	h, id := hubHarness(t)
	out := h.ok("add", "qa", "--agent", "codex", "--spawn", "--mode", "readonly", "--cwd", "/srv/shop")
	run := h.core.Runs[len(h.core.Runs)-1]
	if run.Spec.On != "vps" || !strings.HasPrefix(run.Address, "vps/") {
		t.Fatalf("run = %+v", run)
	}
	if _, set := run.Spec.Env["MAESTRO_HUB"]; set {
		t.Errorf("an agent on the hub got MAESTRO_HUB: %v", run.Spec.Env)
	}
	if m := h.member(id, "qa"); m.Terminal != strings.TrimPrefix(run.Address, "vps/") {
		t.Fatalf("recorded %q for %s; %s", m.Terminal, run.Address, out)
	}
	h.fails("run this on the hub", "add", "far", "--agent", "codex", "--spawn", "--on", "lap", "--mode", "readonly", "--cwd", "/srv")
}

func TestHubIgnoresTheLocalTerminalID(t *testing.T) {
	h, _ := hubHarness(t)
	delete(h.env, "MAESTRO_MEMBER")
	// HC_TERMINAL_ID=t2 is a local terminal; it must not make this caller engineer.
	h.ok("cue", "@engineer from whoever runs here")
	if got := h.core.SentTo("vps/t2"); len(got) != 1 || !strings.Contains(got[0], "from you]") {
		t.Fatalf("hub's t2 got %q", got)
	}
	h.fails("run it on the hub", "init", "--title", "X", "--lead-self", "--no-courier")
}

func TestInitUnderAHubStartsTheCourierThere(t *testing.T) {
	h := newHarness(t)
	h.env["MAESTRO_HUB"] = "vps"
	h.core.ExecFunc = func(_ context.Context, s hc.ExecSpec) (hc.ExecResult, error) {
		if s.On == "vps" && s.Argv[0] == "sh" {
			return hc.ExecResult{Stdout: []byte("/home/me/.local/bin/baton")}, nil
		}
		return hc.ExecResult{Code: 1}, nil
	}
	out := h.ok("init", "--title", "Checkout")
	if len(h.core.Runs) != 1 {
		t.Fatalf("runs = %+v; init said %q", h.core.Runs, out)
	}
	run := h.core.Runs[0]
	if run.Spec.On != "vps" || run.Spec.Argv[0] != "/home/me/.local/bin/baton" || run.Spec.Labels["maestro.kind"] != "courier" {
		t.Fatalf("courier run = %+v", run.Spec)
	}
	if want := "Its courier runs in " + strings.TrimPrefix(run.Address, "vps/") + " on vps."; !strings.Contains(out, want) {
		t.Fatalf("init said %q, want %q", out, want)
	}
}

// Under a hub, spawn runs in a folder named as the hub names it: never one resolved on this machine.
func TestHubSpawnNeedsAnAbsoluteFolderThere(t *testing.T) {
	h, _ := hubHarness(t)
	h.getwd = "/home/local/only"
	h.fails("--cwd with an absolute folder on vps", "add", "qa", "--agent", "codex", "--spawn", "--mode", "readonly")
	h.fails("--cwd with an absolute folder on vps", "add", "qa", "--agent", "codex", "--spawn", "--mode", "readonly", "--cwd", "shop")
	if len(h.core.Runs) != 0 {
		t.Fatalf("ran %+v", h.core.Runs)
	}
	h.ok("add", "qa", "--agent", "codex", "--spawn", "--mode", "readonly", "--cwd", "/srv/shop")
	if run := h.core.Runs[0]; run.Spec.Cwd != "/srv/shop" || run.Spec.On != "vps" {
		t.Fatalf("run = %+v", run.Spec)
	}
}

// Under a hub, a terminal is named as this machine sees it, vps/tN, and stored as the hub names it.
func TestHubAddTerminalTranslatesTheAddress(t *testing.T) {
	h, id := hubHarness(t)
	h.core.AddTerminal("vps/t7", nil)
	for _, bad := range []string{"t7", "lap/t3", "vps/lap/t3"} {
		h.fails("name the terminal as vps/tN", "add", "x", "--agent", "codex", "--terminal", bad)
		if h.member(id, "x") != nil {
			t.Fatalf("--terminal %s left a member behind", bad)
		}
	}
	h.ok("add", "x", "--agent", "codex", "--terminal", "vps/t7")
	if m := h.member(id, "x"); m.Terminal != "t7" {
		t.Fatalf("stored %q", m.Terminal)
	}
	if got, _ := h.core.Get(context.Background(), "vps/t7"); got.Labels["maestro.member"] != "x" {
		t.Fatalf("labels = %v", got.Labels)
	}
}

// A binding that fails leaves no member behind: the courier would type its posts into the wrong terminal.
func TestAddFailsWhenTheTerminalCannotBeLabelled(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.fails("t9", "add", "x", "--agent", "codex", "--terminal", "t9")
	if h.member(id, "x") != nil {
		t.Fatal("a member bound to no terminal stayed in the crew")
	}
}

// Under a hub, a member on a machine this one cannot reach is shown as unknown, not gone.
func TestHubShowsRemoteMembersAsUnknown(t *testing.T) {
	h, id := hubHarness(t)
	if _, err := (&crew.Store{Core: h.core}).Add(context.Background(), id, crew.Member{Name: "far", Agent: "codex", Mode: crew.Readonly, Terminal: "box/t3"}); err != nil {
		t.Fatal(err)
	}
	if out := h.ok("status"); !regexp.MustCompile(`box/t3 +- `).MatchString(out) || strings.Contains(out, "gone") {
		t.Fatalf("status:\n%s", out)
	}
	out := h.ok("snapshot", "--json")
	var snap crew.Snapshot
	if err := json.Unmarshal([]byte(out), &snap); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, m := range snap.Members {
		if m.Name == "far" && m.Status != "" {
			t.Fatalf("far is %q", m.Status)
		}
	}
	for _, n := range snap.NeedsYou {
		if n.Member == "far" {
			t.Fatalf("far needs you: %+v", n)
		}
	}
}

// Under a hub, a member two hops away is neither removed, killed, revived nor left out of close unseen.
func TestHubRefusesToActOnMembersItCannotSee(t *testing.T) {
	h, id := hubHarness(t)
	h.core.AddTerminal("box/t3", map[string]string{"maestro.crew": id, "maestro.member": "far"})
	far := crew.Member{Name: "far", Agent: "codex", Mode: crew.Worktree, Terminal: "box/t3", On: "box", Cwd: "/srv/far"}
	if _, err := (&crew.Store{Core: h.core}).Add(context.Background(), id, far); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"remove", "kill", "revive"} {
		h.fails("far runs on box, which this machine reaches only through the hub", cmd, "far")
	}
	if h.member(id, "far") == nil {
		t.Fatal("far was removed")
	}
	if got, _ := h.core.Get(context.Background(), "box/t3"); got.State != "live" {
		t.Fatalf("far's terminal is %s", got.State)
	}
	if out := h.ok("close"); !strings.Contains(out, "far (on box, status unknown)") {
		t.Fatalf("close said:\n%s", out)
	}
}

// Under a hub, close --cleanup asks the hub's git about a hub member's worktree, not this machine's.
func TestHubCleanupAsksTheHubAboutWorktrees(t *testing.T) {
	h, id := hubHarness(t)
	h.core.AddTerminal("vps/t5", map[string]string{"maestro.crew": id})
	wt := crew.Member{Name: "wt", Agent: "codex", Mode: crew.Worktree, Terminal: "t5", Cwd: "/srv/shop/.worktrees/wt"}
	if _, err := (&crew.Store{Core: h.core}).Add(context.Background(), id, wt); err != nil {
		t.Fatal(err)
	}
	h.core.ExecFunc = func(_ context.Context, s hc.ExecSpec) (hc.ExecResult, error) {
		if s.On == "vps" && slices.Contains(s.Argv, "rev-parse") {
			return hc.ExecResult{Stdout: []byte("/srv/shop/.worktrees/wt\n/srv/shop/.git/worktrees/wt\n/srv/shop/.git\n")}, nil
		}
		return hc.ExecResult{Code: 1}, nil
	}
	out := h.ok("close", "--cleanup")
	if want := "on vps: git -C '/srv/shop' worktree remove '/srv/shop/.worktrees/wt'"; !strings.Contains(out, want) {
		t.Fatalf("close lacks %q:\n%s", want, out)
	}
}

// Under a hub, a local terminal number names nobody, so it must not pick the crew a lease check runs against.
func TestHubLeaseCheckIgnoresTheLocalTerminalID(t *testing.T) {
	h := newHarness(t)
	h.crew() // pm on t1, engineer on t2
	h.git("init", "-q")
	h.write("src/x.go", "x")
	h.git("add", ".")
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("lease", "src/**")
	h.core.AddTerminal("t3", nil)
	h.env["HC_TERMINAL_ID"] = "t3"
	h.ok("init", "--title", "Other", "--lead-self", "--name", "pm", "--agent", "claude", "--no-courier")

	h.env["MAESTRO_HUB"] = "vps"
	h.env["MAESTRO_MEMBER"] = "pm"
	h.env["HC_TERMINAL_ID"] = "t2" // engineer's number in the first crew, but a local terminal here
	if _, errs, code := h.run("lease", "check", "--staged"); code != 0 || strings.Contains(errs, "cannot commit") {
		t.Fatalf("checked against the crew of the local t2: %d %s", code, errs)
	}
}

// Under a hub, pass posts with no via: the local HC_TERMINAL_ID names no terminal of the crew.
func TestHubPassPostsWithoutTheLocalTerminal(t *testing.T) {
	h, _ := hubHarness(t)
	h.ok("pass", "engineer")
	var posts []crew.Post
	if err := json.Unmarshal([]byte(h.ok("read", "--json")), &posts); err != nil || len(posts) != 1 {
		t.Fatalf("posts %v, %v", posts, err)
	}
	if posts[0].Via != "" {
		t.Errorf("pass posted via %q", posts[0].Via)
	}
}
