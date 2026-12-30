package ensemble

import (
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

func resumeFixture(t *testing.T, status string) (*Store, *hctest.Core, *Ensemble, *clock) {
	t.Helper()
	s, core, c, ck := snapshotEnsemble(t)
	core.AddTerminal("t2", map[string]string{LabelEnsemble: c.ID, LabelPlayer: "engineer"})
	core.Report("t2", hc.AgentStatus{State: status}, t0)
	ctx := t.Context()
	if _, err := s.AddTaskWithOptions(ctx, c.ID, "pm", "cart", "", TaskOptions{Acceptance: []string{"tests pass"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteTask(ctx, c.ID, 1, You, "engineer"); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.Load(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.dispatchReady(ctx, fresh, "engineer", status); err != nil {
		t.Fatal(err)
	}
	if len(core.Sent) != 1 {
		t.Fatal("expected assignment")
	}
	core.Sent = nil
	got, err := s.Load(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	sweepCourier(t, s, core, got)
	ck.t = t0.Add(StalledAfter)
	return s, core, got, ck
}

func TestResumeOnce(t *testing.T) {
	for _, status := range []string{"idle", "done"} {
		t.Run(status, func(t *testing.T) {
			s, core, c, ck := resumeFixture(t, status)
			report := func(d Delivery) {
				if d.Err != nil {
					t.Fatal(d.Err)
				}
			}
			ck.t = ck.t.Add(-time.Millisecond)
			s.resumeStalled(t.Context(), c, report, nil)
			if len(core.Sent) != 0 {
				t.Fatal("too early")
			}
			ck.t = ck.t.Add(time.Millisecond)
			s.resumeStalled(t.Context(), c, report, map[string]bool{"qa": true})
			restarted := &Store{Core: core, Now: ck.now}
			ck.t = ck.t.Add(time.Hour)
			restarted.resumeStalled(t.Context(), c, report, nil)
			if len(core.Sent) != 1 || core.Sent[0].Terminal != "t2" || !strings.Contains(core.Sent[0].Text, "#1") {
				t.Fatalf("sent %+v", core.Sent)
			}
			snap, err := restarted.Snapshot(t.Context(), core, SnapshotOptions{Ensemble: c.ID})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(needs(snap), "stalled:engineer") || !snap.Tasks[0].Updated.Equal(t0) {
				t.Fatal("reminder hid the stall")
			}
		})
	}
}

func TestResumeCAS(t *testing.T) {
	s, core, c, _ := resumeFixture(t, "idle")
	changed := false
	core.BeforeSet = func(name string) {
		if name != ensembleDoc(c.ID) {
			return
		}
		core.BeforeSet = nil
		changed = true
		if _, _, _, err := s.GiveTask(t.Context(), c.ID, 1, You, "qa"); err != nil {
			t.Fatal(err)
		}
	}
	s.resumeStalled(t.Context(), c, func(d Delivery) {
		if d.Err != nil {
			t.Fatal(d.Err)
		}
	}, nil)
	if !changed || len(core.Sent) != 0 {
		t.Fatalf("changed=%v sent=%v", changed, core.Sent)
	}
}

func TestResumeCrashBeforeSend(t *testing.T) {
	s, core, c, ck := resumeFixture(t, "idle")
	core.BeforeSend = func(string, string) { panic("crash") }
	func() {
		defer func() {
			if recover() != "crash" {
				t.Fatal("did not reach send")
			}
		}()
		s.resumeStalled(t.Context(), c, func(d Delivery) { t.Fatal(d.Err) }, nil)
	}()
	core.BeforeSend = nil
	ck.t = ck.t.Add(claimFor + time.Second)
	restarted := &Store{Core: core, Now: ck.now}
	fresh, err := restarted.Load(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !fresh.Task(1).ResumeAttempted {
		t.Fatal("missing durable attempt")
	}
	restarted.resumeStalled(t.Context(), fresh, func(d Delivery) { t.Fatal(d.Err) }, nil)
	if len(core.Sent) != 0 {
		t.Fatalf("retried after crash: %+v", core.Sent)
	}
}

func TestResumeSkips(t *testing.T) {
	for _, reason := range []string{"manual", "busy", "pending", "escalated", "dispatch pending", "post pending", "recent post", "recent status", "recent progress", "working", "blocked", "error", "gone", "relabeled", "replaced"} {
		t.Run(reason, func(t *testing.T) {
			s, core, c, ck := resumeFixture(t, "idle")
			ctx := t.Context()
			switch reason {
			case "manual":
				c.Dispatches = nil
			case "pending", "escalated":
				c.Task(1).ReviewState = reason
			case "dispatch pending":
				d := c.Dispatches[1]
				d.Pending = true
				c.Dispatches[1] = d
			case "post pending", "recent post":
				from, text := "pm", "@engineer check"
				if reason == "recent post" {
					from, text = "engineer", "@pm progress"
				}
				if _, err := s.Post(ctx, c, from, text); err != nil {
					t.Fatal(err)
				}
			case "recent status":
				core.Report("t2", hc.AgentStatus{State: "done"}, ck.t)
			case "recent progress":
				core.Report("t2", hc.AgentStatus{State: "idle", Msg: "progress"}, ck.t)
				sweepCourier(t, s, core, c)
			case "working", "blocked", "error":
				core.Report("t2", hc.AgentStatus{State: reason}, t0)
			case "gone":
				if err := core.Kill(ctx, "t2"); err != nil {
					t.Fatal(err)
				}
			case "relabeled":
				core.AddTerminal("t2", map[string]string{LabelEnsemble: "other", LabelPlayer: "engineer"})
			case "replaced":
				c.Players["engineer"].Terminal = "t3"
			}
			s.resumeStalled(ctx, c, func(d Delivery) {
				if d.Err != nil {
					t.Fatal(d.Err)
				}
			}, map[string]bool{"engineer": reason == "busy"})
			fresh, err := s.Load(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(core.Sent) != 0 || fresh.Task(1).ResumeAttempted {
				t.Fatalf("attempted resume: %+v", core.Sent)
			}
		})
	}
}

func TestResumeReassignedAfterMark(t *testing.T) {
	s, core, c, _ := resumeFixture(t, "idle")
	core.AfterSet = func(name string) {
		if name != ensembleDoc(c.ID) {
			return
		}
		core.AfterSet = nil
		if _, _, _, err := s.GiveTask(t.Context(), c.ID, 1, You, "qa"); err != nil {
			t.Fatal(err)
		}
	}
	s.resumeStalled(t.Context(), c, func(d Delivery) { t.Fatal(d.Err) }, nil)
	if len(core.Sent) != 0 {
		t.Fatalf("sent after reassignment: %+v", core.Sent)
	}
}
