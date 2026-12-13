package crew

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

func TestCourierDrainsRemoteMembersAndMirrors(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	ctx := context.Background()
	k := startCourier(s, hub, c.ID, time.Hour)
	defer k.stop()

	remote := &Store{Core: lap}
	eventually(t, "the crew is copied to lap", func() bool { _, err := remote.Load(ctx, c.ID); return err == nil })
	remote.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm sent from lap"})
	eventually(t, "the hub applies lap's op", func() bool {
		posts, _ := s.Posts(ctx, c, 0)
		return len(posts) == 1 && posts[0].From == "lap"
	})
	s.Post(ctx, c, "pm", "@lap got it")
	eventually(t, "the hub's post reaches lap's copy", func() bool {
		posts, _ := remote.Posts(ctx, c, 0)
		return len(posts) == 2
	})
}

// pullLog records which pull loops a courier runs.
type pullLog struct {
	mu     sync.Mutex
	events []string
	live   map[string]bool
}

func (p *pullLog) pull(ctx context.Context, _ *Crew, machine, member string) {
	key := member + "@" + machine
	p.mu.Lock()
	p.events = append(p.events, "start "+key)
	p.live[key] = true
	p.mu.Unlock()
	<-ctx.Done()
	p.mu.Lock()
	p.events = append(p.events, "stop "+key)
	delete(p.live, key)
	p.mu.Unlock()
}

func (p *pullLog) running() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for k := range p.live {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestCourierStartsAndStopsPullLoops(t *testing.T) {
	s, hub, c, _ := remoteCrew(t)
	ctx, cancel := context.WithCancel(context.Background())
	p := &pullLog{live: map[string]bool{}}
	done := make(chan error, 1)
	go func() { done <- s.Courier(ctx, hub, c.ID, time.Hour, func(Delivery) {}, p.pull) }()
	is := func(what string, want ...string) {
		t.Helper()
		eventually(t, what+": "+strings.Join(want, " "), func() bool { return slices.Equal(p.running(), want) })
	}
	is("at start", "lap@lap")

	s.Add(ctx, c.ID, Member{Name: "box", Terminal: "box/t3", Mode: Readonly})
	is("a remote member joins", "box@box", "lap@lap")

	s.Add(ctx, c.ID, Member{Name: "local", Terminal: "t4"})
	time.Sleep(10 * time.Millisecond)
	is("a local member needs no loop", "box@box", "lap@lap")

	s.SetTerminal(ctx, c.ID, "lap", "lap/t7", "vps/t9") // revived on another machine
	is("a member moves", "box@box", "lap@vps")

	s.SetTerminal(ctx, c.ID, "box", "box/t3", "box/t8") // revived on the same machine: the loop keeps going
	s.Remove(ctx, c.ID, "local")
	time.Sleep(10 * time.Millisecond)
	is("same machine", "box@box", "lap@vps")

	s.Remove(ctx, c.ID, "box")
	is("a member leaves", "lap@vps")

	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	is("the courier stops")
	p.mu.Lock()
	defer p.mu.Unlock()
	if n := strings.Count(strings.Join(p.events, ","), "start box@box"); n != 1 {
		t.Fatalf("box's loop started %d times: %v", n, p.events)
	}
}

func TestBatonOn(t *testing.T) {
	_, hub, _, _ := remoteCrew(t)
	ctx := context.Background()
	var asked []hc.ExecSpec
	installed := true
	hub.ExecFunc = func(_ context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		asked = append(asked, spec)
		if !installed {
			return hc.ExecResult{Code: 1}, nil
		}
		return hc.ExecResult{Stdout: []byte("/home/me/.local/bin/baton")}, nil
	}
	if got := BatonOn(ctx, hub, "lap", ""); got != "/home/me/.local/bin/baton" {
		t.Fatalf("installed: %q", got)
	}
	if spec := asked[0]; spec.On != "lap" || spec.Argv[0] != "sh" || !strings.Contains(spec.Argv[2], "$HOME/.local/bin/baton") {
		t.Fatalf("probe = %+v", spec)
	}
	installed = false
	if got := BatonOn(ctx, hub, "lap", ""); got != "baton" {
		t.Fatalf("not installed: %q", got)
	}
	if got := BatonOn(ctx, hub, "lap", "/opt/baton"); got != "/opt/baton" || len(asked) != 2 {
		t.Fatalf("given: %q, %d probes", got, len(asked))
	}
}

func TestWaitChangedWakesOnStatusMessageAndNewCrew(t *testing.T) {
	s, core, c := newCrew(t)
	labeled(t, core, c)
	ctx := context.Background()
	core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "permission", Msg: "run npm test"}, t0)
	for name, change := range map[string]func(){
		"msg only": func() {
			core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "permission", Msg: "run npm build"}, t0)
		},
		"a new crew": func() { s.Init(ctx, "Another", "", "", nil) },
	} {
		tok, _ := s.Token(ctx, c)
		got := make(chan string, 1)
		go func() {
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			tok, err := s.WaitChanged(wctx, core, CrewWatch(c.ID), tok, s.CrewToken(c.ID))
			if err != nil {
				tok = err.Error()
			}
			got <- tok
		}()
		listening(t, core, 1)
		change()
		if now := <-got; now == tok || len(now) != 16 {
			t.Errorf("%s: waited = %q", name, now)
		}
	}
}
