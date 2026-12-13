package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// remoteHarness runs baton on machine lap, whose core holds a mirror of a crew on the hub.
func remoteHarness(t *testing.T) (*harness, *crew.Store, *hctest.Core, *crew.Crew) {
	t.Helper()
	ctx := context.Background()
	hub := hctest.New()
	h := newHarness(t)
	h.core = hub.AddMachine("lap")
	s := &crew.Store{Core: hub, Now: func() time.Time { return time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC) }}
	c, err := s.Init(ctx, "Checkout", "", "pm", &crew.Member{Name: "pm", Terminal: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if c, err = s.Add(ctx, c.ID, crew.Member{Name: "lap", Terminal: "lap/t7", Mode: crew.Worktree}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	hub.Statuses = map[string]string{"t1": "working", "lap/t7": "working"}
	h.env["MAESTRO_OUTBOX"] = "1"
	h.env["MAESTRO_MEMBER"] = "lap"
	h.env["HC_TERMINAL_ID"] = "t7"
	// The hub runs `baton outbox wait` on lap through exec; here it runs in the same harness.
	hub.ExecFunc = func(_ context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		if spec.On != "lap" || spec.Argv[0] != "baton" {
			t.Errorf("exec %+v", spec)
		}
		out, errs, code := h.run(append(spec.Argv[1:], "--timeout", "50ms")...)
		return hc.ExecResult{Code: code, Stdout: []byte(out), Stderr: []byte(errs)}, nil
	}
	return h, s, hub, c
}

func TestOutboxQueuesWritesForTheHub(t *testing.T) {
	h, s, hub, c := remoteHarness(t)
	ctx := context.Background()
	if out := h.ok("cue", "@pm the API is ready"); out != "Queued #1 for the hub.\n" {
		t.Fatalf("cue said %q", out)
	}
	if out := h.ok("tutti", "standup"); out != "Queued #2 for the hub.\n" {
		t.Fatalf("tutti said %q", out)
	}
	h.ok("lease", "api/**", "--ttl", "2h")
	if _, errs, code := h.run("cue", "@nobody hi"); code != 1 || !strings.Contains(errs, "@nobody is not in the crew") {
		t.Fatalf("bad recipient: exit %d, %s", code, errs)
	}
	if _, errs, code := h.run("add", "x", "--terminal", "t9"); code != 1 || !strings.Contains(errs, "on the hub") {
		t.Fatalf("add: exit %d, %s", code, errs)
	}
	if posts, _ := s.Posts(ctx, c, 0); len(posts) != 0 {
		t.Fatalf("the hub has posts before draining: %+v", posts)
	}
	if out := h.ok("read"); out != "" {
		t.Fatalf("the mirror changed before draining: %q", out)
	}

	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 3 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	out := h.ok("read")
	if !strings.Contains(out, "#1 from lap] @pm the API is ready") || !strings.Contains(out, "#2 from lap] @all standup") {
		t.Fatalf("lap reads %q", out)
	}
	if out := h.ok("status"); !strings.Contains(out, "api/**") {
		t.Fatalf("status on lap = %q", out)
	}
	if hub.Doc("maestro-"+c.ID+"-out-lap") != "" {
		t.Fatal("the outbox went to the hub's core")
	}
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 0 {
		t.Fatalf("idle drain = %d, %v", n, err)
	}
}

func TestOutboxNeedsAMemberName(t *testing.T) {
	h, _, _, _ := remoteHarness(t)
	delete(h.env, "MAESTRO_MEMBER")
	if _, errs, code := h.run("cue", "@pm hi"); code != 1 || !strings.Contains(errs, "MAESTRO_MEMBER") {
		t.Fatalf("exit %d, %s", code, errs)
	}
}

func TestOutboxPassOnlyFromTheLead(t *testing.T) {
	h, _, _, _ := remoteHarness(t)
	if _, errs, code := h.run("pass", "pm"); code != 1 || !strings.Contains(errs, "only the lead") {
		t.Fatalf("exit %d, %s", code, errs)
	}
}

func TestOutboxWaitPrintsOpsOrTimesOut(t *testing.T) {
	h, _, _, c := remoteHarness(t)
	if _, _, code := h.run("outbox", "wait", "--crew", c.ID, "--member", "lap", "--after", "0", "--timeout", "30ms"); code != 3 {
		t.Fatalf("empty wait exit %d, want 3", code)
	}
	h.ok("cue", "@pm one")
	h.ok("cue", "@pm two")
	out := h.ok("outbox", "wait", "--crew", c.ID, "--member", "lap", "--after", "1")
	if !strings.HasPrefix(out, `[{"n":2,"op":"cue","args":{"text":"@pm two"}`) {
		t.Fatalf("wait printed %s", out)
	}
	if _, errs, code := h.run("outbox", "wait", "--member", "lap"); code != 1 || !strings.Contains(errs, "--crew") {
		t.Fatalf("missing crew: exit %d, %s", code, errs)
	}
}

func TestWithoutOutboxWritesGoToTheCore(t *testing.T) {
	h, _, _, c := remoteHarness(t)
	delete(h.env, "MAESTRO_OUTBOX")
	if out := h.ok("cue", "@pm direct"); !strings.HasPrefix(out, "Posted #1.") {
		t.Fatalf("cue said %q", out)
	}
	if h.core.Doc("maestro-"+c.ID+"-out-lap") != "" {
		t.Fatal("queued without MAESTRO_OUTBOX")
	}
}

func TestOutboxRoutingDoesNotDependOnRegistrationOrder(t *testing.T) {
	h, _, _, _ := remoteHarness(t)
	local := commands["cue"]
	t.Cleanup(func() { commands["cue"] = local })
	commands["cue"] = func(*runner, []string) error { t.Fatal("the local cue ran in outbox mode"); return nil }
	if out := h.ok("cue", "@pm hi"); out != "Queued #1 for the hub.\n" {
		t.Fatalf("cue said %q", out)
	}
}

func TestOutboxQueuesTaskCommands(t *testing.T) {
	h, s, _, c := remoteHarness(t)
	ctx := context.Background()
	if _, err := s.AddTask(ctx, c.ID, "pm", "Test the cart", ""); err != nil {
		t.Fatal(err)
	}
	s.Mirror(ctx, c, "lap")
	if out := h.ok("task", "add", "Write", "the", "API", "--to", "pm"); out != "Queued #1 for the hub.\n" {
		t.Fatalf("task add said %q", out)
	}
	h.ok("task", "claim", "1")
	h.ok("task", "done", "#1", "--note", "green")
	if _, errs, code := h.run("task", "claim", "9"); code != 1 || !strings.Contains(errs, "no task #9") {
		t.Fatalf("claim 9: exit %d, %s", code, errs)
	}
	if _, errs, code := h.run("task", "done"); code != 1 || !strings.Contains(errs, "usage") {
		t.Fatalf("done without N: exit %d, %s", code, errs)
	}
	if out := h.ok("task", "list"); strings.Contains(out, "Write the API") {
		t.Fatalf("the mirror changed before draining: %q", out)
	}
	if n, err := s.Drain(ctx, c, "lap", "lap"); err != nil || n != 3 {
		t.Fatalf("drain = %d, %v", n, err)
	}
	out := h.ok("task", "list")
	if !strings.Contains(out, "#2  claimed  pm   Write the API") || !strings.Contains(out, "#1  done     lap  Test the cart (green)") {
		t.Fatalf("lap lists %q", out)
	}
}

func TestOutboxTaskCommandsRefuseWhatTheLocalOnesRefuse(t *testing.T) {
	h, s, _, c := remoteHarness(t)
	ctx := context.Background()
	s.AddTask(ctx, c.ID, "pm", "Shipped", "lap")
	s.FinishTask(ctx, c.ID, 1, "lap", "")
	s.AddTask(ctx, c.ID, "pm", "Open one", "")
	s.Mirror(ctx, c, "lap")
	if _, errs, code := h.run("task", "done", "1"); code != 1 || !strings.Contains(errs, "task #1 is already done") {
		t.Fatalf("done on a done task: exit %d, %s", code, errs)
	}
	if _, errs, code := h.run("task", "drop", "2"); code != 1 || !strings.Contains(errs, "task #2 is open, not claimed") {
		t.Fatalf("drop on an open task: exit %d, %s", code, errs)
	}
	if o := h.core.Doc("maestro-" + c.ID + "-out-lap"); o != "" {
		t.Fatalf("queued anyway: %s", o)
	}
}

func TestOutboxLeaseRefusesAReadonlyMemberAtOnce(t *testing.T) {
	h, s, _, c := remoteHarness(t)
	ctx := context.Background()
	c, err := s.Add(ctx, c.ID, crew.Member{Name: "rlap", Terminal: "lap/t8", Mode: crew.Readonly})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mirror(ctx, c, "lap"); err != nil {
		t.Fatal(err)
	}
	h.env["MAESTRO_MEMBER"] = "rlap"
	if _, errs, code := h.run("lease", "docs/**"); code != 1 || !strings.Contains(errs, "rlap works in readonly mode") {
		t.Fatalf("exit %d, %s", code, errs)
	}
	if o := h.core.Doc("maestro-" + c.ID + "-out-rlap"); o != "" {
		t.Fatalf("queued %s", o)
	}
}
