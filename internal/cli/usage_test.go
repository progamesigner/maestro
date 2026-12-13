package cli

import (
	"strings"
	"testing"
)

func TestHelpListsEveryCommandAndStartsWithAnExample(t *testing.T) {
	h := newHarness(t)
	out := h.ok("help")
	if !strings.Contains(out, "Start here:\n  baton init --shape trio --title") {
		t.Fatalf("help does not start with an example:\n%s", out)
	}
	for name := range commands {
		if !strings.Contains(out, "baton "+name+" ") && !strings.Contains(out, "baton "+name+"\n") {
			t.Errorf("help does not list baton %s", name)
		}
	}
	if _, errs, code := h.run("status"); code != 1 || !strings.Contains(errs, `baton init --shape trio --title "T" --goal "G"`) {
		t.Fatalf("status with no crew: exit %d, %s", code, errs)
	}
}
