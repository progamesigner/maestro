package cli

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
)

func TestPlayerTabSpace(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.ensemble()
	if err := h.core.Label(t.Context(), "t1", map[string]string{"herdr.space": "sp1", "herdr.tab": "tb1"}); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		labels := h.core.Runs[len(h.core.Runs)-1].Spec.Labels
		if labels["herdr.space"] != want || labels["herdr.tab"] != "" {
			t.Errorf("want a new tab in %s, got %v", want, labels)
		}
	}
	h.ok("add", "writer", "--agent", "pi", "--spawn", "--no-hooks")
	check("sp1")
	h.ok("kill", "writer")
	h.ok("revive", "--space", "sp2", "--", "writer")
	check("sp2")
	h.ok("add", "--space", "sp3", "editor", "--agent", "pi", "--spawn", "--no-hooks")
	check("sp3")
}

func TestPanelConductorTabOnly(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.ok("init", "--space", "sp2", "--conductor", "pi", "--title", "Cart", "--goal", "Test", "--no-hooks")
	if len(h.core.Runs) != 2 {
		t.Fatalf("started %d terminals", len(h.core.Runs))
	}
	for _, run := range h.core.Runs {
		labels := run.Spec.Labels
		want := ""
		if labels["maestro.player"] == "conductor" {
			want = "sp2"
		}
		if labels["herdr.space"] != want || labels["herdr.tab"] != "" {
			t.Errorf("want space %q, got %v", want, labels)
		}
	}
}

type spaceCore struct {
	hc.Full
	records map[string]string
	calls   int
}

func (c *spaceCore) Get(_ context.Context, id string) (hc.Terminal, error) {
	c.calls++
	if c.calls > 8 {
		panic("unbounded parent lookup")
	}
	var term hc.Terminal
	err := json.Unmarshal([]byte(c.records[id]), &term)
	return term, err
}

func TestLaunchSpaceAncestors(t *testing.T) {
	for _, tc := range []struct{ parent, want string }{
		{"t2", "sp2"}, {"lab/t2", ""}, {"t1", ""}, {"missing", ""},
	} {
		t.Run(tc.parent, func(t *testing.T) {
			core := &spaceCore{records: map[string]string{
				"t1":     `{"parent":"` + tc.parent + `"}`,
				"t2":     `{"parent":"t3"}`,
				"t3":     `{"labels":{"herdr.space":"sp2"}}`,
				"lab/t2": `{"labels":{"herdr.space":"wrong"}}`,
			}}
			r := &runner{ctx: t.Context(), core: core}
			r.Getenv = func(string) string { return "t1" }
			if got := r.launchSpace(); got != tc.want {
				t.Errorf("got space %q, want %q", got, tc.want)
			}
		})
	}
}
