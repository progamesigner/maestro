package crew

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

func TestTokenFollowsStatusDetailsAndTheIndex(t *testing.T) {
	s, core, c, _ := snapshotCrew(t)
	ctx := context.Background()
	token := func() string {
		t.Helper()
		got, err := s.Token(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	ten, forty := 10, 40
	prev := token()
	for _, step := range []struct {
		name   string
		change func()
	}{
		{"msg only", func() { core.Report("t1", hc.AgentStatus{State: "working", Msg: "reading"}, t0) }},
		{"progress only", func() { core.Report("t1", hc.AgentStatus{State: "working", Msg: "reading", Progress: &ten}, t0) }},
		{"progress value", func() { core.Report("t1", hc.AgentStatus{State: "working", Msg: "reading", Progress: &forty}, t0) }},
		{"kind only", func() { core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "permission"}, t0) }},
		{"blocked on something else", func() { core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "question"}, t0) }},
		{"another crew starts", func() { s.Init(ctx, "Second", "", You, nil) }},
		{"a terminal ends", func() { core.Kill(ctx, "t2") }},
	} {
		step.change()
		next := token()
		if next == prev {
			t.Errorf("%s: token stayed %s", step.name, next)
		}
		prev = next
	}
	if token() != prev {
		t.Error("token changed with nothing changing")
	}
}

// TestTokenIgnoresDeliveryClaims: a claim and its release leave the panel as it was; a moved cursor does not.
func TestTokenIgnoresDeliveryClaims(t *testing.T) {
	s, core, c := newCrew(t)
	ctx := context.Background()
	s.Post(ctx, c, "pm", "@engineer one")
	before, _ := s.Token(ctx, c)
	for _, cl := range []map[string]claim{{"engineer": {Holder: "x", Until: t0.Add(claimFor)}}, nil} {
		if _, err := update(ctx, core, cursorDoc(c.ID), func(cur *cursorState, _ bool) error {
			cur.Claims = cl
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Token(ctx, c); got != before {
			t.Fatalf("claims %v moved the token", cl)
		}
	}
	s.Deliver(ctx, c, "engineer")
	if got, _ := s.Token(ctx, c); got == before {
		t.Fatal("delivering kept the token")
	}
}

// racingCore runs change just before the nth read of one document returns, as if another writer landed there.
type racingCore struct {
	*hctest.Core
	name   string
	n      int
	reads  int
	change func()
}

func (r *racingCore) DocGet(ctx context.Context, name string) (hc.Doc, error) {
	if name == r.name {
		if r.reads++; r.reads == r.n {
			r.change()
		}
	}
	return r.Core.DocGet(ctx, name)
}

// A snapshot may be newer than its token (the panel's wait then wakes at once) but never older: a token that
// already counts a change must come with a snapshot that shows it.
func TestSnapshotIsNeverOlderThanItsToken(t *testing.T) {
	ctx := context.Background()
	for _, doc := range []string{"crew", indexDoc} {
		for n := 1; n <= 4; n++ {
			t.Run(fmt.Sprintf("%s read %d", doc, n), func(t *testing.T) {
				s, core, c, _ := snapshotCrew(t)
				name := doc
				if doc == "crew" {
					name = crewDoc(c.ID)
				}
				changed := false
				rc := &racingCore{Core: core, name: name, n: n, change: func() {
					changed = true
					if doc == "crew" {
						s.AddTask(ctx, c.ID, "pm", "Landed in between", "")
					} else {
						s.Init(ctx, "Landed in between", "", You, nil)
					}
				}}
				racing := &Store{Core: rc, Now: s.Now}
				snap, err := racing.Snapshot(ctx, rc, SnapshotOptions{Crew: c.ID})
				if err != nil {
					t.Fatal(err)
				}
				fresh, _ := s.Snapshot(ctx, core, SnapshotOptions{Crew: c.ID})
				got, _ := json.Marshal(snap)
				want, _ := json.Marshal(fresh)
				if changed && snap.Token == fresh.Token && !bytes.Equal(got, want) {
					t.Fatalf("token %s already counts the change, but the snapshot misses it:\n%s\nfresh:\n%s", snap.Token, got, want)
				}
			})
		}
	}
}

// Under a hub, a terminal two hops away is unknown to the token, not gone; one the hub lacks is gone.
func TestTokenKeepsUnreachableTerminalsApartFromGoneOnes(t *testing.T) {
	s := &Store{Core: hc.OnHub(hctest.New(), "vps")}
	ctx := context.Background()
	if k := s.statusKey(ctx, "box/t3"); k != "?" {
		t.Fatalf("box/t3 is %q", k)
	}
	if k := s.statusKey(ctx, "t99"); k != "gone" {
		t.Fatalf("t99 is %q", k)
	}
}
