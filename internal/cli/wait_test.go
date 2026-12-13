package cli

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
)

// syncBuffer is a bytes.Buffer that a running command and the test can share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type bg struct {
	out, errs syncBuffer
	code      chan int
	stop      context.CancelFunc
}

// start runs baton in the background; h.env must not change until it ends.
func (h *harness) start(args ...string) *bg {
	ctx, cancel := context.WithCancel(context.Background())
	b := &bg{code: make(chan int, 1), stop: cancel}
	go func() { b.code <- Run(ctx, h.with(&b.out, &b.errs), args) }()
	return b
}

func (h *harness) listening(n int) {
	h.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); h.core.Subscribers() < n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("only %d of %d subscribers", h.core.Subscribers(), n)
		}
	}
}

func TestWaitPrintsNewPostsToMe(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.ok("cue", "@engineer before the wait")
	h.env["HC_TERMINAL_ID"] = "t2"
	w := h.start("wait", "--me", "--timeout", "5s")
	h.listening(1)
	st := &crew.Store{Core: h.core}
	c, _ := st.Load(context.Background(), id)
	st.Post(context.Background(), c, "engineer", "@pm my own post does not wake me")
	st.Post(context.Background(), c, "pm", "@engineer next task")
	if code := <-w.code; code != 0 {
		t.Fatalf("exit %d: %s", code, w.errs.String())
	}
	if got := w.out.String(); !strings.HasSuffix(got, "[maestro #3 from pm] @engineer next task\n") || strings.Count(got, "\n") != 1 {
		t.Fatalf("wait printed %q", got)
	}
	if out := h.ok("wait", "--since", "0", "--me"); strings.Count(out, "\n") != 2 {
		t.Fatalf("--since 0 printed %q", out)
	}
}

func TestWaitTimesOutWithExit3(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.ok("cue", "@engineer old")
	if out, errs, code := h.run("wait", "--timeout", "20ms"); code != 3 || out != "" || !strings.Contains(errs, "timed out") {
		t.Errorf("exit %d, %q, %q", code, out, errs)
	}
}

func TestWaitChangedFlags(t *testing.T) {
	h := newHarness(t)
	h.crew()
	// An empty token, as from a failed snapshot, gets the current token at once.
	if out := h.ok("wait", "--changed", ""); len(strings.TrimSpace(out)) != 16 {
		t.Fatalf("empty token: %q", out)
	}
	for _, extra := range []string{"--me", "--since=3"} {
		if _, errs, code := h.run("wait", "--changed", "x", extra); code != 1 || !strings.Contains(errs, "does not take") {
			t.Errorf("%s: exit %d %q", extra, code, errs)
		}
	}
}

func TestWaitChangedWithNoCrewWakesOnInit(t *testing.T) {
	h := newHarness(t)
	tok := strings.TrimSpace(h.ok("wait", "--changed", "stale"))
	if _, _, code := h.run("wait", "--changed", tok, "--timeout", "20ms"); code != 3 {
		t.Fatalf("no crew, same token: exit %d", code)
	}
	w := h.start("wait", "--changed", tok)
	h.listening(1)
	(&crew.Store{Core: h.core}).Init(context.Background(), "First", "", "", nil)
	if code := <-w.code; code != 0 {
		t.Fatalf("exit %d: %s", code, w.errs.String())
	}
	if got := strings.TrimSpace(w.out.String()); got == tok || len(got) != 16 {
		t.Fatalf("new token %q", got)
	}
}

func TestWaitChangedPicksTheNewestOfSeveralCrews(t *testing.T) {
	h := newHarness(t)
	h.crew()
	st := &crew.Store{Core: h.core, Now: func() time.Time { return time.Date(2026, 12, 13, 11, 0, 0, 0, time.UTC) }}
	c, _ := st.Init(context.Background(), "Newer", "", "", nil)
	delete(h.env, "HC_TERMINAL_ID")
	want, _ := st.CrewToken(c.ID)(context.Background())
	if out := h.ok("wait", "--changed", "stale"); out != want+"\n" {
		t.Fatalf("token %q, want the newest crew's %q", out, want)
	}
}

func TestHubPolls(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.env["MAESTRO_HUB"] = "vps"
	// This fake has no machine vps, so the courier cannot start there; init says how to start it there.
	if _, errs, code := h.run("init", "--title", "Remote"); code != 0 || !strings.Contains(errs, "could not start the courier on vps") || len(h.core.Runs) != 0 {
		t.Fatalf("init under a hub: exit %d, %q, runs %d", code, errs, len(h.core.Runs))
	}
	defer func(d time.Duration) { hubPoll = d }(hubPoll)
	hubPoll = 10 * time.Millisecond
	h.core.Mute(true) // the hub's events never reach this machine
	h.env["HC_TERMINAL_ID"] = "t2"
	w := h.start("wait", "--crew", id, "--timeout", "5s")
	h.listening(1)
	st := &crew.Store{Core: h.core}
	c, _ := st.Load(context.Background(), id)
	st.Post(context.Background(), c, "pm", "@engineer polled")
	if code := <-w.code; code != 0 || !strings.Contains(w.out.String(), "polled") {
		t.Fatalf("exit %d: %q %q", code, w.out.String(), w.errs.String())
	}
}

