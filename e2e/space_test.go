//go:build e2e

package e2e

import (
	"encoding/json"
	"testing"
)

func TestAgentTabLabels(t *testing.T) {
	c, pm, _ := ensemble(t, "--no-courier")
	c.Hc("label", pm.Addr, "herdr.space=sp1", "herdr.tab=tb1")
	a := c.Spawn(pm.Addr, "writer", "pi", "idle", "--no-hooks")
	labels := c.Get(a.Addr).Labels
	if labels["herdr.space"] != "sp1" || labels["herdr.tab"] != "" {
		t.Fatalf("expected a new tab in sp1, got %v", labels)
	}
}

func TestAgentTabFromBackgroundTerminal(t *testing.T) {
	c := Start(t)
	root := c.Agent("root", "idle")
	c.Hc("label", root.Addr, "herdr.space=sp2", "herdr.tab=tb2")
	var child Terminal
	out := c.Hc("run", "--json", "--bg", "--parent", root.Addr, "sleep", "60")
	if err := json.Unmarshal([]byte(out), &child); err != nil || child.Address == "" {
		t.Fatalf("hc run: %q", out)
	}
	c.Do(child.Address, "init", "--title", "Cart", "--conduct-here", "--no-courier")
	a := c.Spawn(child.Address, "writer", "pi", "idle", "--no-hooks")
	labels := c.Get(a.Addr).Labels
	if labels["herdr.space"] != "sp2" || labels["herdr.tab"] != "" {
		t.Fatalf("expected a new tab in sp2, got %v", labels)
	}
}
