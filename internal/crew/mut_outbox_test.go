package crew

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// Each bad op must be refused and recorded, and must not hold up the good op queued after it.
func TestDrainRefusesBadOpsAndMovesOn(t *testing.T) {
	for _, tc := range []struct {
		name, op string
		args     any
	}{
		{"pass by a non-lead", OpPass, PassArgs{To: "engineer"}},
		{"zero ttl", OpLease, LeaseArgs{Glob: "src/**", TTL: "0s"}},
		{"unknown op", "format-disk", struct{}{}},
		{"cue to a stranger", OpCue, CueArgs{"@nobody hi"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, hub, c, lap := remoteCrew(t)
			ctx := context.Background()
			rs := &Store{Core: lap}
			rs.Queue(ctx, c.ID, "lap", tc.op, tc.args)
			rs.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm after the bad op"})
			fakeRemoteWait(t, hub, lap, 50*time.Millisecond)
			if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 2 {
				t.Fatalf("drain = %d, %v", n, err)
			}
			rec, _, _ := get[applied](ctx, hub, appliedDoc(c.ID))
			if m := rec.Members["lap"]; m == nil || m.Op != 2 || len(m.Failed) != 1 || m.Failed[0].N != 1 {
				t.Fatalf("applied = %s", hub.Doc(appliedDoc(c.ID)))
			}
			if posts, _ := s.Posts(ctx, c, 0); len(posts) != 1 || !strings.Contains(posts[0].Text, "after the bad op") {
				t.Errorf("posts = %+v", posts)
			}
			c, _ = s.Load(ctx, c.ID)
			if c.Lead != "pm" || len(c.Live(t0)) != 0 {
				t.Errorf("lead %s, leases %+v", c.Lead, c.Live(t0))
			}
		})
	}
}

// An outbox of someone who is not in the crew applies nothing, and is refused rather than retried.
func TestDrainRefusesAStranger(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	(&Store{Core: lap}).Queue(ctx, c.ID, "ghost", OpLease, LeaseArgs{Glob: "src/**", TTL: "1h"})
	fakeRemoteWait(t, hub, lap, 50*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "ghost"); err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	rec, _, _ := get[applied](ctx, hub, appliedDoc(c.ID))
	if m := rec.Members["ghost"]; m == nil || len(m.Failed) != 1 || !strings.Contains(m.Failed[0].Err, "not in the crew") {
		t.Fatalf("applied = %s", hub.Doc(appliedDoc(c.ID)))
	}
	if c, _ = s.Load(ctx, c.ID); len(c.Leases) != 0 {
		t.Fatalf("leases = %+v", c.Leases)
	}
}

// A slower drainer never lowers the applied record another drainer moved ahead, so the ops between are not
// applied again: here a lease the lead released afterwards would come back.
func TestDrainKeepsTheAppliedRecordOfAFasterDrainer(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	rs := &Store{Core: lap}
	rs.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm one"})
	rs.Queue(ctx, c.ID, "lap", OpLease, LeaseArgs{Glob: "src/**", TTL: "1h"})

	// This drainer's wait saw only #1. While it records #1, the other drainer applies and records #2
	// and dies before acknowledging it on lap.
	o, _, _ := get[outbox](ctx, lap, outboxDoc(c.ID, "lap"))
	first, _ := json.Marshal(o.Ops[:1])
	hub.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) { return hc.ExecResult{Stdout: first}, nil }
	hub.BeforeSet = func(name string) {
		if name != appliedDoc(c.ID) {
			return
		}
		hub.BeforeSet = nil
		if _, err := s.Lease(ctx, c.ID, "lap", "src/**", time.Hour); err != nil {
			t.Error(err)
		}
		hub.DocSet(ctx, name, applied{Members: map[string]*appliedMember{"lap": {Op: 2, Seq: 1}}}, 0)
	}
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	rec, _, _ := get[applied](ctx, hub, appliedDoc(c.ID))
	if m := rec.Members["lap"]; m == nil || m.Op != 2 {
		t.Fatalf("applied record lowered: %s", hub.Doc(appliedDoc(c.ID)))
	}

	if _, err := s.Unlease(ctx, c.ID, "lap", "src/**"); err != nil {
		t.Fatal(err)
	}
	fakeRemoteWait(t, hub, lap, 50*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 0 {
		t.Fatalf("second drain = %d, %v", n, err)
	}
	if c, _ = s.Load(ctx, c.ID); len(c.Live(t0)) != 0 {
		t.Fatalf("lease #2 applied twice: %+v", c.Live(t0))
	}
}

// Ops the remote returns at or below the applied record, as an older baton might, are not applied again.
func TestDrainSkipsOpsAlreadyApplied(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	rs := &Store{Core: lap}
	rs.Queue(ctx, c.ID, "lap", OpLease, LeaseArgs{Glob: "src/**", TTL: "1h"})
	o, _, _ := get[outbox](ctx, lap, outboxDoc(c.ID, "lap"))
	stale := o.Ops
	fakeRemoteWait(t, hub, lap, 50*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if _, err := s.Unlease(ctx, c.ID, "lap", "src/**"); err != nil {
		t.Fatal(err)
	}

	// The remote ignores --after and hands back #1 again with the new #2.
	rs.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm two"})
	o, _, _ = get[outbox](ctx, lap, outboxDoc(c.ID, "lap"))
	all, _ := json.Marshal(append(stale, o.Ops...))
	hub.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) { return hc.ExecResult{Stdout: all}, nil }
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	if c, _ = s.Load(ctx, c.ID); len(c.Live(t0)) != 0 {
		t.Fatalf("lease #1 applied twice: %+v", c.Live(t0))
	}
}
