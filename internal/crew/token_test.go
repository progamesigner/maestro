package crew

import (
	"context"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
)

func TestTokenFollowsStatusDetailsAndTheIndex(t *testing.T) {
	s, core, c, _ := snapshotCrew(t)
	ctx := context.Background()
	token := func() string {
		t.Helper()
		got, err := s.Token(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	ten, forty := 10, 40
	prev := token()
	for _, step := range []struct {
		name   string
		change func()
	}{
		{"msg only", func() { core.Report("t1", hc.AgentStatus{State: "working", Msg: "reading"}, t0) }},
		{"progress only", func() { core.Report("t1", hc.AgentStatus{State: "working", Msg: "reading", Progress: &ten}, t0) }},
		{"progress value", func() { core.Report("t1", hc.AgentStatus{State: "working", Msg: "reading", Progress: &forty}, t0) }},
		{"kind only", func() { core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "permission"}, t0) }},
		{"blocked on something else", func() { core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "question"}, t0) }},
		{"another crew starts", func() { s.Init(ctx, "Second", "", You, nil) }},
		{"a terminal ends", func() { core.Kill(ctx, "t2") }},
	} {
		step.change()
		next := token()
		if next == prev {
			t.Errorf("%s: token stayed %s", step.name, next)
		}
		prev = next
	}
	if token() != prev {
		t.Error("token changed with nothing changing")
	}
}
