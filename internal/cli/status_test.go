package cli

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/progamesigner/maestro/internal/ensemble"
)

func TestStatusShowsTasksAndUndeliveredLikeTheSnapshot(t *testing.T) {
	h := newHarness(t)
	h.ensemble() // pm working at t1, engineer idle at t2
	h.env["HC_TERMINAL_ID"] = ""
	h.ok("cue", "@pm first")
	h.ok("cue", "@pm second")
	h.ok("tutti", "standup") // reaches engineer now; pm is still working
	h.ok("task", "add", "Cart", "--to", "engineer")
	st := h.ok("status")
	for _, re := range []string{`(?m)^  pm .* working +- +3 undelivered  <- conductor$`, `(?m)^  engineer .* idle +task #1 +-$`} {
		if !regexp.MustCompile(re).MatchString(st) {
			t.Errorf("status lacks %s:\n%s", re, st)
		}
	}
	var snap ensemble.Snapshot
	if err := json.Unmarshal([]byte(h.ok("snapshot", "--json")), &snap); err != nil {
		t.Fatal(err)
	}
	for _, m := range snap.Players {
		task := 0
		if m.Task != nil {
			task = *m.Task
		}
		want := map[string][2]int{"pm": {0, 3}, "engineer": {1, 0}}[m.Name]
		if task != want[0] || m.Undelivered != want[1] {
			t.Errorf("snapshot %s: task %d, undelivered %d; status shows %v", m.Name, task, m.Undelivered, want)
		}
	}
}
