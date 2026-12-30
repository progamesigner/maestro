package cli

import (
	"strings"
	"testing"
)

func TestTaskGraph(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	for _, title := range []string{"Group", "Build", "Test"} {
		h.ok("task", "add", title)
	}
	for _, flags := range [][]string{{"--after", "4"}, {"--parent", "4"}, {"--parent", "0"}, {"--after", "-1"}, {"--accept", " "}, {"--after", "2", "--to", "engineer"}} {
		if _, _, code := h.run(append([]string{"task", "add", "Invalid"}, flags...)...); code == 0 {
			t.Fatalf("accepted %v", flags)
		}
	}
	h.ok("task", "add", "Ship", "--parent", "1", "--after", "2", "--after", "#3", "--accept", " green ", "--accept", "no\nerrors")
	s := loadSchema(t)
	for _, out := range []string{h.conforms(s, "#", "snapshot", "--json"), h.conforms(s, "#/$defs/tasks", "task", "list", "--json")} {
		for _, want := range []string{`"dependencies":[2,3]`, `"parent":1`, `"acceptance":["green","no errors"]`} {
			if strings.Count(out, want) != 1 {
				t.Fatalf("want %s once in %s", want, out)
			}
		}
	}
	h.ok("task", "done", "2")
	for _, args := range [][]string{{"claim", "4"}, {"give", "4", "engineer"}, {"done", "4"}} {
		if _, errs, code := h.run(append([]string{"task"}, args...)...); code != 1 || !strings.Contains(errs, "#3") {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	h.ok("task", "done", "3")
	if out := h.ok("task", "list"); !strings.Contains(out, "no errors") {
		t.Fatal(out)
	}
	h.ok("task", "give", "4", "engineer")
	if sent := h.core.SentTo("t2"); len(sent) != 1 || !strings.Contains(sent[0], "green") {
		t.Fatal(sent)
	}
	if _, _, code := h.run("task", "reopen", "2"); code == 0 {
		t.Fatal("reopened under a claimed task")
	}
	h.ok("task", "drop", "4")
	h.ok("task", "reopen", "2")
	if _, _, code := h.run("task", "claim", "4"); code == 0 {
		t.Fatal("claimed after prerequisite reopened")
	}
}
