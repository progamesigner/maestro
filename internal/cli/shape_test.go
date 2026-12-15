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

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

// shapeRuns returns the member runs by member label, skipping the courier.
func (h *harness) shapeRuns() (names []string, specs map[string]hc.RunSpec) {
	specs = map[string]hc.RunSpec{}
	for _, r := range h.core.Runs {
		if n := r.Spec.Labels[crew.LabelMember]; n != "" {
			names = append(names, n)
			specs[n] = r.Spec
		}
	}
	return names, specs
}

func crewID(t *testing.T, out string) string {
	t.Helper()
	m := regexp.MustCompile(`Ensemble ([a-z0-9]{6})`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no ensemble id in %q", out)
	}
	return m[1]
}

func TestShapeTrio(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	out := h.ok("init", "--shape", "trio", "--title", "Checkout", "--goal", "Ship the cart")
	id := crewID(t, out)
	names, specs := h.shapeRuns()
	if !slices.Equal(names, []string{"lead", "impl", "review"}) {
		t.Fatalf("started %q, want lead first", names)
	}
	if specs["lead"].Argv[0] != "claude" || specs["impl"].Argv[0] != "claude" || specs["review"].Argv[0] != "codex" {
		t.Errorf("agents = %s %s %s", specs["lead"].Argv[0], specs["impl"].Argv[0], specs["review"].Argv[0])
	}
	brief := func(n string) string { a := specs[n].Argv; return a[len(a)-1] }
	if !strings.Contains(brief("lead"), "You conduct the ensemble") || !strings.Contains(brief("impl"), "@lead conducts the ensemble") {
		t.Errorf("briefs:\n%s\n---\n%s", brief("lead"), brief("impl"))
	}
	if !strings.Contains(brief("review"), "Do not edit files here") {
		t.Errorf("review brief:\n%s", brief("review"))
	}
	if c := h.crewDoc(id); c.Lead != "lead" || c.Members["review"].Mode != crew.Readonly || c.Members["impl"].Cwd != h.dir {
		t.Errorf("ensemble = lead %s, players %+v", c.Lead, c.Members)
	}
	if !strings.Contains(out, "courier runs in") {
		t.Errorf("init said %q", out)
	}
	var posts []crew.Post
	json.Unmarshal([]byte(h.ok("read", "--json", "--crew", id)), &posts)
	if len(posts) != 1 || posts[0].From != crew.You || !slices.Equal(posts[0].To, []string{"lead"}) {
		t.Fatalf("posts = %+v", posts)
	}
	want := `@lead You lead this ensemble. Goal: Ship the cart. Players: impl (claude, implementer, shared), review (codex, reviewer, readonly). ` +
		`Split the goal into tasks with baton task add "title" --to NAME, and ask @you for decisions.`
	if posts[0].Text != want {
		t.Errorf("goal post:\n%s\nwant:\n%s", posts[0].Text, want)
	}
}

func (h *harness) crewDoc(id string) crew.Crew {
	h.t.Helper()
	var c crew.Crew
	if err := json.Unmarshal([]byte(h.core.Doc("maestro-"+id)), &c); err != nil {
		h.t.Fatal(err)
	}
	return c
}

func TestShapePairWithAgents(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	os.Mkdir(filepath.Join(h.dir, "sub"), 0o755)
	h.ok("init", "--shape", "pair", "--title", "T", "--goal", "G", "--agent-lead", "agy", "--agent-impl", "pi", "--cwd", "sub", "--no-courier")
	names, specs := h.shapeRuns()
	if !slices.Equal(names, []string{"lead", "impl"}) || len(h.core.Runs) != 2 {
		t.Fatalf("started %q (%d runs)", names, len(h.core.Runs))
	}
	if specs["lead"].Argv[0] != "agy" || specs["impl"].Argv[0] != "pi" || specs["impl"].Cwd != h.dir+"/sub" {
		t.Errorf("specs = %+v", specs)
	}
}

