package ensemble

import (
	"strings"
	"testing"
	"time"
)

func TestReviewGate(t *testing.T) {
	s, core, c := newEnsemble(t)
	ctx := t.Context()
	id := c.ID
	if _, err := s.AddTaskWithOptions(ctx, id, "pm", "Build", "", TaskOptions{Acceptance: []string{"cart passes"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskWithOptions(ctx, id, "pm", "Ship", "", TaskOptions{Dependencies: []int{1}}); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]string{{"engineer", "qa"}, {"pm", "ghost"}, {"pm", You}} {
		if _, err := s.RequireReview(ctx, id, 1, p[0], p[1]); err == nil {
			t.Fatal(p)
		}
	}
	if _, err := s.RequireReview(ctx, id, 1, "pm", "qa"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimTask(ctx, id, 1, "qa"); err == nil {
		t.Fatal("reviewer claimed work")
	}
	if _, _, _, err := s.GiveTask(ctx, id, 1, "pm", "qa"); err == nil {
		t.Fatal("gave work to reviewer")
	}
	if _, err := s.ClaimTask(ctx, id, 1, "engineer"); err != nil {
		t.Fatal(err)
	}
	for _, note := range []string{"  ", strings.Repeat("x", MaxNote+1)} {
		if _, _, err := s.FinishTask(ctx, id, 1, "engineer", note); err == nil {
			t.Fatal("accepted invalid evidence")
		}
	}
	submit := func(note string) *Ensemble {
		t.Helper()
		task, c, err := s.FinishTask(ctx, id, 1, "engineer", note)
		if err != nil || task.State != Claimed || task.ReviewState != "pending" || task.Evidence != note {
			t.Fatalf("%+v %v", task, err)
		}
		return c
	}
	pending := submit("first")
	if token := pending.Task(1).Submission; len(token) != 16 || strings.Trim(token, "0123456789abcdef") != "" {
		t.Fatalf("invalid submission ID %q", token)
	}
	if _, _, err := s.FinishTask(ctx, id, 1, "engineer", "replacement"); err == nil {
		t.Fatal("replaced pending evidence")
	}
	if _, err := s.ClaimTask(ctx, id, 2, "pm"); err == nil {
		t.Fatal("downstream claimed early")
	}
	for _, by := range []string{"pm", "engineer"} {
		if _, _, err := s.DecideReview(ctx, id, 1, by, "approve", "yes", pending.Task(1).Submission); err == nil {
			t.Fatal(by)
		}
	}
	core.BeforeSet = func(name string) {
		if name != ensembleDoc(id) {
			return
		}
		core.BeforeSet = nil
		if _, _, err := s.DecideReview(ctx, id, 1, "qa", "reject", "retry", pending.Task(1).Submission); err != nil {
			t.Fatal(err)
		}
		submit("second")
	}
	if _, _, err := s.DecideReview(ctx, id, 1, "qa", "approve", "first", pending.Task(1).Submission); err == nil {
		t.Fatal("stale approval won")
	}
	if _, err := s.PostReview(ctx, pending, *pending.Task(1), ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load(ctx, id)
	if err != nil || !got.Task(1).ReviewDue {
		t.Fatalf("lost second cue: %v %v", got, err)
	}
	if _, _, err := s.DecideReview(ctx, id, 1, "qa", "approve", "checked", got.Task(1).Submission); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ReopenTask(ctx, id, 1, "pm", "again"); err != nil {
		t.Fatal(err)
	}
	again := submit("third")
	if again.Task(1).Rejections != 0 {
		t.Fatal("reopened with old rejection count")
	}
}

func TestReviewCourierRecovery(t *testing.T) {
	s, core, c := routed(t)
	ctx := t.Context()
	if _, err := s.RequireReview(ctx, c.ID, 1, You, "engineer"); err == nil {
		t.Fatal("route assigned to reviewer")
	}
	if _, err := s.RequireReview(ctx, c.ID, 1, You, "qa"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove(ctx, c.ID, "qa"); err == nil {
		t.Fatal("removed reviewer")
	}
	sweepCourier(t, s, core, c)
	task, submitted, err := s.FinishTask(ctx, c.ID, 1, "engineer", "passed")
	if err != nil || len(submitted.Dispatches) != 0 {
		t.Fatalf("pending route %v %v", submitted, err)
	}
	if _, err := s.Remove(ctx, c.ID, "engineer"); err == nil {
		t.Fatal("removed pending owner")
	}
	s.Now = func() time.Time { return t0.Add(time.Minute) }
	sweepCourier(t, s, core, submitted)
	sweepCourier(t, s, core, submitted)
	posts, err := s.Posts(ctx, submitted, 0)
	if err != nil || len(posts) != 1 || !posts[0].Addressed("qa") || !strings.Contains(posts[0].Text, "--submission "+task.Submission) {
		t.Fatalf("%v %v", posts, err)
	}
}
