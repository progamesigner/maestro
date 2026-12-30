package cli

import (
	"strings"
	"testing"
)

func TestReviewRevisionLimit(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.ok("task", "add", "Build", "--accept", "cart passes")
	h.ok("review", "require", "1", "pm")
	h.ok("task", "give", "1", "engineer")
	h.ok("task", "add", "Ship", "--after", "1")
	refuse := func(args ...string) {
		t.Helper()
		if _, _, code := h.run(args...); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
	h.core.SetStatus("t1", "idle")
	for _, evidence := range []string{"first", "second"} {
		h.env["HC_TERMINAL_ID"] = "t2"
		out := h.ok("task", "done", "1", "--note", evidence)
		if strings.Contains(out, "is done") {
			t.Fatal(out)
		}
		sent := h.core.SentTo("t1")
		if len(sent) == 0 {
			t.Fatal("reviewer received nothing")
		}
		for _, want := range []string{"cart passes", evidence, "baton review approve 1", "baton review reject 1"} {
			if !strings.Contains(sent[len(sent)-1], want) {
				t.Fatal(sent)
			}
		}
		refuse("task", "drop", "1")
		refuse("task", "claim", "2")
		h.env["HC_TERMINAL_ID"] = "t1"
		refuse("review", "approve", "1")
		refuse("review", "reject", "1", "--note", " ")
		h.ok("review", "reject", "1", "--note", "fix totals")
	}
	if sent := h.core.SentTo("t2"); len(sent) != 2 || !strings.Contains(sent[1], "fix totals") {
		t.Fatal(sent)
	}
	refuse("review", "approve", "1", "--note", "late")
	refuse("task", "give", "1", "pm")
	h.env["HC_TERMINAL_ID"] = "t2"
	refuse("task", "done", "1", "--note", "third")
	refuse("task", "drop", "1")
	refuse("task", "claim", "2")
	h.env["HC_TERMINAL_ID"] = ""
	out := h.conforms(loadSchema(t), "#", "snapshot", "--json")
	for _, want := range []string{`"review_state":"escalated"`, `"rejections":2`, `"evidence":"second"`, "@you task #1"} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	h.ok("review", "approve", "1", "--note", "checked manually")
	h.ok("task", "claim", "2")
}

func TestReviewRetry(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.ok("task", "add", "Build", "--accept", "tests pass")
	h.ok("review", "require", "1", "pm")
	h.ok("task", "give", "1", "engineer")
	for range 2 {
		h.env["HC_TERMINAL_ID"] = "t2"
		h.ok("task", "done", "1", "--note", "proof")
		h.env["HC_TERMINAL_ID"] = "t1"
		if _, _, code := h.run("review", "approve", "1", "--submission", "old", "--note", "stale"); code == 0 {
			t.Fatal("stale decision")
		}
		h.ok("review", "reject", "1", "--note", "fix it")
	}
	if _, _, code := h.run("review", "retry", "1", "--note", "again"); code == 0 {
		t.Fatal("reviewer reset the limit")
	}
	h.env["HC_TERMINAL_ID"] = ""
	h.ok("review", "retry", "1", "--note", "try again")
	if sent := h.core.SentTo("t2"); len(sent) != 3 || !strings.Contains(sent[2], "try again") {
		t.Fatal(sent)
	}
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("task", "done", "1", "--note", "new proof")
	h.env["HC_TERMINAL_ID"] = "t1"
	h.ok("review", "reject", "1", "--note", "another fix")
	if out := h.ok("task", "list", "--json"); !strings.Contains(out, `"rejections":1`) || !strings.Contains(out, `"review_state":"revision"`) {
		t.Fatal(out)
	}
}

func TestReviewHumanOverride(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.env["HC_TERMINAL_ID"] = ""
	h.ok("task", "add", "Build", "--accept", "cart passes")
	h.ok("review", "require", "1", "pm")
	h.ok("task", "claim", "1")
	for range 2 {
		h.ok("task", "done", "1", "--note", "receipts")
		h.ok("review", "reject", "1", "--note", "needs work")
	}
	if out := h.ok("task", "list", "--json"); !strings.Contains(out, `"review_state":"escalated"`) {
		t.Fatal(out)
	}
	h.ok("review", "approve", "1", "--note", "verified manually")
	out := h.conforms(loadSchema(t), "#/$defs/tasks", "task", "list", "--json")
	for _, want := range []string{`"state":"done"`, `"review_by":"you"`, `"review_note":"verified manually"`, `"note":"receipts"`} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
}
