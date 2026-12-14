package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/crew"
)

func TestTaskGiveAndReopen(t *testing.T) {
	h := newHarness(t)
	h.crew() // pm leads at t1; engineer at t2 is idle
	h.ok("add", "qa", "--agent", "agy", "--mode", "readonly")
	h.ok("task", "add", "Write the release note")
	h.core.SetStatus("t1", "idle")

	// You give the open task to engineer: engineer and the lead hear of it.
	delete(h.env, "HC_TERMINAL_ID")
	if out := h.ok("task", "give", "1", "engineer"); out != "engineer has task #1: Write the release note\nPosted #1. Delivered to engineer, pm.\n" {
		t.Fatalf("give said %q", out)
	}
	if sent := h.core.SentTo("t2"); len(sent) != 1 || sent[0] != "[maestro #1 from you] @engineer @pm task #1 is engineer's now: Write the release note" {
		t.Fatalf("engineer got %q", sent)
	}
	// The lead moves it to qa; engineer, the old owner, is told too.
	h.env["HC_TERMINAL_ID"] = "t1"
	if out := h.ok("task", "give", "#1", "qa"); !strings.Contains(out, "qa has task #1") {
		t.Fatalf("give said %q", out)
	}
	posts := h.ok("read")
	if !strings.Contains(posts, "@qa @engineer task #1 is qa's now (was engineer's)") {
		t.Fatalf("posts:\n%s", posts)
	}
	// A plain member cannot give.
	h.env["HC_TERMINAL_ID"] = "t2"
	if _, errs, code := h.run("task", "give", "1", "engineer"); code != 1 || !strings.Contains(errs, "only the lead (pm) or you can give a task") {
		t.Fatalf("engineer gave: %d %s", code, errs)
	}

	delete(h.env, "HC_TERMINAL_ID") // qa has no terminal, so MAESTRO_MEMBER names it
	h.env["MAESTRO_MEMBER"] = "qa"
	h.ok("task", "done", "1", "--note", "written")
	// The reviewer reopens it with a reason.
	if out := h.ok("task", "reopen", "1", "--note", "the date is wrong"); !strings.HasPrefix(out, "Task #1 is qa's again: the date is wrong\n") {
		t.Fatalf("reopen said %q", out)
	}
	if posts := h.ok("read"); !strings.Contains(posts, "@pm task #1 reopened: the date is wrong") {
		t.Fatalf("posts:\n%s", posts)
	}
	if list := h.ok("task", "list"); !strings.Contains(list, "#1  claimed  qa  Write the release note (the date is wrong)") {
		t.Fatalf("list:\n%s", list)
	}
	for _, args := range [][]string{{"task", "give", "1"}, {"task", "reopen"}, {"task", "give", "x", "qa"}} {
		if _, errs, code := h.run(args...); code != 1 || !strings.Contains(errs, "task") {
			t.Errorf("%v: %d %s", args, code, errs)
		}
	}
}

func TestTaskGiveQueuedFromARemoteMember(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.ok("task", "add", "Docs")
	h.env["MAESTRO_OUTBOX"] = "1"
	h.env["MAESTRO_MEMBER"] = "engineer"
	if _, errs, code := h.run("task", "give", "1", "pm"); code != 1 || !strings.Contains(errs, "only the lead") {
		t.Fatalf("engineer queued a give: %d %s", code, errs)
	}
	h.env["MAESTRO_MEMBER"] = "pm"
	if out := h.ok("task", "give", "1", "engineer"); !strings.HasPrefix(out, "Queued #") {
		t.Fatalf("give said %q", out)
	}
	if _, errs, code := h.run("task", "reopen", "1"); code != 1 || !strings.Contains(errs, "not done") {
		t.Fatalf("reopen of a claimed task: %d %s", code, errs)
	}
}

// A task notice posted for you is not a reply: the lead's question stays under Needs you.
func TestTaskNoticeDoesNotAnswerTheLead(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.ok("cue", "@you may I merge the cart?")
	h.ok("task", "add", "Fix totals", "--to", "engineer")
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("task", "done", "1")
	delete(h.env, "HC_TERMINAL_ID")
	h.ok("task", "reopen", "1", "--note", "totals are off")
	h.ok("task", "give", "1", "pm")
	var snap crew.Snapshot
	if err := json.Unmarshal([]byte(h.ok("snapshot", "--json")), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.NeedsYou) != 1 || snap.NeedsYou[0].Seq != 1 {
		t.Fatalf("needs_you = %+v, want the lead's question #1", snap.NeedsYou)
	}
}

// The post that tells the new lead is baton's, so passing the lead to engineer leaves engineer's question open.
func TestPassDoesNotAnswerTheNewLead(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("cue", "@you shall I take over?")
	delete(h.env, "HC_TERMINAL_ID")
	h.ok("pass", "engineer")
	var snap crew.Snapshot
	if err := json.Unmarshal([]byte(h.ok("snapshot", "--json")), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.NeedsYou) != 1 || snap.NeedsYou[0].Seq != 1 {
		t.Fatalf("needs_you = %+v, want engineer's question #1", snap.NeedsYou)
	}
}
