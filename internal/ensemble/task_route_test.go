package ensemble

import (
	"strings"
	"sync"
	"testing"

	"github.com/progamesigner/maestro/internal/hctest"
)

func routed(t *testing.T) (*Store, *hctest.Core, *Ensemble) {
	t.Helper()
	s, core, c := newEnsemble(t)
	ctx := t.Context()
	core.AddTerminal("t2", map[string]string{LabelEnsemble: c.ID, LabelPlayer: "engineer"})
	if _, err := s.AddTaskWithOptions(ctx, c.ID, "pm", "Build", "", TaskOptions{Acceptance: []string{"tests pass"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteTask(ctx, c.ID, 1, "pm", "engineer"); err != nil {
		t.Fatal(err)
	}
	c, err := s.Load(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	return s, core, c
}

func TestRouteEligibility(t *testing.T) {
	s, core, c := routed(t)
	ctx := t.Context()
	if _, err := s.AddTask(ctx, c.ID, You, "Prepare", "engineer"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		n      int
		by, to string
	}{{1, "qa", "engineer"}, {1, "qa", ""}, {2, You, ""}, {2, You, "qa"}} {
		if _, err := s.RouteTask(ctx, c.ID, p.n, p.by, p.to); err == nil {
			t.Fatal(p)
		}
	}
	sweepCourier(t, s, core, c)
	if _, err := s.DropTask(ctx, c.ID, 2, You); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteTask(ctx, c.ID, 2, You, "qa"); err == nil {
		t.Fatal("routed without acceptance")
	}
	if _, err := s.AddTaskWithOptions(ctx, c.ID, You, "Test", "", TaskOptions{Acceptance: []string{"green"}, Dependencies: []int{2}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteTask(ctx, c.ID, 3, You, "engineer"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteTask(ctx, c.ID, 1, You, ""); err != nil {
		t.Fatal(err)
	}
	sweepCourier(t, s, core, c)
	if _, _, err := s.FinishTask(ctx, c.ID, 2, You, ""); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"working", "blocked", ""} {
		core.SetStatus("t2", state)
		sweepCourier(t, s, core, c)
	}
	if got, _ := s.Load(ctx, c.ID); got.Task(3).State != Open || len(core.Sent) != 0 {
		t.Fatalf("%+v %+v", got.Tasks, core.Sent)
	}
	core.SetStatus("t2", "done")
	sweepCourier(t, s, core, c)
	if len(core.Sent) != 1 || !strings.Contains(core.Sent[0].Text, "#3 is yours") {
		t.Fatal(core.Sent)
	}
}

func TestRouteRestart(t *testing.T) {
	s, core, c := routed(t)
	core.BeforeSend = func(string, string) { core.SetStatus("t2", "blocked") }
	if err := s.dispatchReady(t.Context(), c, "engineer", "idle"); err == nil {
		t.Fatal("expected status mismatch")
	}
	c, _ = s.Load(t.Context(), c.ID)
	if !c.Dispatches[1].Pending || c.Task(1).AutoTo != "" || c.Task(1).Owner != "engineer" || len(core.Sent) > 0 {
		t.Fatal(c, core.Sent)
	}
	core.BeforeSend = nil
	core.SetStatus("t2", "idle")
	restarted := &Store{Core: core, Now: s.Now}
	sweepCourier(t, restarted, core, c)
	sweepCourier(t, restarted, core, c)
	if len(core.Sent) != 1 || !strings.Contains(core.Sent[0].Text, "tests pass") {
		t.Fatal(core.Sent)
	}
}

func TestRouteRaces(t *testing.T) {
	for _, op := range []string{"remove", "manual", "clear", "labels", "terminal", "gone", "other task", "drop after claim", "give after claim"} {
		t.Run(op, func(t *testing.T) {
			s, core, c := routed(t)
			ctx := t.Context()
			race := func(name string) {
				if name != ensembleDoc(c.ID) {
					return
				}
				core.BeforeSet, core.AfterSet = nil, nil
				var err error
				switch op {
				case "remove":
					_, err = s.Remove(ctx, c.ID, "engineer")
					if err == nil {
						_, err = s.Add(ctx, c.ID, *c.Players["engineer"])
					}
				case "manual":
					_, err = s.ClaimTask(ctx, c.ID, 1, "qa")
				case "clear":
					_, err = s.RouteTask(ctx, c.ID, 1, You, "")
				case "labels":
					core.AddTerminal("t2", map[string]string{LabelEnsemble: c.ID, LabelPlayer: "qa"})
				case "terminal":
					_, err = s.SetTerminal(ctx, c.ID, "engineer", "t2", "t8")
				case "gone":
					err = core.Kill(ctx, "t2")
				case "other task":
					_, err = s.AddTask(ctx, c.ID, You, "Other", "engineer")
				case "drop after claim":
					_, err = s.DropTask(ctx, c.ID, 1, You)
				case "give after claim":
					_, _, _, err = s.GiveTask(ctx, c.ID, 1, You, "qa")
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if strings.Contains(op, "after") {
				core.AfterSet = race
			} else if op == "gone" || op == "labels" {
				race(ensembleDoc(c.ID))
			} else {
				core.BeforeSet = race
			}
			if err := s.dispatchReady(ctx, c, "engineer", "idle"); err != nil {
				t.Fatal(err)
			}
			fresh, err := s.Load(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.dispatchReady(ctx, fresh, "engineer", "idle"); err != nil {
				t.Fatal(err)
			}
			got, _ := s.Load(ctx, c.ID)
			if len(core.Sent) > 0 || got.Task(1).Owner == "engineer" {
				t.Fatal(core.Sent, got.Tasks)
			}
		})
	}
}

func TestRouteTwoCouriers(t *testing.T) {
	s, core, c := routed(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := s.dispatchReady(t.Context(), c, "engineer", "idle"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(core.Sent) != 1 {
		t.Fatal(core.Sent)
	}
}

func TestRouteWaitsForPostsAndRejectsStaleSweep(t *testing.T) {
	s, core, c := routed(t)
	ctx := t.Context()
	if _, err := s.Post(ctx, c, "pm", "@engineer Read this first"); err != nil {
		t.Fatal(err)
	}
	sweepCourier(t, s, core, c)
	got, err := s.Load(ctx, c.ID)
	if err != nil || len(core.Sent) != 1 || !strings.Contains(core.Sent[0].Text, "Read this first") || got.Task(1).State != Open {
		t.Fatalf("%v %+v %v", got, core.Sent, err)
	}
	if _, err := s.RouteTask(ctx, c.ID, 1, You, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteTask(ctx, c.ID, 1, You, "engineer"); err != nil {
		t.Fatal(err)
	}
	if err := s.dispatchReady(ctx, c, "engineer", "idle"); err != nil {
		t.Fatal(err)
	}
	if len(core.Sent) != 1 {
		t.Fatalf("old sweep dispatched a new route: %+v", core.Sent)
	}
	sweepCourier(t, s, core, c)
	if len(core.Sent) != 2 || !strings.Contains(core.Sent[1].Text, "#1 is yours") {
		t.Fatal(core.Sent)
	}
}
