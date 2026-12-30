//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

func TestRoutedReviewChain(t *testing.T) {
	c, pm, eng := ensemble(t)
	courier(t, c)
	c.Do(pm.Addr, "task", "add", "Build", "--accept", "totals match")
	c.Do(pm.Addr, "task", "add", "Ship", "--accept", "notes ready", "--after", "1")
	c.Do(pm.Addr, "review", "require", "1", "pm")
	c.Do(pm.Addr, "task", "route", "2", "engineer")
	c.Do(pm.Addr, "task", "route", "1", "engineer")
	c.WaitScreen(eng.Addr, "task #1 is yours")
	c.Do(eng.Addr, "task", "done", "1", "--note", "first check")
	c.Do(pm.Addr, "review", "reject", "1", "--note", "check tax")
	c.WaitScreen(eng.Addr, "check tax")
	c.Do(eng.Addr, "task", "done", "1", "--note", "tax verified")
	if _, err := c.Try(eng.Addr, "task", "claim", "2"); err == nil {
		t.Fatal("downstream claim before approval")
	}
	c.Do(pm.Addr, "review", "approve", "1", "--note", "verified totals")
	c.WaitScreen(eng.Addr, "task #2 is yours")
	c.Do(eng.Addr, "task", "done", "2", "--note", "published notes")
	out := c.Do(pm.Addr, "task", "list", "--json")
	if strings.Count(out, `"state":"done"`) != 2 || !strings.Contains(out, `"review_state":"approved"`) {
		t.Fatal(out)
	}
}
