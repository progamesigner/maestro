package ensemble

import (
	"strings"
	"testing"
)

func TestTaskClaimRetriesAfterReopen(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := t.Context()
	if _, err := s.AddTask(ctx, c.ID, "pm", "Build", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.FinishTask(ctx, c.ID, 1, "pm", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskWithOptions(ctx, c.ID, "pm", "Test", "", TaskOptions{Dependencies: []int{1}}); err != nil {
		t.Fatal(err)
	}
	core.BeforeSet = func(name string) {
		if name != ensembleDoc(c.ID) {
			return
		}
		core.BeforeSet = nil
		if _, _, err := s.ReopenTask(ctx, c.ID, 1, "pm", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ClaimTask(ctx, c.ID, 2, "engineer"); err == nil || !strings.Contains(err.Error(), "#1") {
		t.Fatalf("claim racing reopen: %v", err)
	}
	got, err := s.Load(ctx, c.ID)
	if err != nil || got.Task(2).State != Open {
		t.Fatalf("after retry: %v, %v", got, err)
	}
}

func TestTaskGraphBudget(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := t.Context()
	budget := TaskBudget
	t.Cleanup(func() { TaskBudget = budget })
	add := func(title string, opts TaskOptions) int {
		t.Helper()
		task, err := s.AddTaskWithOptions(ctx, c.ID, "pm", title, "", opts)
		if err != nil {
			t.Fatal(err)
		}
		return task.ID
	}
	finish := func(id int) {
		t.Helper()
		if _, _, err := s.FinishTask(ctx, c.ID, id, "pm", strings.Repeat("x", MaxNote)); err != nil {
			t.Fatal(err)
		}
	}
	group := add("Group", TaskOptions{})
	build := add("Build", TaskOptions{})
	test := add("Test", TaskOptions{Parent: group, Dependencies: []int{build}})
	ship := add("Ship", TaskOptions{Dependencies: []int{test}})
	TaskBudget = len(core.Doc(ensembleDoc(c.ID))) + 32
	finish(group)
	finish(build)
	if _, err := s.ClaimTask(ctx, c.ID, test, "pm"); err != nil {
		t.Fatal(err)
	}
	finish(test)
	if _, _, err := s.ReopenTask(ctx, c.ID, build, "pm", ""); err == nil {
		t.Fatal("reopened under a done dependent")
	}
	if _, _, _, err := s.GiveTask(ctx, c.ID, ship, "pm", "pm"); err != nil {
		t.Fatal(err)
	}
	finish(ship)
	if _, err := s.AddTaskWithOptions(ctx, c.ID, "pm", "Follow-up", "", TaskOptions{Dependencies: []int{ship}}); err == nil {
		t.Fatal("extended a pinned chain past the budget")
	}
	next := add("Next", TaskOptions{})
	if next != ship+1 || len(core.Doc(ensembleDoc(c.ID))) > TaskBudget {
		t.Fatalf("failed to reclaim finished chain, next ID %d", next)
	}
}

func TestTaskPinnedNotesLeaveRoomForProgress(t *testing.T) {
	smallTaskCaps(t)
	s, _, c := newEnsemble(t)
	ctx := t.Context()
	var deps []int
	for range 10 {
		task, err := s.AddTask(ctx, c.ID, "pm", "Build", "")
		if err != nil {
			t.Fatal(err)
		}
		deps = append(deps, task.ID)
	}
	ship, err := s.AddTaskWithOptions(ctx, c.ID, "pm", "Ship", "", TaskOptions{Dependencies: deps})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range deps[:9] {
		if _, _, err := s.FinishTask(ctx, c.ID, id, "pm", strings.Repeat("<", MaxNote)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.FinishTask(ctx, c.ID, 10, "pm", strings.Repeat("<", MaxNote)); err == nil || !strings.Contains(err.Error(), "shorter note") {
		t.Fatalf("excess note: %v", err)
	}
	if _, _, err := s.FinishTask(ctx, c.ID, 10, "pm", "see post #1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(ctx, c.ID, ship.ID, "pm"); err != nil {
		t.Fatal(err)
	}
}
