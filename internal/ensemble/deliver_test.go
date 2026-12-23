package ensemble

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// TestConcurrentDeliveriesKeepOrder is the race the courier and a writer ran on a real core: one deliverer
// is still typing #1 when another finds #2. The second must not type #2 ahead of #1.
func TestConcurrentDeliveriesKeepOrder(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	inFlight, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	core.BeforeSend = func(_, text string) {
		if strings.Contains(text, "#1") {
			once.Do(func() { close(inFlight); <-resume })
		}
	}
	var a Delivery
	done := make(chan struct{})
	go func() { a = s.Deliver(ctx, c, "engineer"); close(done) }()
	<-inFlight
	s.Post(ctx, c, "pm", "@engineer two")
	b := s.Deliver(ctx, c, "engineer")
	if !b.Busy || b.Posts != 0 || b.Err != nil {
		t.Errorf("second deliverer = %+v, want busy and nothing sent", b)
	}
	close(resume)
	<-done
	if a.Posts != 2 || a.Err != nil {
		t.Errorf("first deliverer = %+v, want both posts", a)
	}
	sent := core.SentTo("t2")
	if len(sent) != 2 || !strings.Contains(sent[0], "#1") || !strings.Contains(sent[1], "#2") {
		t.Fatalf("sent = %q, want #1 then #2", sent)
	}
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 0 || d.Busy || d.Cursor != 2 {
		t.Fatalf("after both = %+v, want nothing left and the claim gone", d)
	}
}

// TestNoPostStrandedWhenHolderLetsGo covers the gap between the holder's last read of the log and the write
// that drops its claim: a post that another deliverer finds busy in that gap must still go in.
func TestNoPostStrandedWhenHolderLetsGo(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	var armed, fired bool
	var b Delivery
	core.BeforeSend = func(string, string) { armed = true }
	core.BeforeGet = func(name string) {
		// After its send the holder reads segment 1, finds nothing new, and looks for segment 2: post now,
		// into segment 1, which it has already read.
		if name != segmentDoc(c.ID, 2) || !armed || fired {
			return
		}
		fired = true
		s.Post(ctx, c, "pm", "@engineer two")
		b = s.Deliver(ctx, c, "engineer")
	}
	a := s.Deliver(ctx, c, "engineer")
	if !fired || !b.Busy {
		t.Fatalf("the race did not happen: fired %v, second deliverer %+v", fired, b)
	}
	sent := core.SentTo("t2")
	if a.Posts != 2 || len(sent) != 2 || !strings.Contains(sent[1], "#2") {
		t.Fatalf("holder = %+v, sent = %q; #2 was stranded", a, sent)
	}
}

func TestExpiredClaimIsTakenOver(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	stale := cursorState{At: map[string]int{}, Claims: map[string]claim{"engineer": {Holder: "crashed", Until: t0.Add(-time.Second)}}}
	if _, err := core.DocSet(ctx, cursorDoc(c.ID), stale, 0); err != nil {
		t.Fatal(err)
	}
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 1 || d.Busy {
		t.Fatalf("delivery = %+v, want the expired claim taken over", d)
	}
	var cur cursorState
	json.Unmarshal([]byte(core.Doc(cursorDoc(c.ID))), &cur)
	if cur.At["engineer"] != 1 || len(cur.Claims) != 0 {
		t.Fatalf("cursors = %+v, want engineer at 1 and no claim", cur)
	}
}

func TestLiveClaimIsLeftAlone(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	held := cursorState{At: map[string]int{}, Claims: map[string]claim{"engineer": {Holder: "other", Until: t0.Add(time.Second)}}}
	core.DocSet(ctx, cursorDoc(c.ID), held, 0)
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 0 || !d.Busy {
		t.Fatalf("delivery = %+v, want busy", d)
	}
	var cur cursorState
	json.Unmarshal([]byte(core.Doc(cursorDoc(c.ID))), &cur)
	if cl := cur.Claims["engineer"]; cl.Holder != "other" || !cl.More {
		t.Fatalf("claim = %+v, want other's, asked to look again", cl)
	}
}

func TestSavedCursor(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	s.Post(ctx, c, "pm", "@engineer two")
	core.DocSet(ctx, cursorDoc(c.ID), cursorState{At: map[string]int{"engineer": 1}}, 0)
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 1 {
		t.Fatalf("delivery = %+v", d)
	}
	if sent := core.SentTo("t2"); len(sent) != 1 || !strings.Contains(sent[0], "#2") {
		t.Fatalf("sent = %q, want only #2", sent)
	}
}

