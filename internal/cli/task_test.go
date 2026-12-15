package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/ensemble"
)

func TestTaskCommands(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	if out := h.ok("task", "add", "Build", "the", "cart", "--to", "engineer"); out != "Task #1 added, claimed by engineer.\nPosted #1. Delivered to engineer.\n" {
		t.Fatalf("add said %q", out)
	}
	if sent := h.core.SentTo("t2"); len(sent) != 1 || sent[0] != `[maestro #1 from pm] @engineer task #1 is yours: Build the cart. When it is done, run baton task done 1 --note "what came of it".` {
		t.Fatalf("engineer got %q", sent)
	}
	h.ok("task", "add", "Write docs")

	h.env["HC_TERMINAL_ID"] = "t2"
	if _, errs, code := h.run("task", "drop", "2"); code != 1 || !strings.Contains(errs, "is open, not claimed") {
		t.Fatalf("drop open: %d %s", code, errs)
	}
	h.ok("task", "claim", "2")
	h.core.SetStatus("t1", "idle")
	if out := h.ok("task", "done", "1", "--note", "reducer merged"); out != "Task #1 is done.\nPosted #2. Delivered to pm.\n" {
		t.Fatalf("done said %q", out)
	}
	if sent := h.core.SentTo("t1"); len(sent) != 1 || sent[0] != "[maestro #2 from engineer] @pm task #1 is done: reducer merged." {
		t.Fatalf("conductor got %q", sent)
	}

	// Someone else's claimed task is off limits to a plain player.
	h.env["HC_TERMINAL_ID"] = "t1" // the conductor adds players
	h.ok("add", "qa", "--agent", "agy")
	h.env["MAESTRO_PLAYER"] = "qa"
	h.env["HC_TERMINAL_ID"] = "" // not engineer's terminal, which would contradict MAESTRO_PLAYER
	if _, errs, code := h.run("task", "done", "2"); code != 1 || !strings.Contains(errs, "task #2 belongs to engineer") {
		t.Fatalf("qa finished engineer's task: %d %s", code, errs)
	}
	delete(h.env, "MAESTRO_PLAYER")
	h.env["HC_TERMINAL_ID"] = "t1"
	if out := h.ok("task", "drop", "2"); out != "Task #2 is open again.\n" {
		t.Fatalf("conductor drop said %q", out)
	}
	// The conductor finishing a task posts nothing to itself.
	if out := h.ok("task", "done", "2"); out != "Task #2 is done.\n" {
		t.Fatalf("conductor done said %q", out)
	}

	list := h.ok("task", "list")
	for _, want := range []string{"#1  done", "engineer  Build the cart (reducer merged)", "#2  done", "pm        Write docs"} {
		if !strings.Contains(list, want) {
			t.Errorf("list lacks %q:\n%s", want, list)
		}
	}
	var tasks []ensemble.Task
	if err := json.Unmarshal([]byte(h.ok("task", "list", "--json")), &tasks); err != nil || len(tasks) != 2 || tasks[0].Note != "reducer merged" {
		t.Fatalf("list --json = %+v, %v", tasks, err)
	}
	if _, errs, code := h.run("task", "frob"); code != 1 || !strings.Contains(errs, "usage: baton task") {
		t.Fatalf("unknown subcommand: %d %s", code, errs)
	}
}

func TestTaskListEmptyJSON(t *testing.T) {
	h := newHarness(t)
	h.ensemble()
	if out := h.ok("task", "list", "--json"); out != "[]\n" {
		t.Fatalf("list --json = %q", out)
	}
}
