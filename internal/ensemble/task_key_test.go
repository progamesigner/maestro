package ensemble

import "testing"

func TestConcurrentImportsKeepOneTask(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := t.Context()
	add := func() Task {
		task, err := s.AddTaskWithOptions(ctx, c.ID, "pm", "Build", "", TaskOptions{Key: "board:cart"})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	core.BeforeSet = func(name string) {
		if name != ensembleDoc(c.ID) {
			return
		}
		core.BeforeSet = nil
		add()
	}
	first := add()
	if _, _, err := s.FinishTask(ctx, c.ID, first.ID, "pm", "green"); err != nil {
		t.Fatal(err)
	}
	if got := add(); got.ID != first.ID || got.State != Done || got.Note != "green" {
		t.Fatal(got)
	}
	got, err := s.Load(ctx, c.ID)
	if err != nil || len(got.Tasks) != 1 {
		t.Fatal(got, err)
	}
	budget := TaskBudget
	t.Cleanup(func() { TaskBudget = budget })
	TaskBudget = 1
	got.pruneDone(0)
	if got.Task(first.ID) == nil {
		t.Fatal("pruned the import key")
	}
}
