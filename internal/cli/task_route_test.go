package cli

import (
	"strings"
	"testing"
)

func TestTaskRoute(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	h.ok("task", "add", "Build", "--accept", "Tests pass")
	for _, args := range [][]string{{}, {"you"}, {"ghost"}, {""}, {"engineer", "--clear"}} {
		if _, _, code := h.run(append([]string{"task", "route", "1"}, args...)...); code == 0 {
			t.Fatalf("accepted %q", args)
		}
	}
	h.ok("task", "route", "1", "engineer")
	if out := h.ok("task", "list", "--json"); !strings.Contains(out, `"auto_to":"engineer"`) || strings.Contains(out, "dispatches") {
		t.Fatal(out)
	}
	h.ok("task", "route", "1", "--clear")
	if out := h.ok("task", "list", "--json"); strings.Contains(out, "auto_to") {
		t.Fatal(out)
	}
}
