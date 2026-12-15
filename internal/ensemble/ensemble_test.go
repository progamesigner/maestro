package ensemble

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

var t0 = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

func newEnsemble(t *testing.T) (*Store, *hctest.Core, *Ensemble) {
	t.Helper()
	core := hctest.New()
	s := &Store{Core: core, Now: func() time.Time { return t0 }}
	ctx := context.Background()
	c, err := s.Init(ctx, "Checkout", "", "pm", &Player{Name: "pm", Agent: "claude", Terminal: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Player{{Name: "engineer", Agent: "codex", Terminal: "t2"}, {Name: "qa", Agent: "agy", Terminal: "t3", Mode: Readonly}} {
		if c, err = s.Add(ctx, c.ID, m); err != nil {
			t.Fatal(err)
		}
	}
	core.Statuses = map[string]string{"t1": "working", "t2": "idle", "t3": "working"}
	return s, core, c
}

func TestPostAndRead(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	p, err := s.Post(ctx, c, "pm", "@engineer, @qa the cart is yours")
	if err != nil {
		t.Fatal(err)
	}
	if p.Seq != 1 || strings.Join(p.To, ",") != "engineer,qa" {
		t.Fatalf("post = %+v", p)
	}
	p2, _ := s.Post(ctx, c, You, "@all standup in 5")
	if p2.Seq != 2 || !p2.Addressed("qa") || p2.Addressed(You) {
		t.Fatalf("post 2 = %+v", p2)
	}
	posts, _ := s.Posts(ctx, c, 1)
	if len(posts) != 1 || posts[0].Seq != 2 {
		t.Fatalf("since 1 = %+v", posts)
	}
}

func TestPostRejectsUnknownRecipientsAndSenders(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	for _, tc := range []struct{ from, text, want string }{
		{"pm", "no recipient here", "start the message with @name"},
		{"pm", "@ghost hello", "@ghost is not in the ensemble"},
		{"ghost", "@pm hello", "ghost is not in the ensemble"},
		{"pm", "   ", "nothing to post"},
	} {
		if _, err := s.Post(ctx, c, tc.from, tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Post(%q, %q) err = %v, want %q", tc.from, tc.text, err, tc.want)
		}
	}
}

func TestLongPostIsStoredByReference(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	body := "@engineer Plan for the cart refactor\n" + strings.TrimSpace(strings.Repeat("step detail. ", 100))
	p, err := s.Post(ctx, c, "pm", body)
	if err != nil {
		t.Fatal(err)
	}
	if p.Att == "" || p.Size != len(body) || p.Text != "@engineer Plan for the cart refactor" {
		t.Fatalf("post = %+v", p)
	}
	if seg := core.Doc(segmentDoc(c.ID, 1)); strings.Contains(seg, "step detail") {
		t.Fatal("the long body ended up in the log segment")
	}
	if want := "Read it: baton read 1"; !strings.Contains(p.Line(), want) || !strings.Contains(p.Line(), "1.3 KB") {
		t.Fatalf("line = %q", p.Line())
	}
	_, full, err := s.Read(ctx, c, 1)
	if err != nil || full != body {
		t.Fatalf("read = %q, %v", full, err)
	}
}

func TestLogRollsOverToNewSegment(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	for i := range SegmentMaxPosts + 3 {
		p, err := s.Post(ctx, c, "pm", "@qa note")
		if err != nil || p.Seq != i+1 {
			t.Fatalf("post %d = %+v, %v", i, p, err)
		}
	}
	if n := len(core.Names("maestro-v2-" + c.ID + "-log-")); n != 2 {
		t.Fatalf("segments = %d, want 2", n)
	}
	fresh, _ := s.Load(ctx, c.ID)
	if fresh.Segments != 2 {
		t.Fatalf("segment hint = %d", fresh.Segments)
	}
	posts, _ := s.Posts(ctx, fresh, SegmentMaxPosts-1)
	if len(posts) != 4 || posts[0].Seq != SegmentMaxPosts || posts[3].Seq != SegmentMaxPosts+3 {
		t.Fatalf("tail = %d posts starting %d", len(posts), posts[0].Seq)
	}
	// A reader holding a stale hint still finds the newest segment.
	if _, full, err := s.Read(ctx, c, SegmentMaxPosts+3); err != nil || full != "@qa note" {
		t.Fatalf("read across segments: %q, %v", full, err)
	}
}

func TestConcurrentPostsGetDistinctSeqs(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	seqs := make(chan int, 20)
	for range 20 {
		wg.Go(func() {
			p, err := s.Post(ctx, c, "pm", "@qa hi")
			if err != nil {
				t.Error(err)
			}
			seqs <- p.Seq
		})
	}
	wg.Wait()
	close(seqs)
	seen := map[int]bool{}
	for q := range seqs {
		if seen[q] {
			t.Fatalf("seq %d assigned twice", q)
		}
		seen[q] = true
	}
	if len(seen) != 20 {
		t.Fatalf("got %d posts", len(seen))
	}
}

func TestDeliverOnlyToIdleOrDone(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	p, _ := s.Post(ctx, c, "pm", "@engineer @qa start")
	got := s.Notify(ctx, c, p)
	if len(got) != 2 || got[0].Player != "engineer" || got[0].Posts != 1 || got[1].Posts != 0 {
		t.Fatalf("deliveries = %+v", got)
	}
	if sent := core.SentTo("t2"); len(sent) != 1 || sent[0] != "[maestro #1 from pm] @engineer @qa start" {
		t.Fatalf("sent to engineer = %q", sent)
	}
	// qa was working; it gets the post once it is done, and only once.
	core.Statuses["t3"] = "blocked"
	if d := s.Deliver(ctx, c, "qa"); d.Posts != 0 {
		t.Fatal("typed into a blocked agent")
	}
	core.Statuses["t3"] = "done"
	if d := s.Deliver(ctx, c, "qa"); d.Posts != 1 {
		t.Fatalf("qa delivery = %+v", d)
	}
	if d := s.Deliver(ctx, c, "qa"); d.Posts != 0 || len(core.SentTo("t3")) != 1 {
		t.Fatal("delivered twice")
	}
}

func TestRacingDeliveriesSendOnce(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	s.Post(ctx, c, "pm", "@engineer two")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { s.Deliver(ctx, c, "engineer") })
	}
	wg.Wait()
	sent := core.SentTo("t2")
	if len(sent) != 1 || !strings.Contains(sent[0], "#1") || !strings.Contains(sent[0], "#2") {
		t.Fatalf("sent = %q", sent)
	}
}

