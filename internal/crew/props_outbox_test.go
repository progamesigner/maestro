package crew

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// hubState is what applying lap's ops can change on the hub, in a form two runs can compare.
func hubState(t *testing.T, s *Store, id string) string {
	t.Helper()
	ctx := context.Background()
	c, err := s.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	posts, err := s.Posts(ctx, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	rec, _, err := get[applied](ctx, s.Core, appliedDoc(id))
	if err != nil {
		t.Fatal(err)
	}
	// A replayed refusal may give another reason (the crew moved on since), so only which ops failed counts.
	var failed []string
	var last *appliedMember
	if m := rec.Members["lap"]; m != nil {
		cp := *m
		for _, f := range cp.Failed {
			failed = append(failed, fmt.Sprintf("%d %s", f.N, f.Op))
		}
		cp.Failed, cp.Seq, last = nil, 0, &cp // Seq is how far the log had got, which moves on between runs
	}
	var leases []string // who holds what; when each ends is compared on its own
	for _, l := range c.Live(t0) {
		leases = append(leases, l.Member+" "+l.Glob)
	}
	b, _ := json.Marshal(map[string]any{"lead": c.Lead, "leases": leases, "posts": posts, "applied": last, "failed": failed})
	return string(b)
}

var lineSeq = regexp.MustCompile(`(?m)^\[maestro #(\d+) from `)

// delivered counts the posts typed into each terminal; notices about refused ops are not posts.
func delivered(core interface{ SentTo(string) []string }) string {
	var out []string
	for _, term := range []string{"t1", "t2", "t3", "lap/t7"} {
		n := 0
		for _, text := range core.SentTo(term) {
			n += len(lineSeq.FindAllString(text, -1))
		}
		out = append(out, fmt.Sprintf("%s=%d", term, n))
	}
	return strings.Join(out, " ")
}

// decodeOps turns fuzz input into ops a remote member could queue, valid or not.
func decodeOps(in []byte) []struct {
	op   string
	args any
} {
	targets := []string{"engineer", "pm", "all", "zed"}
	globs := []string{"src/**", "docs/**", "README.md", ""}
	ttls := []string{"30m", "0s", "soon"}
	var ops []struct {
		op   string
		args any
	}
	for i := 0; i+1 < len(in) && len(ops) < 12; i += 2 {
		b, a := in[i], int(in[i+1])
		var op string
		var args any
		switch b % 4 {
		case 0:
			op, args = OpCue, CueArgs{fmt.Sprintf("@%s note %d", targets[a%4], i)}
		case 1:
			op, args = OpLease, LeaseArgs{Glob: globs[a%4], TTL: ttls[(a/4)%3]}
		case 2:
			op, args = OpUnlease, UnleaseArgs{Glob: globs[a%4]}
		case 3:
			op, args = OpPass, PassArgs{To: append(targets, You)[a%5]}
		}
		ops = append(ops, struct {
			op   string
			args any
		}{op, args})
	}
	return ops
}

func checkOutboxReplay(t *testing.T, in []byte) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	var err error
	if c, err = s.Pass(ctx, c.ID, "pm", "lap"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lease(ctx, c.ID, "engineer", "docs/**", time.Hour); err != nil {
		t.Fatal(err)
	}
	hub.Statuses["t2"], hub.Statuses["lap/t7"] = "idle", "idle"
	ck := &clock{t0}
	s.Now = ck.now
	if len(in)%2 == 1 {
		// Fill the log to one short of a segment, so lap's first post closes it and later posts roll over.
		for range SegmentMaxPosts - 1 {
			if _, err := s.appendPost(ctx, c, Post{From: "pm", To: []string{"qa"}, Text: "@qa fill", At: t0}); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.Mirror(ctx, c, "lap")
	fakeRemoteWait(t, hub, lap, 10*time.Millisecond)
	rs := &Store{Core: lap, Now: s.Now}
	for _, q := range decodeOps(in) {
		if _, err := rs.Queue(ctx, c.ID, "lap", q.op, q.args); err != nil {
			t.Fatal(err)
		}
	}
	queued, _ := lap.DocGet(ctx, outboxDoc(c.ID, "lap"))
	drain := func() {
		for range 3 {
			c, _ := s.Load(ctx, c.ID)
			if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil {
				t.Fatalf("drain: %v", err)
			} else if n == 0 {
				return
			}
		}
		t.Fatal("the outbox never emptied")
	}
	drain()
	// The crew goes on before the replay: pm posts to qa, who is working, so nothing is typed in.
	for range 3 {
		if _, err := s.Post(ctx, c, "pm", "@qa meanwhile"); err != nil {
			t.Fatal(err)
		}
	}
	once, sentOnce := hubState(t, s, c.ID), delivered(hub)
	leasesOnce := leaseEnds(t, s, c.ID)

	// Apply the same ops again a minute later, as if the hub had lost its record of applying them.
	ck.t = t0.Add(time.Minute)
	now, _ := lap.DocGet(ctx, outboxDoc(c.ID, "lap"))
	if _, err := lap.DocSet(ctx, outboxDoc(c.ID, "lap"), queued.Value, now.Version); err != nil {
		t.Fatal(err)
	}
	rec, _ := hub.DocGet(ctx, appliedDoc(c.ID))
	if _, err := hub.DocSet(ctx, appliedDoc(c.ID), applied{}, rec.Version); err != nil {
		t.Fatal(err)
	}
	drain()
	if twice := hubState(t, s, c.ID); twice != once {
		t.Fatalf("applying the ops twice differs from once\nonce:  %s\ntwice: %s", once, twice)
	}
	if got := delivered(hub); got != sentOnce {
		t.Fatalf("posts typed in: once %s, twice %s", sentOnce, got)
	}
	// A replayed lease renews from the time of the replay, so it may end later, never earlier.
	for k, end := range leaseEnds(t, s, c.ID) {
		if end.Before(leasesOnce[k]) {
			t.Fatalf("replaying shortened lease %s from %s to %s", k, leasesOnce[k], end)
		}
	}
}

// leaseEnds maps each live lease, as "member glob", to when it ends.
func leaseEnds(t *testing.T, s *Store, id string) map[string]time.Time {
	t.Helper()
	c, err := s.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]time.Time{}
	for _, l := range c.Live(t0) {
		out[l.Member+" "+l.Glob] = l.Expires
	}
	return out
}

var outboxSeeds = [][]byte{
	{0, 0, 1, 0, 0, 1},             // cue, lease src/**, cue
	{1, 1, 2, 1, 1, 1},             // lease docs/** (engineer holds it), unlease, again
	{1, 0, 2, 0, 1, 0},             // lease, unlease, lease
	{3, 0, 3, 1, 0, 0},             // pass to engineer, pass to pm (refused), cue
	{3, 4, 0, 3, 1, 4, 1, 8, 2, 3}, // pass to you, cue a stranger, bad ttl, bad glob, unlease all
	{0, 0, 0},                      // odd length: lap's cue lands as #200, pm's next posts open segment 2
	{1, 0, 0, 1, 2},                // odd length: a lease, then a cue across the boundary
}

func TestOutboxReplaySeeds(t *testing.T) {
	for _, in := range outboxSeeds {
		checkOutboxReplay(t, in)
	}
}

func FuzzOutboxReplay(f *testing.F) {
	for _, in := range outboxSeeds {
		f.Add(in)
	}
	f.Fuzz(checkOutboxReplay)
}