func TestWaitChangedPrintsTheNewToken(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	st := &crew.Store{Core: h.core}
	c, _ := st.Load(context.Background(), id)
	tok, _ := st.Token(context.Background(), c)
	if out := h.ok("wait", "--changed", "old"); out != tok+"\n" {
		t.Fatalf("stale token: %q, want %q", out, tok)
	}
	if _, _, code := h.run("wait", "--changed", tok, "--timeout", "20ms"); code != 3 {
		t.Fatalf("unchanged token: exit %d", code)
	}
	w := h.start("wait", "--changed", tok)
	h.listening(1)
	h.core.SetStatus("t2", "working")
	if code := <-w.code; code != 0 {
		t.Fatalf("exit %d: %s", code, w.errs.String())
	}
	if got := strings.TrimSpace(w.out.String()); got == tok || len(got) != 16 {
		t.Fatalf("new token %q", got)
	}
}

func TestInitStartsACourier(t *testing.T) {
	h := newHarness(t)
	h.env["HC_TERMINAL_ID"] = "t1"
	h.core.AddTerminal("t1", nil)
	out := h.ok("init", "--title", "Checkout", "--lead-self", "--name", "pm", "--agent", "claude")
	id := strings.Fields(out)[1]
	if len(h.core.Runs) != 1 {
		t.Fatalf("runs = %+v", h.core.Runs)
	}
	run := h.core.Runs[0]
	spec := run.Spec
	if strings.Join(spec.Argv, " ") != "/opt/maestro/bin/baton courier --crew "+id || spec.Name != "maestro-"+id+"-courier" ||
		!spec.OutliveParent || spec.Labels["maestro.crew"] != id || spec.Labels["maestro.kind"] != "courier" {
		t.Fatalf("courier spec = %+v", spec)
	}
	if doc := h.core.Doc("maestro-" + id); strings.Contains(doc, run.Address) {
		t.Fatalf("the crew doc records the courier: %s", doc)
	}
	if st := h.ok("status"); !strings.Contains(st, "Courier: live in "+run.Address) {
		t.Fatalf("status:\n%s", st)
	}
	h.core.Kill(context.Background(), run.Address)
	st := h.ok("status")
	if !strings.Contains(st, "Courier: not running") || !strings.Contains(st, "--label maestro.kind=courier '/opt/maestro/bin/baton' courier --crew "+id) {
		t.Fatalf("status:\n%s", st)
	}

	h.ok("init", "--title", "Second", "--no-courier")
	if len(h.core.Runs) != 1 {
		t.Fatal("--no-courier started a courier")
	}
}

func TestCourierCommandDeliversAndEndsWithTheCrew(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	h.core.SetStatus("t2", "working")
	h.ok("cue", "@engineer queued while you work")
	if len(h.core.SentTo("t2")) != 0 {
		t.Fatal("delivered to a working member")
	}
	k := h.start("courier", "--crew", id)
	h.listening(1)
	h.core.SetStatus("t2", "idle")
	for deadline := time.Now().Add(5 * time.Second); len(h.core.SentTo("t2")) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not delivered; courier said %q %q", k.out.String(), k.errs.String())
		}
	}
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(k.out.String(), "delivered 1 post(s) to engineer"); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("courier said %q", k.out.String())
		}
	}

	// Closing the crew ends the courier.
	st := &crew.Store{Core: h.core}
	c, _ := st.Load(context.Background(), id)
	c.Closed = true
	d, _ := h.core.DocGet(context.Background(), "maestro-"+id)
	if _, err := h.core.DocSet(context.Background(), "maestro-"+id, c, d.Version); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-k.code:
		if code != 0 || !strings.Contains(k.out.String(), "is closed") {
			t.Fatalf("exit %d: %q %q", code, k.out.String(), k.errs.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("courier kept running after the crew closed")
	}

	// Ctrl-C ends a courier cleanly too.
	c.Closed = false
	d, _ = h.core.DocGet(context.Background(), "maestro-"+id)
	h.core.DocSet(context.Background(), "maestro-"+id, c, d.Version)
	k = h.start("courier", "--crew", id)
	h.listening(1)
	k.stop()
	if code := <-k.code; code != 0 {
		t.Fatalf("interrupted courier: exit %d %q", code, k.errs.String())
	}
}