// TestFailedSendIsRetried: the real core checks send's if when the text goes in, about a second after the
// call starts, so a player that starts working meanwhile makes the send itself fail.
func TestFailedSendIsRetried(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	core.BeforeSend = func(string, string) { core.SetStatus("t2", "working") }
	d := s.Deliver(ctx, c, "engineer")
	if kind := hcKind(d.Err); kind != "status_mismatch" || d.Posts != 0 || d.Cursor != 0 {
		t.Fatalf("send into a player that started working = %+v (kind %q)", d, kind)
	}
	core.BeforeSend = nil
	core.SetStatus("t2", "idle")
	if d := s.Deliver(ctx, c, "engineer"); d.Posts != 1 || d.Cursor != 1 {
		t.Fatalf("retry = %+v", d)
	}
	if got := core.SentTo("t2"); len(got) != 1 {
		t.Fatalf("sent %q, want one send", got)
	}
}

func hcKind(err error) string {
	var e *hc.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

func TestPassTheBaton(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	if _, err := s.Pass(ctx, c.ID, "engineer", "qa"); err == nil {
		t.Fatal("a non-conductor passed the baton")
	}
	got, err := s.Pass(ctx, c.ID, "pm", "engineer")
	if err != nil || got.Conductor != "engineer" {
		t.Fatalf("pass = %v, %v", got.Conductor, err)
	}
	if got, err = s.Pass(ctx, c.ID, You, You); err != nil || got.Conductor != You {
		t.Fatalf("take back = %v, %v", got.Conductor, err)
	}
	if _, err := s.Pass(ctx, c.ID, You, "ghost"); err == nil {
		t.Fatal("passed to a stranger")
	}
}

func TestResolve(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	got, err := s.Resolve(ctx, "", "")
	if err != nil || got.ID != c.ID {
		t.Fatalf("only ensemble = %v, %v", got, err)
	}
	other, _ := s.Init(ctx, "Other", "", You, nil)
	if _, err := s.Resolve(ctx, "", ""); err == nil {
		t.Fatal("two ensembles resolved without a hint")
	}
	if got, _ := s.Resolve(ctx, "", "t2"); got.ID != c.ID {
		t.Fatal("terminal did not pick its ensemble")
	}
	if got, _ := s.Resolve(ctx, other.ID, "t2"); got.ID != other.ID {
		t.Fatal("explicit id lost to the terminal")
	}
}

func TestMatch(t *testing.T) {
	for _, tc := range []struct {
		glob, path string
		want       bool
	}{
		{"src/ui/**", "src/ui/cart.tsx", true},
		{"src/ui/**", "src/ui/a/b/c.tsx", true},
		{"src/ui/**", "src/uix/a.tsx", false},
		{"src/ui", "src/ui/a/b.tsx", true},
		{"src/ui/", "src/ui/a.tsx", true},
		{"./src/ui", "src/ui/a.tsx", true},
		{"src/ui", "src/ui.tsx", false},
		{"src/*.go", "src/a.go", true},
		{"src/*.go", "src/x/a.go", false},
		{"**/*.go", "a.go", true},
		{"**/*.go", "x/y/a.go", true},
		{"docs/**/README.md", "docs/README.md", true},
		{"docs/**/README.md", "docs/a/b/README.md", true},
		{"go.mod", "go.mod", true},
		{"go.mod", "go.sum", false},
	} {
		if got := Match(tc.glob, tc.path); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.glob, tc.path, got, tc.want)
		}
	}
}

