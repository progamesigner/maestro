package crew

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDrainAppliesTaskOpsOnceAcrossCrashes(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	if _, err := s.AddTask(ctx, c.ID, "pm", "Test the cart", ""); err != nil {
		t.Fatal(err)
	}
	rs := &Store{Core: lap}
	for _, q := range []struct {
		op string
		a  TaskArgs
	}{
		{OpTaskAdd, TaskArgs{Title: "Write the API", To: "engineer"}}, // #2, claimed for engineer
		{OpTaskClaim, TaskArgs{N: 1}},
		{OpTaskDone, TaskArgs{N: 1, Note: "shipped"}},
		{OpTaskAdd, TaskArgs{Title: "Docs"}}, // #3
		{OpTaskClaim, TaskArgs{N: 3}},
		{OpTaskDrop, TaskArgs{N: 3}},
	} {
		if _, err := rs.Queue(ctx, c.ID, "lap", q.op, q.a); err != nil {
			t.Fatal(err)
		}
	}
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	// Every other record of an applied op fails, so each op is applied, lost, and applied again.
	var mu sync.Mutex
	records := 0
	hub.FailSet = func(name string) error {
		mu.Lock()
		defer mu.Unlock()
		if name != appliedDoc(c.ID) {
			return nil
		}
		records++
		if records%2 == 1 {
			return errors.New("crash")
		}
		return nil
	}
	for range 20 {
		s.Drain(ctx, c, "lap", "lap")
		if strings.Contains(lap.Doc(outboxDoc(c.ID, "lap")), `"ops":[]`) {
			break
		}
	}
	hub.FailSet = nil
	if o := lap.Doc(outboxDoc(c.ID, "lap")); !strings.Contains(o, `"ops":[]`) {
		t.Fatalf("ops left over: %s", o)
	}
	c, _ = s.Load(ctx, c.ID)
	if len(c.Tasks) != 3 {
		t.Fatalf("tasks = %+v", c.Tasks)
	}
	if t1 := c.Task(1); t1.State != Done || t1.Owner != "lap" || t1.Note != "shipped" {
		t.Fatalf("task 1 = %+v", t1)
	}
	if t2 := c.Task(2); t2.State != Claimed || t2.Owner != "engineer" || t2.Op != "lap#1" {
		t.Fatalf("task 2 = %+v", t2)
	}
	if t3 := c.Task(3); t3.State != Open || t3.Owner != "" {
		t.Fatalf("task 3 = %+v", t3)
	}
	posts, _ := s.Posts(ctx, c, 0)
	var texts []string
	for _, p := range posts {
		texts = append(texts, p.Text)
	}
	if strings.Join(texts, "|") != TaskNotice("engineer", 2, "Write the API")+"|@pm task #1 is done: shipped." {
		t.Fatalf("posts = %q", texts)
	}
	if got := hub.Doc(appliedDoc(c.ID)); strings.Contains(got, "failed") {
		t.Fatalf("a retry was refused: %s", got)
	}
}

func TestDrainRefusesTaskOpsTheCrewForbids(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	s.AddTask(ctx, c.ID, "pm", "Taken", "engineer")
	rs := &Store{Core: lap}
	rs.Queue(ctx, c.ID, "lap", OpTaskClaim, TaskArgs{N: 1})
	rs.Queue(ctx, c.ID, "lap", OpTaskDone, TaskArgs{N: 1})
	rs.Queue(ctx, c.ID, "lap", OpTaskDrop, TaskArgs{N: 9})
	rs.Queue(ctx, c.ID, "lap", OpTaskAdd, TaskArgs{To: "engineer"})
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 4 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	got := hub.Doc(appliedDoc(c.ID))
	for _, want := range []string{"engineer has claimed task #1", "task #1 belongs to engineer", "no task #9", "a task needs a title"} {
		if !strings.Contains(got, want) {
			t.Fatalf("applied = %s; want %q", got, want)
		}
	}
	if c, _ = s.Load(ctx, c.ID); len(c.Tasks) != 1 || c.Tasks[0].Owner != "engineer" {
		t.Fatalf("tasks = %+v", c.Tasks)
	}
}

