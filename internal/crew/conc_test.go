package crew

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// An op's post that filled the previous segment is found there, not posted again in the next one.
func TestAppendPostFindsAnOpInTheFinalSegment(t *testing.T) {
	s, _, c := newCrew(t)
	ctx := context.Background()
	for i := range SegmentMaxPosts - 1 {
		if _, err := s.Post(ctx, c, "pm", fmt.Sprintf("@qa %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.post(ctx, c, "engineer", "@pm op seven", "engineer#7")
	if err != nil || first.Seq != SegmentMaxPosts {
		t.Fatalf("first = %+v, %v", first, err)
	}
	s.Post(ctx, c, "pm", "@qa opens segment 2")
	c, _ = s.Load(ctx, c.ID)
	if c.Segments != 2 {
		t.Fatalf("segments = %d", c.Segments)
	}
	again, err := s.post(ctx, c, "engineer", "@pm op seven", "engineer#7")
	if err != nil || again.Seq != first.Seq {
		t.Fatalf("op engineer#7 was posted again as #%d (%v); the first is #%d", again.Seq, err, first.Seq)
	}
}

// A drainer whose ops a racing drainer has applied meanwhile skips them, even when the crew has moved on:
// here the lead goes lap → engineer → lap, and replaying "pass to engineer" would pass it again.
func TestDrainSkipsOpsAnotherDrainerApplied(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	if _, err := s.Pass(ctx, c.ID, "pm", "lap"); err != nil {
		t.Fatal(err)
	}
	remote := &Store{Core: lap}
	remote.Queue(ctx, c.ID, "lap", OpPass, PassArgs{To: "engineer"})
	calls := 0
	hub.ExecFunc = func(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		calls++
		wctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		ops, err := remote.OutboxWait(wctx, c.ID, "lap", 0)
		if err != nil {
			return hc.ExecResult{Code: 3}, nil
		}
		b, _ := json.Marshal(ops)
		if calls == 1 {
			// The other drainer applies the op and the lead comes back before this one goes on.
			if _, err := s.Drain(ctx, c, "lap", "lap"); err != nil {
				t.Errorf("racing drain: %v", err)
			}
			if _, err := s.Pass(ctx, c.ID, "engineer", "lap"); err != nil {
				t.Errorf("pass back: %v", err)
			}
		}
		return hc.ExecResult{Stdout: b}, nil
	}
	if _, err := s.Drain(ctx, c, "lap", "lap"); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Load(ctx, c.ID)
	posts, _ := s.Posts(ctx, c, 0)
	notices := 0
	for _, p := range posts {
		if strings.Contains(p.Text, "You lead this crew now") && p.From == "lap" {
			notices++
		}
	}
	if c.Lead != "lap" || notices != 1 {
		t.Fatalf("lead %s, %d pass notices from lap; the op was applied twice", c.Lead, notices)
	}
}

// staleCrew serves one crew read from before a change, as a mirror in another process may have made it.
type staleCrew struct {
	hc.Core
	name string
	old  hc.Doc
	used bool
}

func (s *staleCrew) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	if name == s.name && !s.used {
		s.used = true
		return s.old, nil
	}
	return s.Core.DocGet(ctx, name)
}

func (s *staleCrew) On(machine string) hc.Core { return s.Core.(hc.Machines).On(machine) }

// Two couriers mirror at once: B copies the new crew, A (which read the crew before the change) copies
// right after it, then B records its copy. The machine must not keep A's older crew while the record names B's.
func TestMirrorFromTwoProcessesKeepsTheNewestCopy(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, c.ID, Member{Name: "mid", Terminal: "t8"}); err != nil {
		t.Fatal(err)
	}
	old, _ := hub.DocGet(ctx, crewDoc(c.ID)) // newer than lap's copy, older than what B copies
	if _, err := s.Add(ctx, c.ID, Member{Name: "late", Terminal: "t9"}); err != nil {
		t.Fatal(err)
	}
	a := &Store{Core: &staleCrew{Core: hub, name: crewDoc(c.ID), old: old}, Now: s.Now}
	b := &Store{Core: hub, Now: s.Now}
	done := false
	hub.BeforeSet = func(name string) {
		if name == mirrorDoc(c.ID) && !done {
			done = true // B has copied and is about to record; A copies now
			a.Mirror(ctx, c, "lap")
		}
	}
	if _, err := b.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	hub.BeforeSet = nil
	if _, err := b.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	got, err := (&Store{Core: lap}).Load(ctx, c.ID)
	if err != nil || got.Members["late"] == nil {
		t.Fatalf("lap kept the older crew: members %v, %v", got.MemberNames(), err)
	}
}

// A copy that something else rewrote on the machine is mirrored again over its new version.
func TestMirrorReplacesACopyChangedOnTheMachine(t *testing.T) {
	s, _, c, lap := remoteCrew(t)
	ctx := context.Background()
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	d, _ := lap.DocGet(ctx, crewDoc(c.ID))
	if _, err := lap.DocSet(ctx, crewDoc(c.ID), json.RawMessage(`{}`), d.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(ctx, c.ID, Member{Name: "late", Terminal: "t9"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	if got, err := (&Store{Core: lap}).Load(ctx, c.ID); err != nil || got.Members["late"] == nil {
		t.Fatalf("lap has %v, %v", got, err)
	}
}

// A task op replayed after a crash between applying it and recording it changes nothing twice.
func TestTaskOpsReplayOnce(t *testing.T) {
	s, _, c, _ := remoteCrew(t)
	ctx := context.Background()
	if _, err := s.AddTask(ctx, c.ID, "pm", "write the API", "lap"); err != nil {
		t.Fatal(err)
	}
	ops := []Op{
		{N: 1, Op: OpTask, Args: json.RawMessage(`{"sub":"add","title":"review it","to":"pm"}`)},
		{N: 2, Op: OpTask, Args: json.RawMessage(`{"sub":"done","n":1,"note":"shipped"}`)},
	}
	for range 2 {
		for _, op := range ops {
			cur, _ := s.Load(ctx, c.ID)
			if _, err := s.apply(ctx, cur, "lap", op, 0); err != nil {
				t.Fatalf("op %d: %v", op.N, err)
			}
		}
	}
	c, _ = s.Load(ctx, c.ID)
	posts, _ := s.Posts(ctx, c, 0)
	if len(c.Tasks) != 2 || len(posts) != 2 {
		t.Fatalf("%d tasks, %d posts: %+v", len(c.Tasks), len(posts), posts)
	}
}

// An op number names one op: a second op under it in the outbox output is not applied.
func TestDrainAppliesOnlyTheFirstOpOfANumber(t *testing.T) {
	s, hub, c, _ := remoteCrew(t)
	ctx := context.Background()
	out := `[{"n":1,"op":"cue","args":{"text":"@engineer a"}},{"n":1,"op":"lease","args":{"glob":"src/**","ttl":"1h"}},` +
		`{"n":2,"op":"cue","args":{"text":"@engineer b"}},{"n":2,"op":"cue","args":{"text":"@engineer c"}}]`
	hub.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
		return hc.ExecResult{Stdout: []byte(out)}, nil
	}
	if _, err := s.Drain(ctx, c, "lap", "lap"); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Load(ctx, c.ID)
	posts, _ := s.Posts(ctx, c, 0)
	if len(posts) != 2 || posts[0].Text != "@engineer a" || posts[1].Text != "@engineer b" || len(c.Live(s.now())) != 0 {
		t.Fatalf("posts %+v, leases %+v", posts, c.Live(s.now()))
	}
}

// Replaying ops after a lost record finds each op's post from where the record stood when the drain began,
// not from the log's end after the op before it, which is past a later op's post.
func TestDrainReplayFindsPostsFromWhereItBegan(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	for range SegmentMaxPosts - 1 {
		s.Post(ctx, c, "pm", "@qa fill")
	}
	remote := &Store{Core: lap}
	remote.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm one"}) // #200, the last of segment 1
	remote.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm two"}) // #201, the first of segment 2
	queued, _ := lap.DocGet(ctx, outboxDoc(c.ID, "lap"))
	fakeRemoteWait(t, hub, lap, 10*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 2 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	for range 2 * SegmentMaxPosts { // the crew goes on: #201 is now more than a segment back
		s.Post(ctx, c, "pm", "@qa meanwhile")
	}
	c, _ = s.Load(ctx, c.ID)
	posts, _ := s.Posts(ctx, c, 0)
	// The hub lost its record of applying them, and lap still has both queued.
	hub.DocSet(ctx, appliedDoc(c.ID), json.RawMessage(`{}`), mustVersion(t, hub, appliedDoc(c.ID)))
	now, _ := lap.DocGet(ctx, outboxDoc(c.ID, "lap"))
	lap.DocSet(ctx, outboxDoc(c.ID, "lap"), queued.Value, now.Version)
	if _, err := s.Drain(ctx, c, "lap", "lap"); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Load(ctx, c.ID)
	if again, _ := s.Posts(ctx, c, 0); len(again) != len(posts) {
		t.Fatalf("the replay posted %d more: %+v", len(again)-len(posts), again[len(posts):])
	}
}

func mustVersion(t *testing.T, core hc.Core, name string) uint64 {
	t.Helper()
	d, err := core.DocGet(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return d.Version
}

// Mirrors through one Store run one at a time: a second waits until the first has recorded its copy.
func TestMirrorThroughOneStoreWaitsForTheLast(t *testing.T) {
	_, hub, c, _ := remoteCrew(t)
	ctx := context.Background()
	var mu sync.Mutex
	reads := 0
	second := make(chan error, 1)
	var s *Store
	s = &Store{Core: getHook{hub, func(name string) {
		if name != mirrorDoc(c.ID) {
			return
		}
		mu.Lock()
		reads++
		first := reads == 1
		mu.Unlock()
		if first {
			go func() { _, err := s.Mirror(ctx, c, "lap"); second <- err }()
			time.Sleep(20 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if reads != 1 {
				t.Error("a second Mirror read the record while the first was planning")
			}
		}
	}}}
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
}

// A remote lead finishing someone else's task replays quietly; a first drop of an open task is refused.
func TestTaskOpReplaysAreToldApartFromFirstTries(t *testing.T) {
	s, _, c, _ := remoteCrew(t)
	ctx := context.Background()
	if _, err := s.Pass(ctx, c.ID, "pm", "lap"); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"engineer's", "nobody's"} {
		if _, err := s.AddTask(ctx, c.ID, "pm", title, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ClaimTask(ctx, c.ID, 1, "engineer"); err != nil {
		t.Fatal(err)
	}
	done := Op{N: 1, Op: OpTask, Args: json.RawMessage(`{"sub":"done","n":1,"note":"merged"}`)}
	for i := range 2 {
		cur, _ := s.Load(ctx, c.ID)
		if _, err := s.apply(ctx, cur, "lap", done, 0); err != nil {
			t.Fatalf("done, try %d: %v", i+1, err)
		}
	}
	drop := Op{N: 2, Op: OpTask, Args: json.RawMessage(`{"sub":"drop","n":2}`)}
	cur, _ := s.Load(ctx, c.ID)
	if _, err := s.apply(ctx, cur, "lap", drop, 0); err == nil || !strings.Contains(err.Error(), "is open, not claimed") {
		t.Fatalf("drop of an open task: %v", err)
	}
	// A drop that went through replays without an error, though the task is open again.
	if _, err := s.ClaimTask(ctx, c.ID, 2, "lap"); err != nil {
		t.Fatal(err)
	}
	drop.N = 3
	for i := range 2 {
		cur, _ := s.Load(ctx, c.ID)
		if _, err := s.apply(ctx, cur, "lap", drop, 0); err != nil {
			t.Fatalf("drop, try %d: %v", i+1, err)
		}
	}
}
