package ensemble

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/snapshot.json")

// golden is the repository-level fixture the panel tests against.
const golden = "../../testdata/snapshot.json"

// clock is a Store clock tests can move.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func snapshotEnsemble(t *testing.T) (*Store, *hctest.Core, *Ensemble, *clock) {
	t.Helper()
	s, core, c := newEnsemble(t)
	ck := &clock{t0}
	s.Now = ck.now
	for _, a := range []string{"t1", "t2", "t3"} {
		core.Report(a, hc.AgentStatus{State: "working"}, t0)
	}
	return s, core, c, ck
}

func needs(snap *Snapshot) string {
	var out []string
	for _, n := range snap.NeedsYou {
		switch n.Type {
		case NeedPost:
			out = append(out, fmt.Sprintf("post:%d", n.Seq))
		default:
			out = append(out, n.Type+":"+n.Player)
		}
	}
	return strings.Join(out, " ")
}

func TestSnapshotNeedsYou(t *testing.T) {
	ctx := context.Background()
	idle := hc.AgentStatus{State: "idle"}
	for _, tc := range []struct {
		name  string
		setup func(s *Store, core *hctest.Core, c *Ensemble, ck *clock)
		want  string
	}{
		{"all working", func(*Store, *hctest.Core, *Ensemble, *clock) {}, ""},
		{"order is blocked, posts, idle, errors", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			core.Report("t1", hc.AgentStatus{State: "error", Msg: "crashed"}, t0)
			core.Report("t2", idle, t0)
			core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "permission", Msg: "run npm test"}, t0)
			s.Post(ctx, c, "pm", "@you ship it?")
			ck.t = t0.Add(10 * time.Minute)
		}, "blocked:qa post:1 idle:engineer error:pm"},
		{"idle under 5 minutes is fine", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			core.Report("t2", idle, t0)
			ck.t = t0.Add(4 * time.Minute)
		}, ""},
		{"exactly 5 minutes is not over", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			core.Report("t2", idle, t0)
			ck.t = t0.Add(5 * time.Minute)
		}, ""},
		{"done for long counts as idle", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			core.Report("t2", hc.AgentStatus{State: "done"}, t0)
			ck.t = t0.Add(6 * time.Minute)
		}, "idle:engineer"},
		{"idle with an old claim is stalled", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			sweepCourier(t, s, core, c)
			core.Report("t2", idle, t0)
			s.AddTask(ctx, c.ID, "pm", "cart", "engineer")
			ck.t = t0.Add(time.Hour)
		}, "stalled:engineer"},
		{"idle with undelivered posts is fine", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			core.Report("t2", idle, t0)
			s.Post(ctx, c, "pm", "@engineer the cart")
			ck.t = t0.Add(time.Hour)
		}, ""},
		{"a finished task frees the player", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			core.Report("t2", idle, t0)
			s.AddTask(ctx, c.ID, "pm", "cart", "engineer")
			s.FinishTask(ctx, c.ID, 1, "engineer", "")
			ck.t = t0.Add(time.Hour)
		}, "idle:engineer"},
		{"gone terminal", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			core.Kill(ctx, "t2")
		}, "error:engineer"},
		{"terminal unknown to the core", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Add(ctx, c.ID, Player{Name: "design", Terminal: "t9"})
		}, "error:design"},
		{"a player without a terminal needs nothing", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Add(ctx, c.ID, Player{Name: "design"})
		}, ""},
		{"answering one sender leaves the others' posts", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Post(ctx, c, "pm", "@you first?")
			s.Post(ctx, c, "qa", "@you second?")
			s.Post(ctx, c, You, "@pm yes")
			s.Post(ctx, c, "pm", "@you third?")
		}, "post:2 post:4"},
		{"a post to several answers each of them", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Post(ctx, c, "pm", "@you first?")
			s.Post(ctx, c, "qa", "@you second?")
			s.Post(ctx, c, You, "@qa @pm yes")
		}, ""},
		{"a post to all answers everyone", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Post(ctx, c, "pm", "@you first?")
			s.Post(ctx, c, "qa", "@you second?")
			s.Post(ctx, c, You, "@all yes")
		}, ""},
		{"a mention after the start does not answer", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Post(ctx, c, "pm", "@you first?")
			s.Post(ctx, c, You, "@qa ask @pm about it")
		}, "post:1"},
		{"a notice from you answers no one", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Post(ctx, c, "pm", "@you may I merge?")
			s.Notice(ctx, c, You, "", "@engineer @pm task #4 reopened: totals are off")
		}, "post:1"},
		{"posts to all or others are not for you", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Post(ctx, c, "pm", "@all standup")
			s.Post(ctx, c, "pm", "@engineer go")
		}, ""},
		{"posts to you list oldest first", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			s.Post(ctx, c, "qa", "@you a")
			s.Post(ctx, c, "pm", "@engineer @you b")
		}, "post:1 post:2"},
		{"several blocked sort by name", func(s *Store, core *hctest.Core, c *Ensemble, ck *clock) {
			core.Report("t3", hc.AgentStatus{State: "blocked"}, t0)
			core.Report("t2", hc.AgentStatus{State: "blocked"}, t0)
		}, "blocked:engineer blocked:qa"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, core, c, ck := snapshotEnsemble(t)
			tc.setup(s, core, c, ck)
			snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
			if err != nil {
				t.Fatal(err)
			}
			if got := needs(snap); got != tc.want {
				t.Fatalf("needs_you = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSnapshotWithoutEnsemble(t *testing.T) {
	core := hctest.New()
	s := &Store{Core: core, Now: func() time.Time { return t0 }}
	snap, err := s.Snapshot(context.Background(), core, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(snap)
	for _, want := range []string{`"ensemble":null`, `"ensembles":[]`, `"players":[]`, `"needs_you":[]`, `"posts":[]`, `"tasks":[]`, `"leases":[]`, `"me":"you"`, `"last_seq":0`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("snapshot lacks %s: %s", want, b)
		}
	}
	if snap.Token == "" {
		t.Error("no token")
	}
	// A closed ensemble is not shown unless asked for by id.
	c, _ := s.Init(context.Background(), "Old", "", You, nil)
	before := snap.Token
	s.Close(context.Background(), c.ID, You)
	snap, _ = s.Snapshot(context.Background(), core, SnapshotOptions{})
	if snap.Ensemble != nil || snap.Token == before {
		t.Errorf("after close: ensemble %+v, token %s", snap.Ensemble, snap.Token)
	}
	if snap, _ = s.Snapshot(context.Background(), core, SnapshotOptions{Ensemble: c.ID}); snap.Ensemble == nil || snap.Ensemble.ID != c.ID {
		t.Errorf("--ensemble on a closed ensemble: %+v", snap.Ensemble)
	}
}

func TestSnapshotPicksAndLimits(t *testing.T) {
	s, core, c, ck := snapshotEnsemble(t)
	ctx := context.Background()
	ck.t = t0.Add(time.Hour)
	other, _ := s.Init(ctx, "Newer", "", You, nil)
	for i := range 5 {
		s.Post(ctx, c, "pm", fmt.Sprintf("@engineer %d", i))
	}
	snap, _ := s.Snapshot(ctx, core, SnapshotOptions{})
	if snap.Ensemble.ID != other.ID || len(snap.Ensembles) != 2 || snap.Ensembles[0].ID != other.ID {
		t.Fatalf("without a terminal it should show the newest ensemble: %+v %+v", snap.Ensemble, snap.Ensembles)
	}
	snap, _ = s.Snapshot(ctx, core, SnapshotOptions{Terminal: "t2", Posts: 2})
	if snap.Ensemble.ID != c.ID || snap.Me != "engineer" {
		t.Fatalf("t2 is engineer in %s: got %+v, me %s", c.ID, snap.Ensemble, snap.Me)
	}
	if len(snap.Posts) != 2 || snap.Posts[0].Seq != 4 || snap.Posts[1].Seq != 5 || snap.LastSeq != 5 {
		t.Fatalf("posts %+v, last %d", snap.Posts, snap.LastSeq)
	}
	if m := snap.Players[0]; m.Name != "engineer" || m.Undelivered != 5 {
		t.Fatalf("engineer = %+v", m)
	}
	if snap, _ = s.Snapshot(ctx, core, SnapshotOptions{Terminal: "t2", Player: "qa"}); snap.Me != "qa" {
		t.Fatalf("MAESTRO_PLAYER should win: %s", snap.Me)
	}
}

// TestSnapshotGolden pins the JSON the panel reads. Run `go test ./internal/ensemble -update` after a deliberate change.
func TestSnapshotGolden(t *testing.T) {
	keys := []string{"6e6ceb", "a1b2c3d4"}
	defer func(f func(int) string) { randomHex = f }(randomHex)
	randomHex = func(int) string { k := keys[0]; keys = keys[1:]; return k }
	core := hctest.New()
	ck := &clock{t0}
	s := &Store{Core: core, Now: ck.now}
	ctx := context.Background()
	c, err := s.Init(ctx, "Checkout revamp", "Ship the new cart behind a flag", "pm", &Player{Name: "pm", Agent: "claude", Role: "conductor", Terminal: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Player{
		{Name: "engineer", Agent: "codex", Role: "engineer", Mode: Worktree, Terminal: "t2"},
		{Name: "qa", Agent: "agy", Role: "qa", Mode: Readonly, Terminal: "t3"},
		{Name: "design", Agent: "pi", Role: "design", Terminal: "t4"},
	} {
		if c, err = s.Add(ctx, c.ID, m); err != nil {
			t.Fatal(err)
		}
	}
	ck.t = t0.Add(20 * time.Minute)
	s.AddTask(ctx, c.ID, "pm", "Build the cart reducer", "pm")
	s.AddTask(ctx, c.ID, "pm", "Write the release note", "")
	s.AddTask(ctx, c.ID, "pm", "Review the flag rollout", "")
	ck.t = t0.Add(25 * time.Minute)
	s.AddTask(ctx, c.ID, "pm", "Test the cart", "qa")
	s.FinishTask(ctx, c.ID, 3, "pm", "rollout looks safe")
	s.Lease(ctx, c.ID, "engineer", "src/ui/**", 35*time.Minute)
	ck.t = t0.Add(41 * time.Minute)
	s.Post(ctx, c, "pm", "@engineer the cart is yours")
	s.Post(ctx, c, "pm", "@you which flag name?")
	s.Post(ctx, c, You, "@pm cart_v2")
	ck.t = t0.Add(44 * time.Minute)
	s.Post(ctx, c, "pm", "@you ship the cart behind a flag?")
	s.Post(ctx, c, "pm", "@qa Test plan for the cart\n"+strings.Repeat("Check every step. ", 50))

	progress := 40
	core.Report("t1", hc.AgentStatus{State: "working", Msg: "planning tasks", Progress: &progress}, t0.Add(40*time.Minute))
	core.Report("t2", hc.AgentStatus{State: "working"}, t0.Add(41*time.Minute))
	core.Kill(ctx, "t2")
	core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "permission", Msg: "run npm test"}, t0.Add(43*time.Minute))
	core.Report("t4", hc.AgentStatus{State: "idle"}, t0.Add(30*time.Minute))
	ck.t = t0.Add(45 * time.Minute)

	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Terminal: "t0"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *updateGolden {
		if err := os.MkdirAll("../../testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("snapshot differs from %s (run with -update if the change is deliberate):\n%s", golden, got)
	}
	if n := needs(snap); n != "blocked:qa post:4 idle:design error:engineer" {
		t.Fatalf("needs_you = %s", n)
	}
}

func TestSnapshotNeedsSince(t *testing.T) {
	s, core, c, ck := snapshotEnsemble(t)
	ctx := context.Background()
	s.Add(ctx, c.ID, Player{Name: "design", Terminal: "t4"})
	core.AddTerminal("t4", nil)
	core.Report("t1", hc.AgentStatus{State: "error", Msg: "crashed"}, t0.Add(time.Minute))
	core.Report("t2", hc.AgentStatus{State: "idle"}, t0.Add(2*time.Minute))
	core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "permission"}, t0.Add(3*time.Minute))
	core.Kill(ctx, "t4")
	ck.t = t0.Add(4 * time.Minute)
	s.Post(ctx, c, "pm", "@you ship it?")
	ck.t = t0.Add(10 * time.Minute)
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	ms := func(d time.Duration) string { return fmt.Sprint(t0.Add(d).UnixMilli()) }
	want := []string{
		`"type":"blocked","player":"qa"` + `.*"since_ms":` + ms(3*time.Minute),
		`"type":"post","seq":1` + `.*"since_ms":` + ms(4*time.Minute),
		`"type":"idle","player":"engineer"` + `.*"since_ms":` + ms(2*time.Minute),
		`"type":"error","player":"design"` + `.*"since_ms":0`, // an ended terminal does not say when it ended
		`"type":"error","player":"pm"` + `.*"since_ms":` + ms(time.Minute),
	}
	if len(snap.NeedsYou) != len(want) {
		t.Fatalf("needs_you = %s", needs(snap))
	}
	for i, n := range snap.NeedsYou {
		b, _ := json.Marshal(n)
		if !regexp.MustCompile(want[i]).Match(b) {
			t.Errorf("need %d = %s, want %s", i, b, want[i])
		}
	}
}

// segmentReads counts the log segments read through it.
type segmentReads struct {
	*hctest.Core
	n int
}

func (c *segmentReads) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	if strings.Contains(name, "-log-") {
		c.n++
	}
	return c.Core.DocGet(ctx, name)
}

