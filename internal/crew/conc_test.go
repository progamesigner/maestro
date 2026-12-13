package crew

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
