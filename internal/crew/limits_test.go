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

func TestCapsRefuseOversizedFields(t *testing.T) {
	s, _, c := newCrew(t)
	ctx := context.Background()
	long := func(n int) string { return strings.Repeat("x", n) }
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "the limit is") {
			t.Errorf("%s: err = %v, want the limit", what, err)
		}
	}

	_, err := s.Init(ctx, long(MaxTitle+1), "", "", nil)
	refused("title", err)
	_, err = s.Init(ctx, "Shop", long(MaxTitle+1), "", nil)
	refused("goal", err)

	_, err = s.AddTask(ctx, c.ID, "pm", long(MaxTaskTitle+1), "")
	refused("task title", err)
	if _, err := s.AddTask(ctx, c.ID, "pm", long(MaxTaskTitle), "engineer"); err != nil {
		t.Fatal(err)
	}
	_, _, err = s.FinishTask(ctx, c.ID, 1, "engineer", long(MaxNote+1))
	refused("note", err)

	_, err = s.Lease(ctx, c.ID, "engineer", long(MaxGlob+1), time.Hour)
	refused("pattern", err)
	for i := range MaxLeases {
		if _, err := s.Lease(ctx, c.ID, "engineer", fmt.Sprintf("src/%d/**", i), time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Lease(ctx, c.ID, "engineer", "src/x/**", time.Hour); err == nil || !strings.Contains(err.Error(), "holds 50 leases") {
		t.Errorf("lease %d: err = %v", MaxLeases+1, err)
	}
	if _, err := s.Lease(ctx, c.ID, "engineer", "src/0/**", 2*time.Hour); err != nil {
		t.Errorf("renewing a lease at the cap: %v", err)
	}

	for i := len(c.Members); i < MaxMembers; i++ {
		if _, err := s.Add(ctx, c.ID, Member{Name: fmt.Sprintf("m%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Add(ctx, c.ID, Member{Name: "extra"}); err == nil || !strings.Contains(err.Error(), "the most it can") {
		t.Errorf("member %d: err = %v", MaxMembers+1, err)
	}
	if doc := len(s.Core.(interface{ Doc(string) string }).Doc(crewDoc(c.ID))); doc > 64<<10 {
		t.Errorf("the crew document grew to %d bytes", doc)
	}
}

func TestCapsRefuseOversizedRemoteOps(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	rs := &Store{Core: lap}
	if _, err := rs.Queue(ctx, c.ID, "lap", OpTaskAdd, TaskArgs{Title: strings.Repeat("x", 990<<10)}); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Queue(ctx, c.ID, "lap", OpLease, LeaseArgs{Glob: strings.Repeat("a", MaxGlob+1), TTL: "1h"}); err != nil {
		t.Fatal(err)
	}
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "lap"); n != 2 || err != nil {
		t.Fatalf("drain = %d, %v", n, err)
	}
	c, _ = s.Load(ctx, c.ID)
	if len(c.Tasks) != 0 || len(c.Leases) != 0 {
		t.Fatalf("applied an oversized op: %d tasks, %d leases", len(c.Tasks), len(c.Leases))
	}
	if rec := hub.Doc(appliedDoc(c.ID)); strings.Count(rec, "the limit is") != 2 {
		t.Fatalf("not recorded as refused: %s", rec)
	}
	// The crew still takes writes.
	if _, err := s.AddTask(ctx, c.ID, "pm", "Cart", ""); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveReopensClaimedTasks(t *testing.T) {
	s, _, c := newCrew(t)
	ctx := context.Background()
	s.AddTask(ctx, c.ID, "pm", "Cart", "engineer")
	s.AddTask(ctx, c.ID, "pm", "API", "engineer")
	s.FinishTask(ctx, c.ID, 2, "engineer", "merged")
	s.AddTask(ctx, c.ID, "pm", "Docs", "qa")
	if _, err := s.Remove(ctx, c.ID, "engineer"); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Load(ctx, c.ID)
	want := []string{"open/", "done/engineer", "claimed/qa"}
	for i, task := range c.Tasks {
		if got := task.State + "/" + task.Owner; got != want[i] {
			t.Errorf("task #%d is %s, want %s", task.ID, got, want[i])
		}
	}
}

func TestBatchLimits(t *testing.T) {
	ops := make([]Op, 150)
	for i := range ops {
		ops[i] = Op{N: i + 1, Op: OpCue}
	}
	if got := batch(ops); len(got) != MaxBatchOps {
		t.Errorf("batch of 150 small ops = %d", len(got))
	}
	big, _ := json.Marshal(CueArgs{Text: strings.Repeat("x", 400<<10)})
	for i := range ops {
		ops[i].Args = big
	}
	if got := batch(ops); len(got) != 2 {
		t.Errorf("batch of 400 KB ops = %d, want 2", len(got))
	}
	huge, _ := json.Marshal(CueArgs{Text: strings.Repeat("x", 2<<20)})
	if got := batch([]Op{{N: 1, Args: huge}, {N: 2}}); len(got) != 1 {
		t.Errorf("an op over the budget on its own = %d, want 1", len(got))
	}
}

func TestDrainRefusesAnOversizedBatch(t *testing.T) {
	s, hub, c, _ := remoteCrew(t)
	hub.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
		return hc.ExecResult{Stdout: []byte("[" + strings.Repeat(" ", MaxBatchBytes) + "]")}, nil
	}
	if _, err := s.Drain(context.Background(), c, "lap", "lap"); err == nil || !strings.Contains(err.Error(), "more than one batch") {
		t.Fatalf("drain err = %v", err)
	}
}