func TestShapeRefusesBeforeStartingAnything(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"known agents: agy, claude, codex, pi", []string{"--shape", "trio", "--title", "T", "--goal", "G", "--agent-review", "gemini"}},
		{"a pair has no reviewer", []string{"--shape", "pair", "--title", "T", "--goal", "G", "--agent-review", "codex"}},
		{`shape "quartet"`, []string{"--shape", "quartet", "--title", "T", "--goal", "G"}},
		{"--shape pair needs --goal", []string{"--shape", "pair", "--title", "T"}},
		{"--shape pair needs --title;", []string{"--shape", "pair", "--goal", "G"}},
		{`--shape trio needs --title and --goal (the lead's first post carries it); for example: baton init --shape trio --title "`, []string{"--shape", "trio"}},
		{"either --shape or --lead-self", []string{"--shape", "pair", "--title", "T", "--goal", "G", "--lead-self"}},
		{"need --shape", []string{"--title", "T", "--agent-impl", "codex"}},
		{"--agent, --name, --role go with --lead-self", []string{"--shape", "pair", "--title", "T", "--goal", "G", "--agent", "codex", "--name", "boss", "--role", "x"}},
		{"--name go with --lead-self", []string{"--shape", "pair", "--title", "T", "--goal", "G", "--name", "lead"}},
		{"is not a folder here", []string{"--shape", "pair", "--title", "T", "--goal", "G", "--cwd", "/does/not/exist"}},
		{"is not a folder here", []string{"--shape", "pair", "--title", "T", "--goal", "G", "--cwd", "README.md"}},
	} {
		h.fails(tc.want, append([]string{"init"}, tc.args...)...)
	}
	if len(h.core.Runs) != 0 || len(h.core.Names("maestro-")) != 0 {
		t.Fatalf("started %d terminals, wrote %q", len(h.core.Runs), h.core.Names("maestro-"))
	}
}

func TestShapeFailureEndsWhatItStarted(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.core.FailRun = func(s hc.RunSpec) error {
		if s.Labels[crew.LabelMember] == "review" {
			return errors.New("no codex here")
		}
		return nil
	}
	_, errs, code := h.run("init", "--shape", "trio", "--title", "T", "--goal", "G")
	if code == 0 {
		t.Fatal("init succeeded")
	}
	for _, want := range []string{"could not start review", "no codex here", "ended lead (", "impl (", "closed ensemble", "stays listed as closed"} {
		if !strings.Contains(errs, want) {
			t.Errorf("error lacks %q: %s", want, errs)
		}
	}
	if len(h.core.Runs) != 2 {
		t.Fatalf("runs = %d; the courier should not start", len(h.core.Runs))
	}
	for _, r := range h.core.Runs {
		if got, _ := h.core.Get(t.Context(), r.Address); got.State != "finished" {
			t.Errorf("%s is %s", r.Address, got.State)
		}
	}
	id := regexp.MustCompile(`closed ensemble ([a-z0-9]{6})`).FindStringSubmatch(errs)
	if id == nil || !h.crewDoc(id[1]).Closed || !strings.Contains(h.core.Doc("maestro-index"), `"closed":true`) {
		t.Errorf("ensemble not closed: %s", h.core.Doc("maestro-index"))
	}
}

func TestShapeKickoffIsOneLineWhateverTheGoal(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := crewID(t, h.ok("init", "--shape", "pair", "--title", "T", "--goal", "Fix the cart!\nThen ship it", "--no-courier"))
	var posts []crew.Post
	json.Unmarshal([]byte(h.ok("read", "--json", "--crew", id)), &posts)
	if len(posts) != 1 || !strings.Contains(posts[0].Text, "Goal: Fix the cart! Then ship it. Players:") || strings.Contains(posts[0].Text, "\n") {
		t.Fatalf("posts = %+v", posts)
	}
	h2 := newHarness(t)
	h2.getwd = h2.dir
	id = crewID(t, h2.ok("init", "--shape", "pair", "--title", "T", "--goal", "Why is it slow?", "--no-courier"))
	json.Unmarshal([]byte(h2.ok("read", "--json", "--crew", id)), &posts)
	if !strings.Contains(posts[0].Text, "Goal: Why is it slow? Players:") {
		t.Fatalf("post = %q", posts[0].Text)
	}
}
