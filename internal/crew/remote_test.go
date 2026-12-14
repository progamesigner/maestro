package crew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// remoteCrew is newCrew plus a member "lap" whose terminal is on machine lap, and lap's own core.
func remoteCrew(t *testing.T) (*Store, *hctest.Core, *Crew, *hctest.Core) {
	t.Helper()
	s, hub, c := newCrew(t)
	lap := hub.AddMachine("lap")
	c, err := s.Add(context.Background(), c.ID, Member{Name: "lap", Agent: "claude", Terminal: "lap/t7", Mode: Worktree})
	if err != nil {
		t.Fatal(err)
	}
	hub.Statuses["lap/t7"] = "working"
	return s, hub, c, lap
}

// countSets counts the documents written on a core.
func countSets(core *hctest.Core) func() map[string]int {
	var mu sync.Mutex
	n := map[string]int{}
	core.BeforeSet = func(name string) { mu.Lock(); n[name]++; mu.Unlock() }
	return func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		out := n
		n = map[string]int{}
		return out
	}
}

func TestRemoteMembersAndMachineOf(t *testing.T) {
	s, _, c, _ := remoteCrew(t)
	if got := s.RemoteMembers(c); len(got) != 1 || got[0].Name != "lap" {
		t.Fatalf("remote members = %+v", got)
	}
	if MachineOf("lap/t7") != "lap" || MachineOf("t7") != "" {
		t.Fatal("MachineOf")
	}
}

func TestRemoteMemberDeliveryUsesFullAddress(t *testing.T) {
	s, hub, c, _ := remoteCrew(t)
	ctx := context.Background()
	p, _ := s.Post(ctx, c, "pm", "@lap rebase on main")
	if d := s.Notify(ctx, c, p); d[0].Posts != 0 || d[0].Status != "working" {
		t.Fatalf("delivered to a working member: %+v", d)
	}
	before, _ := s.Token(ctx, c)
	hub.Statuses["lap/t7"] = "idle"
	after, _ := s.Token(ctx, c)
	if before == after {
		t.Fatal("token ignored the remote member's status")
	}
	if d := s.Deliver(ctx, c, "lap"); d.Posts != 1 {
		t.Fatalf("deliver = %+v", d)
	}
	if got := hub.SentTo("lap/t7"); len(got) != 1 || !strings.Contains(got[0], "rebase on main") {
		t.Fatalf("sent = %q", got)
	}
}

func TestMirrorSendsOnlyChanges(t *testing.T) {
	s, _, c, lap := remoteCrew(t)
	ctx := context.Background()
	sets := countSets(lap)
	s.Post(ctx, c, "pm", "@lap short")
	long, _ := s.Post(ctx, c, "pm", "@lap "+strings.Repeat("plan ", 200))
	s.Deliver(ctx, c, "engineer") // creates the cursor document
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	got := sets()
	for _, name := range []string{crewDoc(c.ID), segmentDoc(c.ID, 1), cursorDoc(c.ID), attachmentDoc(c.ID, long.Att), indexDoc} {
		if got[name] != 1 {
			t.Fatalf("first mirror wrote %v, want %s once", got, name)
		}
	}

	if n, err := s.Mirror(ctx, c, "lap"); err != nil || n != 0 {
		t.Fatalf("unchanged mirror wrote %d, %v", n, err)
	}
	if got := sets(); len(got) != 0 {
		t.Fatalf("unchanged mirror wrote %v", got)
	}

	s.Post(ctx, c, "pm", "@lap third")
	s.Mirror(ctx, c, "lap")
	if got := sets(); len(got) != 1 || got[segmentDoc(c.ID, 1)] != 1 {
		t.Fatalf("after one post the mirror wrote %v", got)
	}

	// baton on lap reads the copy as if it were the hub.
	rs := &Store{Core: lap}
	rc, err := rs.Resolve(ctx, "", "t7")
	if err != nil || rc.ID != c.ID || rc.Members["lap"] == nil {
		t.Fatalf("resolve on lap = %+v, %v", rc, err)
	}
	if posts, _ := rs.Posts(ctx, rc, 0); len(posts) != 3 {
		t.Fatalf("posts on lap = %+v", posts)
	}
	if _, body, err := rs.Read(ctx, rc, long.Seq); err != nil || !strings.HasPrefix(body, "@lap plan") {
		t.Fatalf("long post on lap = %q, %v", body, err)
	}
}

