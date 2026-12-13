package crew

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hctest"
)

// listening waits until the fake core has n subscribers.
func listening(t *testing.T, core *hctest.Core, n int) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); core.Subscribers() < n; {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d subscribers", core.Subscribers(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

// labeled binds every member's terminal, as baton add does, so status events reach crew subscribers.
func labeled(t *testing.T, core *hctest.Core, c *Crew) {
	t.Helper()
	for _, m := range c.Members {
		core.AddTerminal(m.Terminal, nil)
		if err := Bind(context.Background(), core, c.ID, m); err != nil {
			t.Fatal(err)
		}
	}
}

type waited struct {
	posts []Post
	err   error
}

func waitPosts(s *Store, core *hctest.Core, c *Crew, since int, keep func(Post) bool, d time.Duration) chan waited {
	done := make(chan waited, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		p, err := s.WaitPosts(ctx, core, c, since, keep)
		done <- waited{p, err}
	}()
	return done
}

func TestWaitPostsWakesOnNewPost(t *testing.T) {
	s, core, c := newCrew(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer old news")
	done := waitPosts(s, core, c, -1, func(p Post) bool { return p.Addressed("engineer") }, 5*time.Second)
	listening(t, core, 1)
	s.Post(ctx, c, "engineer", "@pm not for engineer")
	select {
	case w := <-done:
		t.Fatalf("woke for a post to someone else: %+v", w)
	case <-time.After(20 * time.Millisecond):
	}
	s.Post(ctx, c, "pm", "@engineer new work")
	w := <-done
	if w.err != nil || len(w.posts) != 1 || w.posts[0].Seq != 3 {
		t.Fatalf("waited = %+v", w)
	}
}

func TestWaitPostsReturnsAtOnceForOlderPosts(t *testing.T) {
	s, core, c := newCrew(t)
	s.Post(context.Background(), c, "pm", "@qa one")
	s.Post(context.Background(), c, "pm", "@qa two")
	w := <-waitPosts(s, core, c, 0, nil, 5*time.Second)
	if w.err != nil || len(w.posts) != 2 {
		t.Fatalf("waited = %+v", w)
	}
}

func TestWaitPostsTimesOut(t *testing.T) {
	s, core, c := newCrew(t)
	w := <-waitPosts(s, core, c, -1, nil, 30*time.Millisecond)
	if !errors.Is(w.err, context.DeadlineExceeded) || w.posts != nil {
		t.Fatalf("waited = %+v", w)
	}
}

func TestWaitPostsRereadsAfterMissed(t *testing.T) {
	s, core, c := newCrew(t)
	// The check on "subscribed" reads the log, here slowly, and the muted write must come after that read.
	var posting atomic.Bool
	checked := make(chan struct{})
	var once sync.Once
	core.BeforeGet = func(name string) {
		if strings.Contains(name, "-log-") && core.Subscribers() > 0 && !posting.Load() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	core.AfterGet = func(name string) {
		if strings.Contains(name, "-log-") && core.Subscribers() > 0 && !posting.Load() {
			once.Do(func() { close(checked) })
		}
	}
	done := waitPosts(s, core, c, -1, nil, 5*time.Second)
	select {
	case <-checked:
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter never read the log after subscribing")
	}
	core.Mute(true)
	posting.Store(true)
	s.Post(context.Background(), c, "pm", "@qa nobody heard this write")
	posting.Store(false)
	core.Mute(false)
	select {
	case w := <-done:
		t.Fatalf("woke without an event: %+v", w)
	case <-time.After(20 * time.Millisecond):
	}
	core.Miss()
	if w := <-done; w.err != nil || len(w.posts) != 1 {
		t.Fatalf("waited = %+v", w)
	}
}

func TestLastSeqAcrossSegments(t *testing.T) {
	s, _, c := newCrew(t)
	ctx := context.Background()
	if n, err := s.LastSeq(ctx, c); n != 0 || err != nil {
		t.Fatalf("empty log: %d, %v", n, err)
	}
	for i := range SegmentMaxPosts + 3 {
		if _, err := s.Post(ctx, c, "pm", fmt.Sprintf("@qa %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	stale := *c
	stale.Segments = 1 // readers probe past an old hint
	if n, _ := s.LastSeq(ctx, &stale); n != SegmentMaxPosts+3 {
		t.Fatalf("last = %d", n)
	}
}

func TestWaitChanged(t *testing.T) {
	s, core, c := newCrew(t)
	labeled(t, core, c)
	ctx := context.Background()
	tok, _ := s.Token(ctx, c)

	// A stale token returns at once.
	short, cancel := context.WithTimeout(ctx, time.Second)
	got, err := s.WaitChanged(short, core, CrewWatch(c.ID), "stale", s.CrewToken(c.ID))
	cancel()
	if err != nil || got != tok {
		t.Fatalf("stale token: %q, %v", got, err)
	}

	short, cancel = context.WithTimeout(ctx, 30*time.Millisecond)
	_, err = s.WaitChanged(short, core, CrewWatch(c.ID), tok, s.CrewToken(c.ID))
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unchanged: %v", err)
	}

	for name, change := range map[string]func(){
		"status": func() { core.SetStatus("t3", "blocked") },
		"post":   func() { s.Post(ctx, c, "pm", "@qa hi") },
	} {
		tok, _ := s.Token(ctx, c)
		done := make(chan string, 1)
		go func() {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			got, err := s.WaitChanged(ctx, core, CrewWatch(c.ID), tok, s.CrewToken(c.ID))
			if err != nil {
				got = err.Error()
			}
			done <- got
		}()
		listening(t, core, 1)
		change()
		if got := <-done; got == tok || len(got) != 16 {
			t.Errorf("%s: waited = %q", name, got)
		}
	}
}

// TestChattyTerminalEventsWakeNothing: a real agent sends title and turn events all the time. The panel's
// wait must not return for them, and the courier must not deliver for them.
func TestChattyTerminalEventsWakeNothing(t *testing.T) {
	s, core, c := newCrew(t)
	labeled(t, core, c)
	ctx := context.Background()
	k := startCourier(s, core, c.ID, time.Hour)
	defer k.stop()
	listening(t, core, 1)
	s.Post(ctx, c, "pm", "@engineer one")
	// The courier tries every member after the post; wait until it has reported them all and gone quiet.
	settled := -1
	eventually(t, "the courier settles after its delivery", func() bool {
		time.Sleep(20 * time.Millisecond)
		k.mu.Lock()
		defer k.mu.Unlock()
		n, prev := len(k.log), settled
		settled = n
		return n == prev && len(core.SentTo("t2")) == 1
	})
	tok, _ := s.Token(ctx, c)
	done := make(chan string, 1)
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		got, _ := s.WaitChanged(wctx, core, CrewWatch(c.ID), tok, s.CrewToken(c.ID))
		done <- got
	}()
	listening(t, core, 2)
	before := len(core.Sent)
	k.mu.Lock()
	attempts := len(k.log)
	k.mu.Unlock()
	for range 20 {
		core.Emit("t2", "title", map[string]any{"title": "thinking"})
		core.Emit("t2", "turn", map[string]any{"state": nil, "turn": 1})
	}
	select {
	case got := <-done:
		t.Fatalf("the panel woke for title and turn events, token %q", got)
	case <-time.After(30 * time.Millisecond):
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(core.Sent) != before || len(k.log) != attempts {
		t.Fatalf("the courier acted on title and turn events: %d sends, %d attempts after %d", len(core.Sent), len(k.log), attempts)
	}
}

// courier runs Store.Courier and collects what it reports.
type courier struct {
	mu   sync.Mutex
	log  []Delivery
	done chan error
	stop context.CancelFunc
}

func startCourier(s *Store, core *hctest.Core, id string, sweep time.Duration) *courier {
	return startCourierWith(s, core, id, sweep, Loops{})
}

func startCourierWith(s *Store, core *hctest.Core, id string, sweep time.Duration, loops Loops) *courier {
	ctx, cancel := context.WithCancel(context.Background())
	k := &courier{done: make(chan error, 1), stop: cancel}
	go func() {
		k.done <- s.Courier(ctx, core, id, sweep, func(d Delivery) {
			k.mu.Lock()
			k.log = append(k.log, d)
			k.mu.Unlock()
		}, loops)
	}()
	return k
}

// eventually polls cond, because the courier reacts on its own goroutine.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

func TestCourierDeliversWhenAMemberTurnsIdle(t *testing.T) {
	s, core, c := newCrew(t)
	labeled(t, core, c)
	ctx := context.Background()
	k := startCourier(s, core, c.ID, time.Hour)
	defer k.stop()
	listening(t, core, 1)

	s.Post(ctx, c, "pm", "@engineer the cart is yours")
	eventually(t, "engineer gets the post", func() bool { return len(core.SentTo("t2")) == 1 })

	s.Post(ctx, c, "pm", "@qa test it when you can")
	time.Sleep(20 * time.Millisecond)
	if len(core.SentTo("t3")) != 0 {
		t.Fatal("typed into a working member")
	}
	core.SetStatus("t3", "blocked")
	time.Sleep(20 * time.Millisecond)
	if len(core.SentTo("t3")) != 0 {
		t.Fatal("typed into a blocked member")
	}
	core.SetStatus("t3", "done")
	eventually(t, "qa gets the post once done", func() bool { return len(core.SentTo("t3")) == 1 })
	if got := core.SentTo("t3")[0]; got != "[maestro #2 from pm] @qa test it when you can" {
		t.Fatalf("qa got %q", got)
	}
}

func TestCourierSweepsAndCatchesUpAfterMissed(t *testing.T) {
	s, core, c := newCrew(t)
	labeled(t, core, c)
	ctx := context.Background()

	// Posts that went in before the courier started are delivered on its first look.
	s.Post(ctx, c, "pm", "@engineer before the courier")
	k := startCourier(s, core, c.ID, time.Hour)
	defer k.stop()
	eventually(t, "first look", func() bool { return len(core.SentTo("t2")) == 1 && unclaimed(core, c.ID) })

	core.Mute(true)
	s.Post(ctx, c, "pm", "@engineer unheard")
	core.Mute(false)
	time.Sleep(20 * time.Millisecond)
	if len(core.SentTo("t2")) != 1 {
		t.Fatal("delivered without an event")
	}
	core.Miss()
	eventually(t, "after missed", func() bool { return len(core.SentTo("t2")) == 2 })
	k.stop()
	<-k.done

	// With no event at all, the sweep finds it.
	k = startCourier(s, core, c.ID, 20*time.Millisecond)
	defer k.stop()
	listening(t, core, 1)
	core.Mute(true)
	s.Post(ctx, c, "pm", "@engineer swept")
	eventually(t, "sweep", func() bool { return len(core.SentTo("t2")) == 3 })
	core.Mute(false)
}

func TestTwoCouriersNeverDoubleDeliver(t *testing.T) {
	s, core, c := newCrew(t)
	labeled(t, core, c)
	ctx := context.Background()
	var ks []*courier
	for range 2 {
		k := startCourier(s, core, c.ID, 5*time.Millisecond)
		defer k.stop()
		ks = append(ks, k)
	}
	listening(t, core, 2)
	const n = 40
	for i := range n {
		s.Post(ctx, c, "pm", fmt.Sprintf("@engineer @qa item %d", i))
		if i%10 == 0 {
			core.SetStatus("t3", "idle")
			core.SetStatus("t3", "working")
		}
	}
	core.SetStatus("t3", "done")
	for _, term := range []string{"t2", "t3"} {
		eventually(t, term+" has every post", func() bool {
			return strings.Count(strings.Join(core.SentTo(term), "\n"), "[maestro #") >= n
		})
	}
	time.Sleep(30 * time.Millisecond) // let a few more sweeps run
	for _, term := range []string{"t2", "t3"} {
		seen := map[string]int{}
		for _, text := range core.SentTo(term) {
			for _, line := range strings.Split(text, "\n") {
				seen[line]++
			}
		}
		if len(seen) != n {
			t.Errorf("%s got %d distinct posts, want %d", term, len(seen), n)
		}
		for line, times := range seen {
			if times != 1 {
				t.Errorf("%s got %q %d times", term, line, times)
			}
		}
	}
	// A courier reports after its last commit and release, which can trail the send under -race.
	delivered := 0
	eventually(t, "couriers report every delivery", func() bool {
		delivered = 0
		for _, k := range ks {
			k.mu.Lock()
			for _, d := range k.log {
				delivered += d.Posts
			}
			k.mu.Unlock()
		}
		return delivered >= 2*n
	})
	if delivered != 2*n {
		t.Errorf("couriers report %d deliveries, want %d", delivered, 2*n)
	}
}

func TestCourierStopsWhenTheCrewCloses(t *testing.T) {
	s, core, c := newCrew(t)
	k := startCourier(s, core, c.ID, time.Hour)
	listening(t, core, 1)
	if _, err := update(context.Background(), core, crewDoc(c.ID), func(c *Crew, _ bool) error {
		c.Closed = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-k.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("courier kept running after the crew closed")
	}
	if err := startCourier(s, core, c.ID, time.Hour); <-err.done != nil {
		t.Fatal("a courier for a closed crew did not end at once")
	}
}

func TestCourierStopsOnCancel(t *testing.T) {
	s, core, c := newCrew(t)
	k := startCourier(s, core, c.ID, time.Hour)
	listening(t, core, 1)
	k.stop()
	if err := <-k.done; err != nil {
		t.Fatal(err)
	}
}

func TestPollWithoutEvents(t *testing.T) {
	s, core, c := newCrew(t)
	labeled(t, core, c)
	s.Poll = 10 * time.Millisecond
	core.Mute(true) // as under MAESTRO_HUB: reads reach the hub, its events never arrive
	ctx := context.Background()

	done := waitPosts(s, core, c, -1, nil, 5*time.Second)
	listening(t, core, 1)
	s.Post(ctx, c, "pm", "@qa heard by polling")
	if w := <-done; w.err != nil || len(w.posts) != 1 {
		t.Fatalf("waited = %+v", w)
	}

	tok, _ := s.Token(ctx, c)
	go func() {
		listening(t, core, 1)
		s.Post(ctx, c, "pm", "@qa again")
	}()
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if got, err := s.WaitChanged(wctx, core, CrewWatch(c.ID), tok, s.CrewToken(c.ID)); err != nil || got == tok {
		t.Fatalf("token wait: %q, %v", got, err)
	}

	s.Post(ctx, c, "pm", "@engineer for the courier")
	k := startCourier(s, core, c.ID, time.Hour)
	defer k.stop()
	eventually(t, "the courier polls", func() bool { return len(core.SentTo("t2")) == 1 })
}

func TestCourierIgnoresStatusOfNonMembers(t *testing.T) {
	s, core, c := newCrew(t)
	labeled(t, core, c)
	core.AddTerminal("t9", map[string]string{LabelCrew: c.ID}) // labeled, but no member yet
	k := startCourier(s, core, c.ID, time.Hour)
	defer k.stop()
	listening(t, core, 1)
	eventually(t, "first round", func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		return len(k.log) == 3
	})
	core.SetStatus("t9", "idle")
	core.SetStatus("t2", "done") // a member's event after it, so the courier has seen t9's
	eventually(t, "the member's round", func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		return len(k.log) >= 4
	})
	time.Sleep(10 * time.Millisecond)
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.log) != 4 || k.log[3].Member != "engineer" {
		t.Fatalf("deliveries after a non-member's status: %+v", k.log)
	}
}
