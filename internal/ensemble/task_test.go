package ensemble

import (
	"context"
	"strings"
	"testing"
)

func TestTaskLifecycle(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	a, err := s.AddTask(ctx, c.ID, "pm", "Build the cart", "")
	if err != nil || a.ID != 1 || a.State != Open || a.Owner != "" {
		t.Fatalf("add = %+v, %v", a, err)
	}
	b, _ := s.AddTask(ctx, c.ID, "pm", "Test the cart", "qa")
	if b.ID != 2 || b.State != Claimed || b.Owner != "qa" {
		t.Fatalf("add --to = %+v", b)
	}
	if got, err := s.ClaimTask(ctx, c.ID, 1, "engineer"); err != nil || got.Owner != "engineer" {
		t.Fatalf("claim = %+v, %v", got, err)
	}
	if got, err := s.ClaimTask(ctx, c.ID, 1, "engineer"); err != nil || got.Owner != "engineer" {
		t.Fatalf("claim again = %+v, %v", got, err)
	}
	if got, err := s.DropTask(ctx, c.ID, 1, "engineer"); err != nil || got.State != Open || got.Owner != "" {
		t.Fatalf("drop = %+v, %v", got, err)
	}
	got, ensemble, err := s.FinishTask(ctx, c.ID, 2, "qa", " all green ")
	if err != nil || got.State != Done || got.Note != "all green" || ensemble.Conductor != "pm" {
		t.Fatalf("done = %+v, %v", got, err)
	}
	// Numbers are never reused, even when the list is rewritten.
	n, _ := s.AddTask(ctx, c.ID, You, "Ship it", "")
	c, _ = s.Load(ctx, c.ID)
	if n.ID != 3 || c.NextTask != 3 || len(c.Tasks) != 3 {
		t.Fatalf("third task %+v, ensemble next %d, %d tasks", n, c.NextTask, len(c.Tasks))
	}
}

func TestTaskPermissions(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, op, who, want string
	}{
		{"owner finishes", "done", "engineer", ""},
		{"conductor finishes", "done", "pm", ""},
		{"you finish", "done", You, ""},
		{"another player cannot finish", "done", "qa", "task #1 belongs to engineer"},
		{"owner drops", "drop", "engineer", ""},
		{"conductor drops", "drop", "pm", ""},
		{"you drop", "drop", You, ""},
		{"another player cannot drop", "drop", "qa", "task #1 belongs to engineer"},
		{"another player cannot claim", "claim", "qa", "engineer has claimed task #1"},
		{"a stranger cannot claim", "claim", "ghost", "ghost is not in the ensemble"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, c := newEnsemble(t)
			if _, err := s.AddTask(ctx, c.ID, "pm", "Build the cart", "engineer"); err != nil {
				t.Fatal(err)
			}
			var err error
			switch tc.op {
			case "done":
				_, _, err = s.FinishTask(ctx, c.ID, 1, tc.who, "")
			case "drop":
				_, err = s.DropTask(ctx, c.ID, 1, tc.who)
			case "claim":
				_, err = s.ClaimTask(ctx, c.ID, 1, tc.who)
			}
			if tc.want == "" && err != nil {
				t.Fatalf("err = %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			c, _ = s.Load(ctx, c.ID)
			if tc.want != "" && (c.Tasks[0].State != Claimed || c.Tasks[0].Owner != "engineer") {
				t.Fatalf("a refused change still wrote %+v", c.Tasks[0])
			}
		})
	}
}

func TestTaskErrors(t *testing.T) {
	s, _, c := newEnsemble(t)
	ctx := context.Background()
	if _, err := s.AddTask(ctx, c.ID, "pm", "  ", ""); err == nil {
		t.Error("added a task without a title")
	}
	if _, err := s.AddTask(ctx, c.ID, "pm", "x", "ghost"); err == nil || !strings.Contains(err.Error(), "ghost is not in the ensemble") {
		t.Errorf("--to ghost: %v", err)
	}
	if _, err := s.ClaimTask(ctx, c.ID, 9, "pm"); err == nil || !strings.Contains(err.Error(), "no task #9") {
		t.Errorf("claim 9: %v", err)
	}
	s.AddTask(ctx, c.ID, "pm", "x", "")
	if _, err := s.DropTask(ctx, c.ID, 1, "pm"); err == nil || !strings.Contains(err.Error(), "is open, not claimed") {
		t.Errorf("drop open: %v", err)
	}
	// Anyone may finish an open task; it becomes theirs.
	got, _, err := s.FinishTask(ctx, c.ID, 1, "qa", "")
	if err != nil || got.Owner != "qa" {
		t.Fatalf("finish open = %+v, %v", got, err)
	}
	if _, _, err := s.FinishTask(ctx, c.ID, 1, "qa", ""); err == nil || !strings.Contains(err.Error(), "already done") {
		t.Errorf("finish twice: %v", err)
	}
	if _, err := s.ClaimTask(ctx, c.ID, 1, "pm"); err == nil || !strings.Contains(err.Error(), "already done") {
		t.Errorf("claim done: %v", err)
	}
}
