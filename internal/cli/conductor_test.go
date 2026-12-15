package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
)

// playerRuns returns the player runs by player label, skipping the courier.
func (h *harness) playerRuns() (names []string, specs map[string]hc.RunSpec) {
	specs = map[string]hc.RunSpec{}
	for _, r := range h.core.Runs {
		if n := r.Spec.Labels[ensemble.LabelPlayer]; n != "" {
			names = append(names, n)
			specs[n] = r.Spec
		}
	}
	return names, specs
}

func ensembleID(t *testing.T, out string) string {
	t.Helper()
	m := regexp.MustCompile(`Ensemble ([a-z0-9]{6})`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no ensemble id in %q", out)
	}
	return m[1]
}

func (h *harness) ensembleDoc(id string) ensemble.Ensemble {
	h.t.Helper()
	var c ensemble.Ensemble
	if err := json.Unmarshal([]byte(h.core.Doc("maestro-v2-"+id)), &c); err != nil {
		h.t.Fatal(err)
	}
	return c
}

func TestConductorAttachHintQuotesBatonHC(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.env["BATON_HC"] = "/opt/Dev  team's tools/hc"
	out := h.ok("init", "--conductor", "claude", "--title", "Checkout", "--goal", "Ship")
	if !strings.Contains(out, `'/opt/Dev  team'\''s tools/hc' attach `) {
		t.Fatalf("attach hint: %s", out)
	}
}

func TestInitConductorStartsOnlyTheConductor(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	out := h.ok("init", "--conductor", "claude", "--title", "Checkout", "--goal", "Ship the cart")
	id := ensembleID(t, out)
	names, specs := h.playerRuns()
	if !slices.Equal(names, []string{"conductor"}) || specs["conductor"].Argv[0] != "claude" {
		t.Fatalf("started %q", names)
	}
	brief := specs["conductor"].Argv[len(specs["conductor"].Argv)-1]
	if !strings.Contains(brief, "You conduct the ensemble") {
		t.Errorf("brief:\n%s", brief)
	}
	c := h.ensembleDoc(id)
	if c.Conductor != "conductor" || c.Repo != h.dir || c.Players["conductor"].Cwd != h.dir || c.Players["conductor"].Role != "conductor" {
		t.Errorf("ensemble = %+v, conductor %+v", c, c.Players["conductor"])
	}
	if !strings.Contains(out, "courier runs in") {
		t.Errorf("init said %q", out)
	}
	var posts []ensemble.Post
	json.Unmarshal([]byte(h.ok("read", "--json", "--ensemble", id)), &posts)
	if len(posts) != 1 || posts[0].From != ensemble.You || !slices.Equal(posts[0].To, []string{"conductor"}) {
		t.Fatalf("posts = %+v", posts)
	}
	want := `@conductor You conduct this ensemble. Goal: Ship the cart. No players yet: start them with baton add NAME --agent AGENT --spawn; ` +
		`the ensemble holds at most 4 players, you included. Split the goal into tasks with baton task add "title" --to NAME, and ask @you for decisions.`
	if posts[0].Text != want {
		t.Errorf("goal post:\n%s\nwant:\n%s", posts[0].Text, want)
	}
}

func TestInitConductorOptionsAndTheRepoPlayersUse(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	os.Mkdir(filepath.Join(h.dir, "sub"), 0o755)
	id := ensembleID(t, h.ok("init", "--conductor", "codex", "--model", "gpt-6", "--name", "boss", "--title", "T", "--goal", "G", "--cwd", "sub", "--no-courier"))
	names, specs := h.playerRuns()
	if !slices.Equal(names, []string{"boss"}) || len(h.core.Runs) != 1 {
		t.Fatalf("started %q (%d runs)", names, len(h.core.Runs))
	}
	if specs["boss"].Cwd != h.dir+"/sub" || !slices.Contains(specs["boss"].Argv, "gpt-6") {
		t.Errorf("spec = %+v", specs["boss"])
	}
	// A player started without --cwd works in the ensemble's folder, wherever the command runs.
	h.ok("add", "dev", "--agent", "pi", "--spawn", "--ensemble", id)
	if _, specs = h.playerRuns(); specs["dev"].Cwd != h.dir+"/sub" {
		t.Errorf("dev works in %s", specs["dev"].Cwd)
	}
	// A plain init keeps the folder too, for the players the person adds.
	h2 := newHarness(t)
	h2.getwd = h2.dir
	if c := h2.ensembleDoc(ensembleID(t, h2.ok("init", "--title", "T", "--no-courier"))); c.Repo != h2.dir || c.Conductor != ensemble.You || len(c.Players) != 0 {
		t.Errorf("plain init = %+v", c)
	}
	if c := h2.ensembleDoc(ensembleID(t, h2.ok("init", "--title", "Big", "--max-players", "8", "--no-courier"))); c.Limit() != 8 {
		t.Errorf("--max-players 8 gave a limit of %d", c.Limit())
	}
	h2.fails("a player limit must be 1 to 32", "init", "--title", "Huge", "--max-players", "40")
}

