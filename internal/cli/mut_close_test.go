package cli

import (
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
)

// A courier that is still live when the core refuses to kill it was not stopped, and close says so.
func TestCloseCleanupReportsACourierItCouldNotStop(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	h.core.AddTerminal("t7", map[string]string{"maestro.ensemble": id, "maestro.kind": "courier"})
	h.core.FailKill = func(term string) error { return &hc.Error{Message: "refused", Kind: "internal"} }
	out, errs, _ := h.run("close", "--cleanup")
	if strings.Contains(out, "Stopped courier t7.") || !strings.Contains(errs, "could not stop courier t7") {
		t.Fatalf("close --cleanup with a courier that would not stop said:\n%s\n%s", out, errs)
	}
}