func TestUndeliveredReadsOnlyPastTheLowestCursor(t *testing.T) {
	core := &segmentReads{Core: hctest.New()}
	s := &Store{Core: core}
	ctx := context.Background()
	c, err := s.Init(ctx, "T", "", You, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b"} {
		if c, err = s.Add(ctx, c.ID, Player{Name: n, Agent: "pi", Mode: Shared}); err != nil {
			t.Fatal(err)
		}
	}
	last := SegmentMaxPosts*2 + 5
	for i := range last {
		if _, err := s.Post(ctx, c, You, fmt.Sprintf("@a @b n%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if c, err = s.Load(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
		if cur.At == nil {
			cur.At = map[string]int{}
		}
		cur.At["a"], cur.At["b"] = last-3, last-1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	core.n = 0
	got, err := s.Undelivered(ctx, c)
	if err != nil || got["a"] != 3 || got["b"] != 1 {
		t.Fatalf("Undelivered = %v, %v", got, err)
	}
	if core.n > 2 {
		t.Errorf("Undelivered read %d log segments for posts in the last one", core.n)
	}
}

func TestSnapshotLeaseStartsAtEachRenewal(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	for range 2 {
		if _, err := s.Lease(t.Context(), c.ID, "pm", "src/**", time.Hour); err != nil {
			t.Fatal(err)
		}
		snap, err := s.Snapshot(t.Context(), core, SnapshotOptions{Ensemble: c.ID})
		if err != nil || len(snap.Leases) != 1 {
			t.Fatalf("snapshot = %+v, %v", snap, err)
		}
		raw, _ := json.Marshal(snap.Leases[0])
		var l struct{ Since, Expires time.Time }
		if err := json.Unmarshal(raw, &l); err != nil || !l.Since.Equal(clock.t) || !l.Expires.Equal(clock.t.Add(time.Hour)) {
			t.Fatalf("lease at %s = %s", clock.t, raw)
		}
		clock.t = clock.t.Add(15 * time.Minute)
	}
}

func TestSnapshotDistinguishesNoticesFromPlayerCues(t *testing.T) {
	s, core, c, _ := snapshotEnsemble(t)
	ctx := t.Context()
	if _, err := s.Notice(ctx, c, You, "", "@qa task #1 assigned"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Post(ctx, c, You, "@qa task #1 assigned"); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(snap.Posts)
	var posts []Post
	if json.Unmarshal(raw, &posts) != nil || len(posts) != 2 || !posts[0].Notice || posts[1].Notice {
		t.Fatalf("notice flags = %s", raw)
	}
}

func TestSnapshotLeaseWithoutStoredStart(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	ctx := t.Context()
	key := ensembleDoc(c.ID)
	doc, err := core.DocGet(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(doc.Value, &stored); err != nil {
		t.Fatal(err)
	}
	expires := clock.t.Add(50 * time.Minute).Format(time.RFC3339)
	stored["leases"] = json.RawMessage(fmt.Sprintf(`[{"glob":"src/**","player":"pm","expires":%q}]`, expires))
	if _, err := core.DocSet(ctx, key, stored, doc.Version); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil || len(snap.Leases) != 1 {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	raw, err := json.Marshal(snap.Leases[0])
	if err != nil || !bytes.Contains(raw, []byte(`"since":"0001-01-01T00:00:00Z"`)) || !bytes.Contains(raw, []byte(expires)) {
		t.Fatalf("legacy lease = %s, %v", raw, err)
	}
}

func TestStalledTaskActivity(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	ctx := t.Context()
	if _, err := s.AddTask(ctx, c.ID, "pm", "Cart", "engineer"); err != nil {
		t.Fatal(err)
	}
	s.AddTask(ctx, c.ID, "pm", "Open", "")
	check := func(at, quiet time.Duration, stalled bool) {
		t.Helper()
		clock.t = t0.Add(at)
		snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID, Posts: 1})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(snap)
		var data struct {
			Tasks []map[string]json.RawMessage
			Needs []struct {
				Type, Player string
				Task         int
				Since        int64 `json:"since_ms"`
			} `json:"needs_you"`
		}
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		if string(data.Tasks[0]["quiet_ms"]) != fmt.Sprint(t0.Add(quiet).UnixMilli()) || string(data.Tasks[1]["quiet_ms"]) != "null" {
			t.Fatalf("quiet times: %s", raw)
		}
		found := false
		for _, n := range data.Needs {
			if n.Type == "stalled" {
				found = true
				if n.Task != 1 || n.Player != "engineer" || n.Since != t0.Add(quiet+30*time.Minute).UnixMilli() {
					t.Fatalf("%+v", n)
				}
			}
		}
		if found != stalled {
			t.Fatalf("at %s: %+v", at, data.Needs)
		}
	}
	sweepCourier(t, s, core, c)
	check(30*time.Minute-time.Millisecond, 0, false)
	check(30*time.Minute, 0, true)
	progress := 40
	core.Report("t2", hc.AgentStatus{State: "working", Progress: &progress}, clock.t)
	sweepCourier(t, s, core, c)
	check(59*time.Minute, 30*time.Minute, false)
	if _, err := s.Post(ctx, c, "engineer", "@pm progress"); err != nil {
		t.Fatal(err)
	}
	s.Post(ctx, c, You, "@all checking")
	check(60*time.Minute, 59*time.Minute, false)
	check(89*time.Minute, 59*time.Minute, true)
	for _, status := range []string{"done", "idle", "blocked", "error"} {
		core.Report("t2", hc.AgentStatus{State: status}, t0.Add(90*time.Minute))
		check(120*time.Minute, 90*time.Minute, status == "done" || status == "idle")
	}
}

func TestSnoozeExpiryAndPruning(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	ctx := t.Context()
	s.Post(ctx, c, "pm", "@you decide")
	if err := s.Snooze(ctx, core, c.ID, "post:1", time.Hour); err != nil {
		t.Fatal(err)
	}
	clock.t = t0.Add(time.Hour)
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil || len(snap.NeedsYou) != 1 || len(snap.Snoozed) != 0 {
		t.Fatalf("%+v %v", snap, err)
	}
	if _, err := s.AddTask(ctx, c.ID, "pm", "Next", ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(core.Doc(ensembleDoc(c.ID)), "post:1") {
		t.Fatal("expired snooze survived the next write")
	}
}

func TestCourierActivity(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	ctx := t.Context()
	if _, err := s.AddTask(ctx, c.ID, "pm", "cart", "engineer"); err != nil {
		t.Fatal(err)
	}

	sweepCourier(t, s, core, c)
	progress := 30
	for i, st := range []hc.AgentStatus{{State: "working", Msg: "testing"}, {State: "working", Msg: "testing", Progress: &progress}} {
		clock.t = t0.Add(time.Duration(i+1) * 40 * time.Minute)
		core.Report("t2", st, clock.t)
		term, _ := core.Get(ctx, "t2")
		if term.StatusMS != t0.UnixMilli() {
			t.Error("status_ms moved without a state change")
		}
		sweepCourier(t, s, core, c)
		want := clock.t.UnixMilli()
		clock.t = clock.t.Add(time.Minute)
		sweepCourier(t, s, core, c)
		before := core.Doc(cursorDoc(c.ID))
		snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
		if err != nil {
			t.Fatal(err)
		}
		if *snap.Tasks[0].QuietMS != want || needs(snap) != "" || before != core.Doc(cursorDoc(c.ID)) {
			t.Errorf("change %d: quiet=%d needs=%s", i, *snap.Tasks[0].QuietMS, needs(snap))
		}
	}
}

func TestAnswerOneAsk(t *testing.T) {
	s, core, c, _ := snapshotEnsemble(t)
	ctx := t.Context()
	for _, text := range []string{"@you first", "@you second"} {
		if _, err := s.Ask(ctx, c, "pm", "", text, Options{Choices: []string{"a", "b"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Answer(ctx, c, "", 1, 2, ""); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil || needs(snap) != "post:2" {
		t.Fatal(snap, err)
	}
}

type exitTerms struct {
	hc.Terminals
	finished int64
}

func (e exitTerms) Get(ctx context.Context, id string) (hc.Terminal, error) {
	if id != "t2" {
		return e.Terminals.Get(ctx, id)
	}
	var term hc.Terminal
	err := json.Unmarshal([]byte(fmt.Sprintf(`{"state":"finished","finished_ms":%d}`, e.finished)), &term)
	return term, err
}
func TestExitSnooze(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	ctx := t.Context()
	terms := exitTerms{core, 0}
	if s.Snooze(ctx, terms, c.ID, "error:engineer", time.Hour) == nil {
		t.Error("unknown exit snoozed")
	}
	terms.finished = t0.UnixMilli()
	if err := s.Snooze(ctx, terms, c.ID, "error:engineer", time.Hour); err != nil {
		t.Fatal(err)
	}
	terms.finished++
	snap, err := s.Snapshot(ctx, terms, SnapshotOptions{Ensemble: c.ID})
	if err != nil || needs(snap) != "error:engineer" || snap.NeedsYou[0].SinceMS != terms.finished {
		t.Error(snap, err)
	}
	if _, err := s.Reserve(ctx, c.ID, Player{Name: "ui", Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	clock.t = t0.Add(StartTimeout + time.Second)
	snap, err = s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil || needs(snap) != "error:ui" || snap.NeedsYou[0].SinceMS != t0.UnixMilli() {
		t.Error(snap, err)
	}
}

func TestStalledExcludesUnavailableOwners(t *testing.T) {
	for _, reason := range []string{"gone", "removed", "lease"} {
		t.Run(reason, func(t *testing.T) {
			s, core, c, clock := snapshotEnsemble(t)
			ctx := t.Context()
			if _, err := s.AddTask(ctx, c.ID, "pm", "cart", "engineer"); err != nil {
				t.Fatal(err)
			}
			want := "error:engineer"
			var err error
			sweepCourier(t, s, core, c)
			switch reason {
			case "gone":
				err = core.Kill(ctx, "t2")
			case "removed":
				_, err = s.change(ctx, c.ID, func(c *Ensemble) error { delete(c.Players, "engineer"); return nil })
				want = ""
			case "lease":
				if _, err = s.Lease(ctx, c.ID, "pm", "src/**", time.Hour); err != nil {
					t.Fatal(err)
				}
				_, err = s.RefusalNotice(ctx, c, "engineer", "", Refusal{Text: "@pm blocked", Globs: []string{"src/**"}})
			}
			if err != nil {
				t.Fatal(err)
			}
			clock.t = t0.Add(31 * time.Minute)
			snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
			if err != nil || needs(snap) != want {
				t.Fatal(snap, err)
			}
		})
	}
}

func sweepCourier(t *testing.T, s *Store, core *hctest.Core, c *Ensemble) {
	core.AddTerminal("t90", map[string]string{LabelEnsemble: c.ID, LabelKind: "courier"})
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	count := 0
	if err := s.Courier(ctx, core, c.ID, "t90", time.Hour, func(d Delivery) {
		if d.Err != nil {
			t.Fatal(d.Err)
		}
		count++
		if count == len(c.Players) {
			cancel()
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestUntrackedMessageDoesNotStall(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	ctx := t.Context()
	if _, err := s.AddTask(ctx, c.ID, "pm", "cart", "engineer"); err != nil {
		t.Fatal(err)
	}
	clock.t = t0.Add(time.Hour)
	core.Report("t2", hc.AgentStatus{State: "working", Msg: "testing"}, clock.t)
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	if needs(snap) != "" || *snap.Tasks[0].QuietMS != t0.UnixMilli() {
		t.Errorf("needs=%s quiet=%v", needs(snap), snap.Tasks[0].QuietMS)
	}
	raw, _ := json.Marshal(snap.Ensemble)
	if !bytes.Contains(raw, []byte(`"activity_tracking":false`)) {
		t.Error(string(raw))
	}
	sweepCourier(t, s, core, c)
	snap, err = s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(snap.Ensemble)
	if !bytes.Contains(raw, []byte(`"activity_tracking":true`)) {
		t.Error(string(raw))
	}
}

func TestActivityDoesNotWakePanelTwice(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	ctx := t.Context()
	sweepCourier(t, s, core, c)
	token := func() string {
		v, err := s.Token(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := token()
	clock.t = t0.Add(time.Minute)
	core.Report("t2", hc.AgentStatus{State: "working", Msg: "testing"}, clock.t)
	changed := token()
	if changed == before {
		t.Fatal("live update missed")
	}
	sweepCourier(t, s, core, c)
	if token() != changed {
		t.Error("courier caused a second wake")
	}
}

func TestRemoveClearsActivity(t *testing.T) {
	s, core, c, _ := snapshotEnsemble(t)
	ctx := t.Context()
	sweepCourier(t, s, core, c)
	if _, err := s.Remove(ctx, c.ID, "engineer"); err != nil {
		t.Fatal(err)
	}
	cur, _, err := get[activityState](ctx, core, activityDoc(c.ID))
	if err != nil || cur.Activity["engineer"].Terminal != "" || cur.Activity["pm"].Terminal != "t1" {
		t.Fatal(cur.Activity, err)
	}
}

func TestTrackingSurvivesLegacyDeliveryOnlyWhileCourierIsLive(t *testing.T) {
	s, core, c, clock := snapshotEnsemble(t)
	ctx := t.Context()
	if _, err := s.AddTask(ctx, c.ID, "pm", "cart", "engineer"); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{LabelEnsemble: c.ID, LabelKind: "courier"}
	core.AddTerminal("t91", labels)
	sweepCourier(t, s, core, c)
	clock.t = t0.Add(40 * time.Minute)
	core.Report("t2", hc.AgentStatus{State: "working", Msg: "checking"}, clock.t)
	sweepCourier(t, s, core, c)
	check := func(tracking bool) {
		t.Helper()
		snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
		if err != nil {
			t.Fatal(err)
		}
		if snap.Ensemble.ActivityTracking != tracking || needs(snap) != "" || *snap.Tasks[0].QuietMS != t0.Add(40*time.Minute).UnixMilli() {
			t.Errorf("tracking=%v needs=%q quiet=%d", snap.Ensemble.ActivityTracking, needs(snap), *snap.Tasks[0].QuietMS)
		}
	}
	clock.t = t0.Add(41 * time.Minute)
	if _, err := update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error { *cur = cursorState{At: cur.At}; return nil }); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := core.Kill(ctx, "t90"); err != nil {
		t.Fatal(err)
	}
	clock.t = t0.Add(80 * time.Minute)
	core.Report("t2", hc.AgentStatus{State: "working", Msg: "still working"}, clock.t)
	check(false)
}