func TestInitConductorRefusesBeforeStartingAnything(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"known agents: agy, claude, codex, pi", []string{"--conductor", "gemini", "--title", "T", "--goal", "G"}},
		{"--conductor needs --goal", []string{"--conductor", "claude", "--title", "T"}},
		{`--conductor needs --title and --goal (the conductor's first post carries it); for example: baton init --conductor claude --title "`, []string{"--conductor", "claude"}},
		{"either --conductor or --conduct-here", []string{"--conductor", "claude", "--title", "T", "--goal", "G", "--conduct-here"}},
		{"--agent goes with --conduct-here", []string{"--conductor", "claude", "--title", "T", "--goal", "G", "--agent", "codex"}},
		{"--model and --no-hooks need --conductor", []string{"--title", "T", "--model", "x"}},
		{"--name, --role and --agent need --conductor or --conduct-here", []string{"--title", "T", "--name", "boss"}},
		{`player name "You"`, []string{"--conductor", "claude", "--title", "T", "--goal", "G", "--name", "You"}},
		{"is not a folder here", []string{"--conductor", "claude", "--title", "T", "--goal", "G", "--cwd", "/does/not/exist"}},
		{"is not a folder here", []string{"--title", "T", "--cwd", "README.md"}},
	} {
		h.fails(tc.want, append([]string{"init"}, tc.args...)...)
	}
	if len(h.core.Runs) != 0 || len(h.core.Names("maestro-")) != 0 {
		t.Fatalf("started %d terminals, wrote %q", len(h.core.Runs), h.core.Names("maestro-"))
	}
}

func TestInitConductorFailureClosesTheEnsemble(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.core.FailRun = func(s hc.RunSpec) error { return errors.New("no claude here") }
	_, errs, code := h.run("init", "--conductor", "claude", "--title", "T", "--goal", "G")
	if code == 0 {
		t.Fatal("init succeeded")
	}
	for _, want := range []string{"could not start conductor", "no claude here", "closed ensemble", "stays listed as closed"} {
		if !strings.Contains(errs, want) {
			t.Errorf("error lacks %q: %s", want, errs)
		}
	}
	if len(h.core.Runs) != 0 {
		t.Fatalf("runs = %d; the courier should not start", len(h.core.Runs))
	}
	id := regexp.MustCompile(`closed ensemble ([a-z0-9]{6})`).FindStringSubmatch(errs)
	if id == nil || !h.ensembleDoc(id[1]).Closed || len(h.ensembleDoc(id[1]).Players) != 0 {
		t.Errorf("ensemble not closed, or its seat kept: %s", h.core.Doc("maestro-v2-"+id[1]))
	}
}

func TestInitConductorKickoffIsOneLineWhateverTheGoal(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := ensembleID(t, h.ok("init", "--conductor", "claude", "--title", "T", "--goal", "Fix the cart!\nThen ship it", "--no-courier"))
	var posts []ensemble.Post
	json.Unmarshal([]byte(h.ok("read", "--json", "--ensemble", id)), &posts)
	if len(posts) != 1 || !strings.Contains(posts[0].Text, "Goal: Fix the cart! Then ship it. No players yet") || strings.Contains(posts[0].Text, "\n") {
		t.Fatalf("posts = %+v", posts)
	}
}

func TestCwdStartingWithATildeIsTheHomeFolder(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.env["HOME"] = h.dir
	os.Mkdir(filepath.Join(h.dir, "shop"), 0o755)
	if c := h.ensembleDoc(ensembleID(t, h.ok("init", "--title", "T", "--cwd", "~/shop", "--no-courier"))); c.Repo != filepath.Join(h.dir, "shop") {
		t.Fatalf("repo = %q", c.Repo)
	}
}
