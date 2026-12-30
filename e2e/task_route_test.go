//go:build e2e

package e2e

import "testing"

func TestRouteAfterDependency(t *testing.T) {
	c, pm, eng := ensemble(t)
	eng.Set("blocked")
	c.Do(pm.Addr, "task", "add", "Build")
	c.Do(pm.Addr, "task", "add", "Test", "--accept", "Cart totals match", "--after", "1")
	c.Do(pm.Addr, "task", "route", "2", "engineer")
	c.Do(pm.Addr, "task", "done", "1")
	mustContain(t, "route", c.Do(pm.Addr, "task", "list", "--json"), `"auto_to":"engineer"`)
	eng.Set("idle")
	c.WaitScreen(eng.Addr, "@engineer task #2 is yours")
	mustContain(t, "assignment", c.Do(pm.Addr, "task", "list", "--json"), `"owner":"engineer"`, `"state":"claimed"`)
}