func TestSavedCursorWithPlayersNamedLikeFields(t *testing.T) {
	for _, doc := range []string{`{"claims": 3, "engineer": 1}`, `{"at": 2, "claims": 3, "engineer": 1}`, `{"at": 2}`} {
		var cur cursorState
		if err := json.Unmarshal([]byte(`{"at":`+doc+`}`), &cur); err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		var want map[string]int
		json.Unmarshal([]byte(doc), &want)
		if len(cur.Claims) != 0 || len(cur.At) != len(want) || cur.At["claims"] != want["claims"] || cur.At["at"] != want["at"] {
			t.Errorf("%s read as %+v", doc, cur)
		}
	}
	var cur cursorState
	if err := json.Unmarshal([]byte(`{"at": {"claims": 3}, "claims": {}}`), &cur); err != nil || cur.At["claims"] != 3 {
		t.Errorf("the new document with a player named claims read as %+v, %v", cur, err)
	}
	cur = cursorState{}
	if err := json.Unmarshal([]byte(`{"at": null}`), &cur); err != nil || len(cur.At) != 0 {
		t.Errorf("a new document with no cursors read as %+v, %v", cur, err)
	}
}

// unclaimed reports whether no deliverer holds any player, so none is still looking for newer posts.
func unclaimed(core *hctest.Core, id string) bool {
	var cur cursorState
	json.Unmarshal([]byte(core.Doc(cursorDoc(id))), &cur)
	return len(cur.Claims) == 0
}

// TestPostAtRolloverIsDelivered: #200 fills segment 1 and #201 opens segment 2 between a reader's reads of
// the two segments. The reader must still find #200.
func TestPostAtRolloverIsDelivered(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	for range SegmentMaxPosts - 1 {
		s.Post(ctx, c, "pm", "@qa filler")
	}
	if d := s.Deliver(ctx, c, "engineer"); d.Cursor != SegmentMaxPosts-1 {
		t.Fatalf("engineer's cursor = %+v, want %d", d, SegmentMaxPosts-1)
	}
	fired := false
	core.BeforeGet = func(name string) {
		if name == segmentDoc(c.ID, 2) && !fired {
			fired = true
			s.Post(ctx, c, "pm", "@engineer two hundred")
			s.Post(ctx, c, "pm", "@engineer two hundred one")
		}
	}
	s.Deliver(ctx, c, "engineer")
	core.BeforeGet = nil
	s.Deliver(ctx, c, "engineer")
	sent := strings.Join(core.SentTo("t2"), "\n")
	if !fired || strings.Count(sent, "#200 ") != 1 || strings.Count(sent, "#201 ") != 1 {
		t.Fatalf("fired %v; sent to engineer:\n%s", fired, sent)
	}
}

// TestFailedSendRacingAnotherDeliveryLosesNothing: one deliverer's send fails while another delivers newer
// posts. Every post must still go in, once.
func TestFailedSendRacingAnotherDeliveryLosesNothing(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	fired := false
	core.BeforeSend = func(_, text string) {
		if fired || !strings.Contains(text, "#1 ") {
			return
		}
		fired = true
		s.Post(ctx, c, "pm", "@engineer two")
		s.Deliver(ctx, c, "engineer")
		core.Statuses["t2"] = "working" // the first send now fails
	}
	s.Deliver(ctx, c, "engineer")
	core.Statuses["t2"] = "idle"
	s.Deliver(ctx, c, "engineer")
	sent := strings.Join(core.SentTo("t2"), "\n")
	if strings.Count(sent, "#1 ") != 1 || strings.Count(sent, "#2 ") != 1 {
		t.Fatalf("sent to engineer:\n%s", sent)
	}
}

// dying is a core whose hc connect ends when ctx is cancelled, as with Ctrl-C on baton.
type dying struct {
	*hctest.Core
	ctx    context.Context
	onSend func()
}

var errEnded = errors.New("hc connect ended")

func (d dying) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	if d.ctx.Err() != nil {
		return hc.Doc{}, errEnded
	}
	return d.Core.DocGet(ctx, name)
}

func (d dying) DocSet(ctx context.Context, name string, v any, version uint64) (uint64, error) {
	if d.ctx.Err() != nil {
		return 0, errEnded
	}
	return d.Core.DocSet(ctx, name, v, version)
}