// crashOnce makes the first record of an applied op fail, as if the hub died between applying and recording.
func crashOnce(set *func(string) error, id string) { crashAt(set, id, 1) }

// crashAt makes the k-th record of an applied op fail.
func crashAt(set *func(string) error, id string, k int) {
	var mu sync.Mutex
	records := 0
	*set = func(name string) error {
		mu.Lock()
		defer mu.Unlock()
		if name != appliedDoc(id) {
			return nil
		}
		if records++; records == k {
			return errors.New("crash")
		}
		return nil
	}
}

func TestDrainAcksOnlyRecordedOps(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	s.Lease(ctx, c.ID, "engineer", "src/**", time.Hour)
	rs := &Store{Core: lap}
	rs.Queue(ctx, c.ID, "lap", OpCue, CueArgs{"@pm first"})
	rs.Queue(ctx, c.ID, "lap", OpLease, LeaseArgs{Glob: "src/**", TTL: "1h"})
	hub.Statuses["lap/t7"] = "idle"
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	crashAt(&hub.FailSet, c.ID, 2) // the cue is recorded; the refused lease is not
	if _, err := s.Drain(ctx, c, "lap", "lap"); err == nil {
		t.Fatal("drain survived the crash")
	}
	if o := lap.Doc(outboxDoc(c.ID, "lap")); !strings.Contains(o, "src/**") || strings.Contains(o, "first") {
		t.Fatalf("the unrecorded op was acknowledged: %s", o)
	}
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("retry = %d, %v", n, err)
	}
	if got := hub.Doc(appliedDoc(c.ID)); !strings.Contains(got, "engineer holds src/**") {
		t.Fatalf("applied = %s", got)
	}
	if got := hub.SentTo("lap/t7"); len(got) != 1 {
		t.Fatalf("lap was told %q", got)
	}
}

func TestRetriedClaimSurvivesALaterFinish(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	s.AddTask(ctx, c.ID, "pm", "Cart", "")
	(&Store{Core: lap}).Queue(ctx, c.ID, "lap", OpTaskClaim, TaskArgs{N: 1})
	hub.Statuses["lap/t7"] = "idle"
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	crashOnce(&hub.FailSet, c.ID)
	s.Drain(ctx, c, "lap", "lap")
	if _, _, err := s.FinishTask(ctx, c.ID, 1, "pm", "merged"); err != nil { // the lead, in the window
		t.Fatal(err)
	}
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("retry = %d, %v", n, err)
	}
	if got := hub.Doc(appliedDoc(c.ID)); strings.Contains(got, "failed") {
		t.Fatalf("the claim that succeeded was reported as failed: %s", got)
	}
	if got := hub.SentTo("lap/t7"); len(got) != 0 {
		t.Fatalf("lap was told %q", got)
	}
}

func TestRetriedDropKeepsALaterClaim(t *testing.T) {
	s, hub, c, lap := remoteCrew(t)
	ctx := context.Background()
	c, _ = s.Pass(ctx, c.ID, "pm", "lap")
	s.AddTask(ctx, c.ID, "pm", "Cart", "pm")
	(&Store{Core: lap}).Queue(ctx, c.ID, "lap", OpTaskDrop, TaskArgs{N: 1})
	fakeRemoteWait(t, hub, lap, 20*time.Millisecond)
	crashOnce(&hub.FailSet, c.ID)
	s.Drain(ctx, c, "lap", "lap")
	if _, err := s.ClaimTask(ctx, c.ID, 1, "engineer"); err != nil { // in the window
		t.Fatal(err)
	}
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 1 {
		t.Fatalf("retry = %d, %v", n, err)
	}
	if c, _ = s.Load(ctx, c.ID); c.Task(1).Owner != "engineer" || c.Task(1).State != Claimed {
		t.Fatalf("task = %+v", c.Task(1))
	}
}