func TestMirrorSkipsFullSegments(t *testing.T) {
	s, _, c, lap := remoteCrew(t)
	ctx := context.Background()
	for i := range SegmentMaxPosts + 1 {
		if _, err := s.Post(ctx, c, "pm", fmt.Sprintf("@lap #%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	c, _ = s.Load(ctx, c.ID)
	sets := countSets(lap)
	s.Mirror(ctx, c, "lap")
	if got := sets(); got[segmentDoc(c.ID, 1)] != 1 || got[segmentDoc(c.ID, 2)] != 1 {
		t.Fatalf("first mirror wrote %v", got)
	}
	s.Post(ctx, c, "pm", "@lap one more")
	s.Mirror(ctx, c, "lap")
	if got := sets(); len(got) != 1 || got[segmentDoc(c.ID, 2)] != 1 {
		t.Fatalf("after a post the mirror wrote %v", got)
	}
}

func TestMirrorRecoversFromALostRecord(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@lap hi")
	s.Mirror(ctx, c, "lap")
	d, _ := hub.DocGet(ctx, mirrorDoc(c.ID))
	hub.DocSet(ctx, mirrorDoc(c.ID), map[string]any{}, d.Version)
	s.Post(ctx, c, "pm", "@lap again")
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	if posts, _ := (&Store{Core: lap}).Posts(ctx, c, 0); len(posts) != 2 {
		t.Fatalf("posts on lap = %+v", posts)
	}
}

func TestMirrorNeedsAReachableMachine(t *testing.T) {
	s, _, c, _ := remoteCrew(t)
	if _, err := s.Mirror(context.Background(), c, "nowhere"); err == nil {
		t.Fatal("mirrored to a machine that was never added")
	}
}

// fakeRemoteWait answers the hub's `baton outbox wait` exec by waiting on lap's core, as baton there would.
func fakeRemoteWait(t *testing.T, hub, lap *hctest.Core, wait time.Duration) *int {
	calls := 0
	hub.ExecFunc = func(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		calls++
		if spec.On != "lap" || !slices.Equal(spec.Argv[:3], []string{"baton", "outbox", "wait"}) {
			t.Errorf("exec %+v", spec)
		}
		flag := func(name string) string { return spec.Argv[slices.Index(spec.Argv, name)+1] }
		after, _ := strconv.Atoi(flag("--after"))
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		ops, err := (&Store{Core: lap}).OutboxWait(ctx, flag("--crew"), flag("--member"), after)
		if errors.Is(err, context.DeadlineExceeded) {
			return hc.ExecResult{Code: 3}, nil
		}
		if err != nil {
			return hc.ExecResult{Code: 1, Stderr: []byte(err.Error())}, nil
		}
		b, _ := json.Marshal(ops)
		return hc.ExecResult{Stdout: b}, nil
	}
	return &calls
}

func TestDrainAppliesEachOpOnceAcrossACrash(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	s.Mirror(ctx, c, "lap")
	rs := &Store{Core: lap, Now: s.Now}
	for _, q := range []struct {
		op   string
		args any
	}{
		{OpCue, CueArgs{"@engineer one"}},
		{OpLease, LeaseArgs{Glob: "src/**", TTL: "30m"}},
		{OpCue, CueArgs{"@pm two"}},
	} {
		if _, err := rs.Queue(ctx, c.ID, "lap", q.op, q.args); err != nil {
			t.Fatal(err)
		}
	}
	fakeRemoteWait(t, hub, lap, 50*time.Millisecond)

	// The hub posts #1 and then dies before recording it.
	hub.FailSet = func(name string) error {
		if name == appliedDoc(c.ID) {
			return errors.New("crash")
		}
		return nil
	}
	if _, err := s.Drain(ctx, c, "lap", "lap"); err == nil {
		t.Fatal("drain survived the crash")
	}
	hub.FailSet = nil
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 3 {
		t.Fatalf("drain after the crash = %d, %v", n, err)
	}
	posts, _ := s.Posts(ctx, c, 0)
	var texts []string
	for _, p := range posts {
		if p.From != "lap" {
			t.Fatalf("post %+v is not from lap", p)
		}
		texts = append(texts, p.Text)
	}
	if strings.Join(texts, "|") != "@engineer one|@pm two" {
		t.Fatalf("posts = %q", texts)
	}
	c, _ = s.Load(ctx, c.ID)
	if l := c.Live(t0); len(l) != 1 || l[0].Member != "lap" || l[0].Glob != "src/**" {
		t.Fatalf("leases = %+v", l)
	}
	if got := hub.SentTo("t2"); len(got) != 1 || !strings.Contains(got[0], "one") {
		t.Fatalf("engineer got %q", got)
	}
	// Acknowledged on lap, and the copy there shows the result.
	if o := lap.Doc(outboxDoc(c.ID, "lap")); o != `{"ops":[],"next":4}` {
		t.Fatalf("outbox = %s", o)
	}
	if posts, _ := (&Store{Core: lap}).Posts(ctx, c, 0); len(posts) != 2 {
		t.Fatalf("mirror on lap has %+v", posts)
	}

	// Nothing queued: the wait times out and nothing is applied.
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 0 {
		t.Fatalf("idle drain = %d, %v", n, err)
	}
	// A later op continues the numbering.
	rs.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm three"})
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if posts, _ := s.Posts(ctx, c, 0); len(posts) != 3 || posts[2].Text != "@pm three" || posts[2].Op != "lap#4" {
		t.Fatalf("posts = %+v", posts)
	}
}

func TestDrainRecordsAndReportsFailedOps(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	if _, err := s.Lease(ctx, c.ID, "engineer", "src/**", time.Hour); err != nil {
		t.Fatal(err)
	}
	rs := &Store{Core: lap}
	rs.Queue(ctx, c.ID, "lap", OpLease, LeaseArgs{Glob: "src/**", TTL: "1h"})
	rs.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm after the failure"})
	hub.Statuses["lap/t7"] = "idle"
	fakeRemoteWait(t, hub, lap, 50*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 2 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if got := hub.Doc(appliedDoc(c.ID)); !strings.Contains(got, `"op":"lease"`) || !strings.Contains(got, "engineer holds src/**") {
		t.Fatalf("applied = %s", got)
	}
	if got := hub.SentTo("lap/t7"); len(got) != 1 || !strings.Contains(got[0], "could not apply your queued #1") {
		t.Fatalf("lap was told %q", got)
	}
	if posts, _ := s.Posts(ctx, c, 0); len(posts) != 1 {
		t.Fatalf("the op after the failure was not applied: %+v", posts)
	}
}

func TestDrainPassIsIdempotent(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	c, _ = s.Pass(ctx, c.ID, "pm", "lap")
	(&Store{Core: lap}).Queue(ctx, c.ID, "lap", OpPass, PassArgs{To: "pm"})
	fakeRemoteWait(t, hub, lap, 50*time.Millisecond)
	hub.FailSet = func(name string) error {
		if name == appliedDoc(c.ID) {
			return errors.New("crash")
		}
		return nil
	}
	s.Drain(ctx, c, "lap", "lap")
	hub.FailSet = nil
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	c, _ = s.Load(ctx, c.ID)
	posts, _ := s.Posts(ctx, c, 0)
	if c.Lead != "pm" || len(posts) != 1 || !strings.Contains(posts[0].Text, "You lead this crew now") {
		t.Fatalf("lead %s, posts %+v", c.Lead, posts)
	}
	if strings.Contains(hub.Doc(appliedDoc(c.ID)), "failed") {
		t.Fatalf("the retry failed: %s", hub.Doc(appliedDoc(c.ID)))
	}
}

func TestOutboxWaitWakesOnQueueAndTimesOut(t *testing.T) {
	core := hctest.New()
	s := &Store{Core: core}
	ctx := context.Background()
	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if _, err := s.OutboxWait(short, "abc123", "lap", 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("empty wait = %v", err)
	}
	s.Queue(ctx, "abc123", "lap", OpCue, CueArgs{"@pm a"})
	done := make(chan []Op)
	go func() {
		ops, err := s.OutboxWait(ctx, "abc123", "lap", 1)
		if err != nil {
			t.Error(err)
		}
		done <- ops
	}()
	time.Sleep(10 * time.Millisecond)
	s.Queue(ctx, "abc123", "lap", OpCue, CueArgs{"@pm b"})
	select {
	case ops := <-done:
		if len(ops) != 1 || ops[0].N != 2 {
			t.Fatalf("ops = %+v", ops)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the wait did not wake on a queued op")
	}
}

// drainLoop drains a member's outbox through s until ctx ends, as the CLI's courier does.
func drainLoop(s *Store) func(ctx context.Context, c *Crew, m Member) {
	return func(ctx context.Context, c *Crew, m Member) {
		for ctx.Err() == nil {
			if _, err := s.Drain(ctx, c, MachineOf(m.Terminal), m.Name); err != nil {
				sleep(ctx, 10*time.Millisecond)
			}
		}
	}
}

func TestDrainAndMirrorLoopsRunUntilCancelled(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	done := make(chan struct{})
	go func() { drainLoop(s)(ctx, c, *c.Members["lap"]); close(done) }()
	go s.MirrorLoop(ctx, c, "lap")
	(&Store{Core: lap}).Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm from afar"})
	deadline := time.Now().Add(2 * time.Second)
	for {
		if posts, _ := s.Posts(ctx, c, 0); len(posts) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the loop never applied the op")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// A post made on the hub reaches lap's copy without a drain.
	s.Post(ctx, c, "pm", "@lap thanks")
	for {
		if posts, _ := (&Store{Core: lap}).Posts(ctx, c, 0); len(posts) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the hub's post never reached lap")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

// getHook is a hub that runs a function before a document read.
type getHook struct {
	*hctest.Core
	before func(name string)
}

func (g getHook) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	if g.before != nil {
		g.before(name)
	}
	return g.Core.DocGet(ctx, name)
}

func TestMirrorDoesNotSealASegmentReadBeforeItFilled(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	for i := range SegmentMaxPosts - 1 {
		s.Post(ctx, c, "pm", fmt.Sprintf("@lap #%d", i+1))
	}
	once := sync.Once{}
	hooked := &Store{Core: getHook{hub, func(name string) {
		if name == segmentDoc(c.ID, 2) {
			// Mirror has read segment 1; it fills and segment 2 starts before Mirror probes for it.
			once.Do(func() {
				s.Post(ctx, c, "pm", "@lap last of segment 1")
				s.Post(ctx, c, "pm", "@lap first of segment 2")
			})
		}
	}}, Now: s.Now}
	if _, err := hooked.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Load(ctx, c.ID)
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	posts, _ := (&Store{Core: lap}).Posts(ctx, c, 0)
	if len(posts) != SegmentMaxPosts+1 || posts[SegmentMaxPosts-1].Text != "@lap last of segment 1" {
		t.Fatalf("lap has %d posts", len(posts))
	}
}

func TestMirrorForgetsAttachmentsOfSealedSegments(t *testing.T) {
	s, hub, c, _ := remoteCrew(t)
	ctx := context.Background()
	long, _ := s.Post(ctx, c, "pm", "@lap "+strings.Repeat("plan ", 200))
	s.Mirror(ctx, c, "lap")
	if !strings.Contains(hub.Doc(mirrorDoc(c.ID)), long.Att) {
		t.Fatal("the record does not list the copied body")
	}
	for i := range SegmentMaxPosts {
		s.Post(ctx, c, "pm", fmt.Sprintf("@lap #%d", i))
	}
	c, _ = s.Load(ctx, c.ID)
	s.Mirror(ctx, c, "lap")
	if rec := hub.Doc(mirrorDoc(c.ID)); strings.Contains(rec, long.Att) || !strings.Contains(rec, `"sealed":1`) {
		t.Fatalf("record = %s", rec)
	}
}

func TestDrainRetriesAnOpTheHubFailedToApply(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	(&Store{Core: lap}).Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm hello"})
	fakeRemoteWait(t, hub, lap, 50*time.Millisecond)
	failed := false
	hub.FailSet = func(name string) error {
		if name == segmentDoc(c.ID, 1) && !failed {
			failed = true
			return errors.New("hc connect ended")
		}
		return nil
	}
	if n, err := s.Drain(ctx, c, "lap", "lap"); err == nil || n != 0 {
		t.Fatalf("drain = %d, %v; want the failure", n, err)
	}
	if hub.Doc(appliedDoc(c.ID)) != "" || !strings.Contains(lap.Doc(outboxDoc(c.ID, "lap")), "hello") {
		t.Fatalf("a failed op was recorded (%s) or acknowledged", hub.Doc(appliedDoc(c.ID)))
	}
	if got := hub.SentTo("lap/t7"); len(got) != 0 {
		t.Fatalf("lap was told %q", got)
	}
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("retry = %d, %v", n, err)
	}
	if posts, _ := s.Posts(ctx, c, 0); len(posts) != 1 || posts[0].Text != "@pm hello" {
		t.Fatalf("posts = %+v", posts)
	}
}

func TestIdleDrainRefreshesTheMirror(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	fakeRemoteWait(t, hub, lap, 10*time.Millisecond)
	s.Post(ctx, c, "pm", "@lap news")
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 0 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if posts, _ := (&Store{Core: lap}).Posts(ctx, c, 0); len(posts) != 1 {
		t.Fatalf("lap has %+v", posts)
	}
}

func TestMirrorLoopSurvivesALostStreamAndAFailedCopy(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub.ExecFunc = func(ctx context.Context, _ hc.ExecSpec) (hc.ExecResult, error) {
		<-ctx.Done() // no drains: only the mirror loop copies
		return hc.ExecResult{}, ctx.Err()
	}
	done := make(chan struct{})
	go func() { s.MirrorLoop(ctx, c, "lap"); close(done) }()
	onLap := func(want int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			if posts, _ := (&Store{Core: lap}).Posts(ctx, c, 0); len(posts) == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("lap never got %d posts", want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	s.Post(ctx, c, "pm", "@lap one")
	onLap(1)

	hub.EndSubscriptions()
	time.Sleep(20 * time.Millisecond)
	s.Post(ctx, c, "pm", "@lap two")
	onLap(2)

	var mu sync.Mutex
	fails := 1
	lap.FailSet = func(name string) error {
		mu.Lock()
		defer mu.Unlock()
		if name == segmentDoc(c.ID, 1) && fails > 0 {
			fails--
			return errors.New("network blip")
		}
		return nil
	}
	s.Post(ctx, c, "pm", "@lap three")
	onLap(3)
	cancel()
	<-done
}

func TestTailReadsOnlyTheNewestSegments(t *testing.T) {
	s, hub, c, _ := remoteCrew(t)
	ctx := context.Background()
	for i := range 2*SegmentMaxPosts + 5 {
		s.Post(ctx, c, "pm", fmt.Sprintf("@lap #%d", i+1))
	}
	c, _ = s.Load(ctx, c.ID)
	var read []string
	hooked := &Store{Core: getHook{hub, func(name string) { read = append(read, name) }}}
	posts, err := hooked.tail(ctx, c, 2*SegmentMaxPosts-1)
	if err != nil || len(posts) != 6 || posts[0].Seq != 2*SegmentMaxPosts || posts[5].Seq != 2*SegmentMaxPosts+5 {
		t.Fatalf("tail = %d posts, %v", len(posts), err)
	}
	if slices.Contains(read, segmentDoc(c.ID, 1)) {
		t.Fatalf("tail read %v", read)
	}
}

func TestDrainRecordsTheLogEndForAnyOp(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	for i := range SegmentMaxPosts + 3 {
		s.Post(ctx, c, "pm", fmt.Sprintf("@engineer #%d", i+1))
	}
	(&Store{Core: lap}).Queue(ctx, c.ID, "lap", OpLease, LeaseArgs{Glob: "api/**", TTL: "1h"})
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if got := hub.Doc(appliedDoc(c.ID)); !strings.Contains(got, fmt.Sprintf(`"seq":%d`, SegmentMaxPosts+3)) {
		t.Fatalf("applied = %s", got)
	}
}

func TestMirrorLoopResubscribesQuicklyEveryTime(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hub.ExecFunc = func(ctx context.Context, _ hc.ExecSpec) (hc.ExecResult, error) {
		<-ctx.Done()
		return hc.ExecResult{}, ctx.Err()
	}
	done := make(chan struct{})
	go func() { s.MirrorLoop(ctx, c, "lap"); close(done) }()
	for i := range 6 {
		hub.EndSubscriptions()
		s.Post(ctx, c, "pm", fmt.Sprintf("@lap #%d", i+1))
		deadline := time.Now().Add(time.Second) // without a reset the fifth wait alone is 3.2 s
		for {
			if posts, _ := (&Store{Core: lap}).Posts(ctx, c, 0); len(posts) == i+1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("stream end %d: lap never got the post", i+1)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	cancel()
	<-done
}

func TestDrainRefusesALeaseFromAReadonlyMember(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	c, err := s.Add(ctx, c.ID, Member{Name: "rlap", Agent: "claude", Terminal: "lap/t8", Mode: Readonly})
	if err != nil {
		t.Fatal(err)
	}
	hub.Statuses["lap/t8"] = "idle"
	rs := &Store{Core: lap}
	rs.Queue(ctx, c.ID, "rlap", OpLease, LeaseArgs{Glob: "docs/**", TTL: "1h"})
	rs.Queue(ctx, c.ID, "rlap", OpCue, CueArgs{"@pm reviewed"})
	fakeRemoteWait(t, hub, lap, 50*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "rlap"); err != nil || n != 2 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if got := hub.Doc(appliedDoc(c.ID)); !strings.Contains(got, `"op":"lease"`) || !strings.Contains(got, "rlap works in readonly mode") {
		t.Fatalf("applied = %s", got)
	}
	if c, _ = s.Load(ctx, c.ID); len(c.Live(t0)) != 0 {
		t.Fatalf("leases = %+v", c.Leases)
	}
	if posts, _ := s.Posts(ctx, c, 0); len(posts) != 1 || posts[0].Text != "@pm reviewed" {
		t.Fatalf("posts = %+v", posts)
	}
	if o := lap.Doc(outboxDoc(c.ID, "rlap")); o != `{"ops":[],"next":3}` {
		t.Fatalf("outbox = %s", o)
	}
}

// Remote readers use only the cursors: a claim taken or let go, three writes a delivery, copies nothing.
func TestMirrorCopiesCursorsNotClaims(t *testing.T) {
	s, core, c, lap := remoteCrew(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@lap one")
	s.Deliver(ctx, c, "engineer")
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	sets := countSets(lap)
	set := func(fn func(cur *cursorState)) {
		t.Helper()
		if _, err := update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error { fn(cur); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	set(func(cur *cursorState) { cur.setClaim("lap", claim{Holder: "x", Until: s.now().Add(time.Minute)}) })
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	if got := sets(); got[cursorDoc(c.ID)] != 0 {
		t.Fatalf("a claim alone was copied: %v", got)
	}
	set(func(cur *cursorState) { cur.At["lap"] = 1 })
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	if got := sets(); got[cursorDoc(c.ID)] != 1 {
		t.Fatalf("a moved cursor was not copied: %v", got)
	}
	var copy cursorState
	if err := json.Unmarshal([]byte(lap.Doc(cursorDoc(c.ID))), &copy); err != nil || copy.At["lap"] != 1 || len(copy.Claims) != 0 {
		t.Fatalf("the copy is %+v, %v", copy, err)
	}
}
