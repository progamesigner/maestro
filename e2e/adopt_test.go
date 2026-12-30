//go:build e2e

package e2e

import (
	"encoding/json"
	"testing"
)

func TestAdoptConductor(t *testing.T) {
	c := Start(t)
	a := c.Agent("already", "idle app=codex")
	c.Do("", "init", "--title", "Review", "--conduct-terminal", a.Addr, "--no-courier")
	if got := c.Get(a.Addr); got.Labels["maestro.player"] != "conductor" || got.Labels["maestro.ensemble"] == "" || got.StatusWord() != "idle" {
		t.Fatalf("adopted: %+v", got)
	}
	var snap struct{ Me string }
	if err := json.Unmarshal([]byte(c.Do(a.Addr, "snapshot", "--json")), &snap); err != nil || snap.Me != "conductor" {
		t.Fatalf("terminal resolved as %q: %v", snap.Me, err)
	}
	c.Do("", "close", "--stop", "--yes")
	if got := c.Get(a.Addr); got.State != "live" || got.Labels["maestro.player"] != "" || got.Labels["maestro.ensemble"] != "" {
		t.Fatalf("released: %+v", got)
	}
}
