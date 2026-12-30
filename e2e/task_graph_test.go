//go:build e2e

package e2e

import "testing"

func TestTaskDependencies(t *testing.T) {
	c, pm, eng := ensemble(t, "--no-courier")
	c.Do(pm.Addr, "task", "add", "Build")
	c.Do(pm.Addr, "task", "add", "Test", "--after", "1", "--accept", "Cart totals match")
	if out, err := c.Try(eng.Addr, "task", "claim", "2"); err == nil {
		t.Fatalf("claimed before build: %s", out)
	} else {
		mustContain(t, "blocked claim", err.Error(), "#1")
	}
	c.Do(pm.Addr, "task", "done", "1")
	mustContain(t, "claim", c.Do(eng.Addr, "task", "claim", "2"), "engineer has task #2", "Cart totals match")
	mustContain(t, "snapshot", c.Do(pm.Addr, "snapshot", "--json"), `"dependencies":[1]`, `"acceptance":["Cart totals match"]`)
}
