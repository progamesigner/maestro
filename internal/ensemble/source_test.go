package ensemble

import (
	"reflect"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/tasksource"
)

func TestSourceSwitchAndRetry(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := t.Context()
	cfg := tasksource.Config{Kind: "json", Path: "plan.json", Profile: "one"}
	items := []tasksource.Item{
		{ID: "a", Title: " Build "},
		{ID: "b", Title: "Check", Parent: "a", Dependencies: []string{"a"}, Acceptance: []string{" green "}},
	}
	if n, err := c.PreviewSource(&cfg, items); n != 2 || err != nil || c.TaskSource != nil || c.NextTask != 0 || len(c.Tasks) != 0 ||
		items[1].Acceptance[0] != " green " {
		t.Fatal(n, err, c, items)
	}
	apply := func(config *tasksource.Config, items []tasksource.Item, want int) {
		t.Helper()
		if n, err := s.ApplySource(ctx, c.ID, "pm", config, items); n != want || err != nil {
			t.Fatal(n, err)
		}
	}
	core.BeforeSet = func(string) { core.BeforeSet = nil; apply(&cfg, items, 2) }
	apply(&cfg, items, 0)
	snap, err := s.Snapshot(ctx, core, SnapshotOptions{Ensemble: c.ID})
	if err != nil || !reflect.DeepEqual(snap.Ensemble.TaskSource, &cfg) || len(snap.Tasks) != 2 {
		t.Fatal(snap, err)
	}
	a, b := snap.Tasks[0], snap.Tasks[1]
	if a.Title != "Build" || !taskKey.MatchString(a.Key) || b.State != Open || b.Owner != "" || b.Parent != a.ID ||
		!reflect.DeepEqual(b.Dependencies, []int{a.ID}) || b.Acceptance[0] != "green" {
		t.Fatal(a, b)
	}
	if _, _, err := s.FinishTask(ctx, c.ID, a.ID, You, "passed"); err != nil {
		t.Fatal(err)
	}
	cfg.Profile = "two"
	apply(&cfg, items, 2)
	apply(nil, nil, 0)
	got, err := s.Load(ctx, c.ID)
	if err != nil || got.TaskSource != nil || len(got.Tasks) != 4 || got.Tasks[3].Parent != got.Tasks[2].ID {
		t.Fatal(got, err)
	}
	cfg.Profile = "one"
	apply(&cfg, items, 0)
	got, err = s.Load(ctx, c.ID)
	if err != nil || got.TaskSource.Profile != "one" || got.Task(a.ID).Note != "passed" || got.Task(a.ID).State != Done {
		t.Fatal(got, err)
	}
}

func TestSourceAtomicValidation(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := t.Context()
	cfg := &tasksource.Config{Kind: "json", Path: "plan.json"}
	first := tasksource.Item{ID: "a", Title: "Build"}
	writes := 0
	core.BeforeSet = func(string) { writes++ }
	if _, err := s.ApplySource(ctx, c.ID, "qa", cfg, nil); err == nil {
		t.Fatal("player changed source")
	}
	for _, bad := range []tasksource.Item{
		first,
		{ID: "b", Title: " "},
		{ID: "b", Title: strings.Repeat("x", MaxTaskTitle+1)},
		{ID: "b", Title: "Check", Acceptance: []string{strings.Repeat("x", MaxNote+1)}},
		{ID: "b", Title: "Check", Parent: "missing"},
		{ID: "b", Title: "Check", Dependencies: []string{"b"}},
	} {
		items := []tasksource.Item{first, bad}
		if n, err := c.PreviewSource(cfg, items); err == nil || n != 0 {
			t.Fatal(bad, n, err)
		}
		if n, err := s.ApplySource(ctx, c.ID, You, cfg, items); err == nil || n != 0 {
			t.Fatal(bad, n, err)
		}
		if _, err := s.InitWith(ctx, InitOptions{Title: "test", TaskSource: cfg, SourceItems: items}); err == nil {
			t.Fatal(bad)
		}
	}
	if writes != 0 {
		t.Fatal(writes)
	}
	created, err := s.InitWith(ctx, InitOptions{Title: "test", TaskSource: cfg, SourceItems: []tasksource.Item{first}})
	if err != nil || writes != 2 || len(created.Tasks) != 1 || !reflect.DeepEqual(created.TaskSource, cfg) {
		t.Fatal(created, writes, err)
	}
	if _, err := s.change(ctx, created.ID, func(e *Ensemble) error { e.Tasks[0].Title = "Edited"; return nil }); err != nil {
		t.Fatal(err)
	}
	before := writes
	if n, err := s.ApplySource(ctx, created.ID, You, cfg, []tasksource.Item{{ID: "b", Title: "Check"}, first}); err == nil || n != 0 || writes != before {
		t.Fatal(n, err, writes)
	}
}

func TestSourceLimits(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := t.Context()
	cfg := &tasksource.Config{Kind: "json", Path: "plan.json"}
	items := []tasksource.Item{{ID: "a", Title: "Build"}, {ID: "b", Title: "Check"}}
	budget, open := TaskBudget, MaxOpenTasks
	t.Cleanup(func() { TaskBudget, MaxOpenTasks = budget, open })
	MaxOpenTasks = 1
	if n, err := (&Ensemble{}).PreviewSource(cfg, items); n != 0 || err == nil {
		t.Fatal(n, err)
	}
	if n, err := s.ApplySource(ctx, c.ID, You, cfg, items); n != 0 || err == nil {
		t.Fatal(n, err)
	}
	MaxOpenTasks = open
	task, err := s.AddTask(ctx, c.ID, You, "Old", "")
	if err != nil {
		t.Fatal(err)
	}
	_, c, err = s.FinishTask(ctx, c.ID, task.ID, You, "evidence")
	if err != nil {
		t.Fatal(err)
	}
	TaskBudget = 1
	core.BeforeSet = func(string) { t.Fatal("wrote over budget") }
	if n, err := c.PreviewSource(cfg, items); n != 0 || err == nil || c.Tasks[0].Note != "evidence" || c.TaskSource != nil {
		t.Fatal(n, err, c)
	}
	if n, err := s.ApplySource(ctx, c.ID, You, cfg, items); n != 0 || err == nil {
		t.Fatal(n, err)
	}
}
