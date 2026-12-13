package cli

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/crew"
)

func TestTaskListAllShowsArchivedTasks(t *testing.T) {
	h := newHarness(t)
	h.crew()
	n := 2*crew.KeepDone + 5
	for i := 1; i <= n; i++ {
		h.ok("task", "add", "task", strconv.Itoa(i))
		h.ok("task", "done", strconv.Itoa(i))
	}
	list := h.ok("task", "list")
	if strings.Contains(list, "#1 ") || !strings.Contains(list, "older finished tasks: baton task list --all") {
		t.Errorf("list:\n%s", list)
	}
	if all := h.ok("task", "list", "--all"); !strings.Contains(all, "#1 ") || strings.Contains(all, "--all") {
		t.Errorf("list --all:\n%s", all)
	}
	var tasks []crew.Task
	if err := json.Unmarshal([]byte(h.ok("task", "list", "--all", "--json")), &tasks); err != nil || len(tasks) != n {
		t.Fatalf("list --all --json has %d tasks, %v", len(tasks), err)
	}
	if _, errs, code := h.run("task", "claim", "1"); code != 1 || !strings.Contains(errs, "task #1 is already done") {
		t.Errorf("claim an archived task: %d %s", code, errs)
	}
	if out := h.ok("snapshot"); !strings.Contains(out, "Tasks: 0 not done of "+strconv.Itoa(n)+".") {
		t.Errorf("snapshot:\n%s", out)
	}
}
