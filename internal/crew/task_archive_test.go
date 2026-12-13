package crew

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// finishMany adds n tasks for the engineer and finishes them one a minute; every tenth stays claimed.
func finishMany(t *testing.T, s *Store, c *Crew, n int) {
	t.Helper()
	ctx := context.Background()
	at := t0
	s.Now = func() time.Time { return at }
	for i := 1; i <= n; i++ {
		at = at.Add(time.Minute)
		tk, err := s.AddTask(ctx, c.ID, "pm", fmt.Sprintf("task %d", i), "engineer")
		if err != nil {
			t.Fatal(err)
		}
		if i%10 == 0 {
			continue
		}
		if _, _, err := s.FinishTask(ctx, c.ID, tk.ID, "engineer", fmt.Sprintf("note %d", i)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFinishedTasksMoveToTheArchive(t *testing.T) {
	s, core, c := newCrew(t)
	ctx := context.Background()
	finishMany(t, s, c, 500)
	c, _ = s.Load(ctx, c.ID)

	done := 0
	for _, tk := range c.Tasks {
		if tk.State == Done {
			done++
		}
	}
	if done < KeepDone || done > 2*KeepDone {
		t.Errorf("the crew document keeps %d finished tasks, want %d to %d", done, KeepDone, 2*KeepDone)
	}
	if len(c.Tasks)-done != 50 {
		t.Errorf("the crew document keeps %d unfinished tasks, want all 50", len(c.Tasks)-done)
	}
	if c.Archived+len(c.Tasks) != 500 {
		t.Errorf("archived %d + kept %d, want 500", c.Archived, len(c.Tasks))
	}
	// The kept finished tasks are the newest: every archived one is older.
	oldestKept := 500
	for _, tk := range c.Tasks {
		if tk.State == Done {
			oldestKept = min(oldestKept, tk.ID)
		}
	}
	for n := 1; n <= c.TaskArchive; n++ {
		a, _, _ := get[taskArchive](ctx, core, taskArchiveDoc(c.ID, n))
		for _, tk := range a.Tasks {
			if tk.ID > oldestKept {
				t.Errorf("archived #%d but kept the older #%d", tk.ID, oldestKept)
			}
		}
	}

	all, err := s.AllTasks(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 500 {
		t.Fatalf("AllTasks has %d tasks, want 500", len(all))
	}
	for i, tk := range all {
		wantState, wantNote := Done, fmt.Sprintf("note %d", i+1)
		if (i+1)%10 == 0 {
			wantState, wantNote = Claimed, ""
		}
		if tk.ID != i+1 || tk.State != wantState || tk.Note != wantNote {
			t.Fatalf("task %d = %+v", i+1, tk)
		}
	}

	// An archived task is still known to be done.
	if _, err := s.ClaimTask(ctx, c.ID, 1, "qa"); err == nil || !strings.Contains(err.Error(), "task #1 is already done") {
		t.Errorf("claiming an archived task: %v", err)
	}
	if _, err := c.CheckTask("engineer", OpTaskDone, TaskArgs{N: 1}); err == nil || !strings.Contains(err.Error(), "already done") {
		t.Errorf("a remote done of an archived task: %v", err)
	}
	if _, err := s.ClaimTask(ctx, c.ID, 501, "qa"); err == nil || !strings.Contains(err.Error(), "no task #501") {
		t.Errorf("claiming a task never added: %v", err)
	}

	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Crew: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	if snap.TasksArchived != c.Archived || len(snap.Tasks) != len(c.Tasks) {
		t.Errorf("snapshot shows %d tasks and %d archived", len(snap.Tasks), snap.TasksArchived)
	}
}

// A crash after the archive write but before the crew document dropped the tasks leaves them in both places.
func TestAllTasksPrefersTheCrewDocument(t *testing.T) {
	s, core, c := newCrew(t)
	ctx := context.Background()
	tk, _ := s.AddTask(ctx, c.ID, "pm", "cart", "engineer")
	s.FinishTask(ctx, c.ID, tk.ID, "engineer", "merged")
	stale := tk
	stale.Note = "stale copy"
	if _, err := core.DocSet(ctx, taskArchiveDoc(c.ID, 1), taskArchive{Tasks: []Task{stale}}, 0); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Load(ctx, c.ID)
	all, err := s.AllTasks(ctx, c)
	if err != nil || len(all) != 1 || all[0].Note != "merged" {
		t.Fatalf("AllTasks = %+v, %v", all, err)
	}
}

func TestMirrorCopiesTheTaskArchive(t *testing.T) {
	s, _, c, lap := remoteCrew(t)
	ctx := context.Background()
	finishMany(t, s, c, 2*archiveMaxTasks)
	c, _ = s.Load(ctx, c.ID)
	if c.TaskArchive != 2 {
		t.Fatalf("task archive ends at %d, want 2", c.TaskArchive)
	}
	sets := countSets(lap)
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	if got := sets(); got[taskArchiveDoc(c.ID, 1)] != 1 || got[taskArchiveDoc(c.ID, 2)] != 1 {
		t.Fatalf("first mirror wrote %v", got)
	}
	remote := &Store{Core: lap}
	all, err := remote.AllTasks(ctx, c)
	if err != nil || len(all) != 2*archiveMaxTasks {
		t.Fatalf("the machine has %d tasks, %v", len(all), err)
	}
	finishMany(t, s, c, 2*KeepDone)
	c, _ = s.Load(ctx, c.ID)
	s.Mirror(ctx, c, "lap")
	if got := sets(); got[taskArchiveDoc(c.ID, 1)] != 0 || got[taskArchiveDoc(c.ID, 2)] != 1 {
		t.Fatalf("the second mirror wrote %v", got)
	}
}