func (d dying) Send(ctx context.Context, terminal, text, ifStatus string) error {
	d.onSend()
	if d.ctx.Err() != nil {
		return errEnded
	}
	return d.Core.Send(ctx, terminal, text, ifStatus)
}

// TestDeliveryCancelledBeforeSendIsRetried: baton is stopped after it has claimed a player but before the
// text goes in, and cannot write anything after. Another deliverer must deliver the post later.
func TestDeliveryCancelledBeforeSendIsRetried(t *testing.T) {
	_, core, c := newEnsemble(t)
	ctx, cancel := context.WithCancel(context.Background())
	s := &Store{Core: dying{Core: core, ctx: ctx, onSend: cancel}, Now: func() time.Time { return t0 }}
	s.Post(ctx, c, "pm", "@engineer one")
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 0 || d.Err == nil {
		t.Fatalf("cancelled delivery = %+v", d)
	}
	later := &Store{Core: core, Now: func() time.Time { return t0.Add(claimFor + time.Second) }}
	if d := later.Deliver(context.Background(), c, "engineer"); d.Posts != 1 {
		t.Fatalf("later delivery = %+v, sent %q; the post was dropped", d, core.SentTo("t2"))
	}
}

// TestDonePlayerWhoStartsWorkingGetsNothing: the core cannot check done for us, so Deliver looks again
// right before it types.
func TestDonePlayerWhoStartsWorkingGetsNothing(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@qa check this")
	core.Statuses["t3"] = "done"
	reads := 0
	core.BeforeGet = func(name string) {
		if strings.HasPrefix(name, segmentDoc(c.ID, 1)) {
			reads++
			if reads == 1 {
				core.Statuses["t3"] = "working" // a person typed into qa while baton read the log
			}
		}
	}
	if d := s.Deliver(ctx, c, "qa"); d.Posts != 0 || len(core.SentTo("t3")) != 0 {
		t.Fatalf("delivery = %+v; typed into a player that had started working", d)
	}
	core.BeforeGet = nil
	core.Statuses["t3"] = "done"
	if d := s.Deliver(ctx, c, "qa"); d.Posts != 1 {
		t.Fatalf("later delivery = %+v", d)
	}
}

// TestBackgroundWorkDoesNotHoldPosts: Claude Code reports working after its turn as long as a shell or monitor
// it started runs on, which can be hours. Its prompt is free, so posts go in.
func TestBackgroundWorkDoesNotHoldPosts(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	for _, tc := range []struct {
		app, state, msg string
		want            int
	}{
		{"claude-code", "working", "1 monitor still running", 1},
		{"claude-code", "working", "2 shells, 1 monitor still running", 1},
		{"claude-code", "working", "Running the tests", 0},
		{"claude-code", "working", "", 0},
		{"claude-code", "blocked", "1 shell still running", 0},
		{"another-agent", "working", "1 shell still running", 0},
	} {
		s.Post(ctx, c, "pm", "@qa check this")
		before := len(core.SentTo("t3"))
		core.Report("t3", hc.AgentStatus{App: tc.app, State: tc.state, Msg: tc.msg}, t0)
		d := s.Deliver(ctx, c, "qa")
		if got := len(core.SentTo("t3")) - before; got != tc.want || d.Err != nil {
			t.Errorf("%s %s %q: typed %d times, want %d (%+v)", tc.app, tc.state, tc.msg, got, tc.want, d)
		}
		core.SetStatus("t3", "idle")
		if d := s.Deliver(ctx, c, "qa"); d.Posts != 1-tc.want {
			t.Errorf("%s %s %q: %d posts were left, want %d", tc.app, tc.state, tc.msg, d.Posts, 1-tc.want)
		}
	}
}

// TestBackgroundPlayerWhoStartsATurnWaits: the core sees working before and after, so Deliver looks again.
func TestBackgroundPlayerWhoStartsATurnWaits(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@qa check this")
	core.Report("t3", hc.AgentStatus{App: "claude-code", State: "working", Msg: "1 shell still running"}, t0)
	core.BeforeGet = func(name string) {
		if strings.HasPrefix(name, segmentDoc(c.ID, 1)) {
			core.Report("t3", hc.AgentStatus{App: "claude-code", State: "working", Msg: "Reading files"}, t0)
		}
	}
	if d := s.Deliver(ctx, c, "qa"); d.Posts != 0 || len(core.SentTo("t3")) != 0 {
		t.Fatalf("delivery = %+v; typed into a player that had started a turn", d)
	}
}

