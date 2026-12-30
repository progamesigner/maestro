package cli

import (
	"strings"
	"testing"
)

func TestTaskKey(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	add := []string{"task", "add", "Plan", "--key", "board:abc", "--accept", "Tests pass"}
	h.ok(add...)
	h.ok("task", "give", "1", "engineer")
	h.ok(add...)
	for _, args := range [][]string{{"--key", ""}, {"--key", "board:abc"}, {"--key", "bad key"}, {"--key", strings.Repeat("k", 129)}, {"--key", "x", "--to", "engineer"}, {"--key", "x", "--key", "y"}} {
		if _, _, code := h.run(append([]string{"task", "add", "Other"}, args...)...); code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
	out := h.conforms(loadSchema(t), "#/$defs/tasks", "task", "list", "--json")
	if strings.Count(out, `"id":`) != 1 || !strings.Contains(out, `"key":"board:abc"`) || len(h.core.SentTo("t2")) != 1 {
		t.Fatal(out)
	}
}