func TestLeasesAndCheck(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	if _, err := s.Lease(ctx, c.ID, "engineer", "src/ui/**", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(ctx, c.ID, "pm", "./src/ui/**", time.Hour); err == nil || !strings.Contains(err.Error(), "engineer holds") {
		t.Fatalf("second holder err = %v", err)
	}
	if _, err := s.Lease(ctx, c.ID, "engineer", "src/ui/**", 2*time.Hour); err != nil {
		t.Fatalf("renew: %v", err)
	}
	if _, err := s.Lease(ctx, c.ID, "pm", "[bad", time.Hour); err == nil {
		t.Fatal("accepted a broken pattern")
	}
	if _, err := s.Lease(ctx, c.ID, "qa", "docs/**", time.Hour); err == nil ||
		err.Error() != "qa works in readonly mode and does not edit files, so it cannot take a lease" {
		t.Fatalf("readonly lease err = %v", err)
	}
	c, _ = s.Load(ctx, c.ID)
	if len(c.Leases) != 1 {
		t.Fatalf("leases = %+v", c.Leases)
	}
	paths := []string{"src/ui/cart.tsx", "README.md"}
	if got := c.Check("pm", paths, t0); len(got) != 1 || got[0].Path != "src/ui/cart.tsx" || got[0].Lease.Player != "engineer" {
		t.Fatalf("pm check = %+v", got)
	}
	if got := c.Check("engineer", paths, t0); len(got) != 0 {
		t.Fatalf("holder blocked by own lease: %+v", got)
	}
	if got := c.Check(You, paths, t0); len(got) != 1 {
		t.Fatal("you can commit over a lease without seeing it")
	}
	if got := c.Check("pm", paths, t0.Add(3*time.Hour)); len(got) != 0 {
		t.Fatal("an expired lease still blocks")
	}
	c.Players["pm"].Mode = Readonly
	if got := c.Check("pm", paths, t0); len(got) != 1 {
		t.Fatal("a readonly player, which works in the shared checkout, was not checked")
	}
	c.Players["pm"].Mode = Worktree
	if got := c.Check("pm", paths, t0); len(got) != 0 {
		t.Fatal("a worktree player was blocked")
	}
	if n, err := s.Unlease(ctx, c.ID, "engineer", ""); err != nil || n != 1 {
		t.Fatalf("unlease = %d, %v", n, err)
	}
}

func TestEditDistanceCountsASwapOnce(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"engineer", "egnineer", 1}, {"pm", "pm", 0}, {"qa", "", 2}, {"review", "reveiw", 1}, {"ab", "ba", 1}, {"kitten", "sitting", 3}} {
		if got := editDistance(c.a, c.b); got != c.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
	if got := closest("pn", []string{"pm", "pi"}); got != "" {
		t.Errorf("two near names gave %q", got)
	}
	if got := closest("qa", []string{"pm", "dev"}); got != "" {
		t.Errorf("a short name two edits away gave %q", got)
	}
	if got := closest("revew", []string{"review", "pm"}); got != "review" {
		t.Errorf("revew gave %q", got)
	}
}