// TestSlowSendKeepsThePlayer: a real send can wait about a minute for a person's draft. Another deliverer that
// arrives meanwhile must still find the player claimed, on the first send and on later, renewed ones.
func TestSlowSendKeepsThePlayer(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	clock := t0
	s.Now = func() time.Time { return clock }
	s.Post(ctx, c, "pm", "@engineer one")
	var others []Delivery
	racing := false
	core.BeforeSend = func(_, text string) {
		if racing || len(others) == 2 {
			return
		}
		racing = true
		defer func() { racing = false }()
		clock = clock.Add(longestSend)
		if strings.Contains(text, "#1 ") {
			s.Post(ctx, c, "pm", "@engineer two")
		}
		others = append(others, s.Deliver(ctx, c, "engineer"))
	}
	a := s.Deliver(ctx, c, "engineer")
	for i, b := range others {
		if !b.Busy || b.Posts != 0 {
			t.Errorf("deliverer during send %d = %+v, want busy and nothing sent", i+1, b)
		}
	}
	sent := core.SentTo("t2")
	if a.Posts != 2 || len(others) != 2 || len(sent) != 2 || !strings.Contains(sent[0], "#1 ") || !strings.Contains(sent[1], "#2 ") {
		t.Fatalf("holder = %+v, sent = %q; want #1 then #2, each once", a, sent)
	}
}

// TestNothingNewWritesNothing: the courier tries every player on every sweep and event. An attempt that finds
// nothing to deliver must not write the cursor document, since every write wakes each panel.
func TestNothingNewWritesNothing(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	s.Deliver(ctx, c, "engineer")
	before, _ := core.DocGet(ctx, cursorDoc(c.ID))
	for range 10 {
		for _, m := range []string{"pm", "engineer", "qa"} {
			if d := s.Deliver(ctx, c, m); d.Posts != 0 || d.Err != nil {
				t.Fatalf("%s: %+v", m, d)
			}
		}
	}
	if after, _ := core.DocGet(ctx, cursorDoc(c.ID)); after.Version != before.Version {
		t.Fatalf("idle attempts moved the cursor document from version %d to %d", before.Version, after.Version)
	}
	if d := s.Deliver(ctx, c, "engineer"); d.Cursor != 1 {
		t.Fatalf("an attempt with nothing new reports cursor %d, want 1", d.Cursor)
	}
}

// TestTakeoverKeepsTheRequestToLookAgain: a writer asked a crashed holder to read the log again. Whoever takes
// the expired claim over inherits that request.
func TestTakeoverKeepsTheRequestToLookAgain(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	stale := cursorState{At: map[string]int{}, Claims: map[string]claim{"engineer": {Holder: "crashed", Until: t0.Add(-time.Second), More: true}}}
	if _, err := core.DocSet(ctx, cursorDoc(c.ID), stale, 0); err != nil {
		t.Fatal(err)
	}
	var during claim
	core.BeforeSend = func(string, string) {
		var cur cursorState
		json.Unmarshal([]byte(core.Doc(cursorDoc(c.ID))), &cur)
		during = cur.Claims["engineer"]
	}
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 1 {
		t.Fatalf("delivery = %+v", d)
	}
	if during.Holder == "crashed" || !during.More {
		t.Fatalf("claim while sending = %+v, want ours with the request to look again", during)
	}
}

// TestCommitAfterCtrlCSurvivesAConflict: baton is stopped while its send is in flight, and a courier writes
// the shared cursor document at the same moment. The send went in, so the cursor must still move past it.
func TestCommitAfterCtrlCSurvivesAConflict(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.Post(ctx, c, "pm", "@engineer one")
	sent, raced := false, false
	core.BeforeSend = func(string, string) { sent = true; cancel() }
	core.BeforeSet = func(name string) {
		if name != cursorDoc(c.ID) || !sent || raced {
			return
		}
		raced = true
		update(context.Background(), core, name, func(cur *cursorState, _ bool) error {
			if cur.At == nil {
				cur.At = map[string]int{}
			}
			cur.At["qa"] = 0
			return nil
		})
	}
	d := s.Deliver(ctx, c, "engineer")
	core.BeforeSet = nil
	if !raced || d.Posts != 1 || d.Cursor != 1 {
		t.Fatalf("raced %v, delivery = %+v; want the cursor moved past the typed post", raced, d)
	}
	if !unclaimed(core, c.ID) {
		t.Fatal("the claim was not released")
	}
}
