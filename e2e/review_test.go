//go:build e2e

package e2e

import "testing"

func TestReviewApproval(t *testing.T) {
	c, pm, eng := ensemble(t, "--no-courier")
	c.Do(pm.Addr, "task", "add", "Build", "--accept", "cart passes")
	c.Do(pm.Addr, "review", "require", "1", "pm")
	c.Do(pm.Addr, "task", "give", "1", "engineer")
	c.Do(pm.Addr, "task", "add", "Ship", "--after", "1")
	c.Do(eng.Addr, "task", "done", "1", "--note", "totals match")
	if _, err := c.Try(eng.Addr, "task", "claim", "2"); err == nil {
		t.Fatal("claimed before approval")
	}
	mustContain(t, "review cue", c.Do(pm.Addr, "read"), "baton review approve 1", "cart passes", "totals match")
	c.Do(pm.Addr, "review", "approve", "1", "--note", "verified")
	c.Do(eng.Addr, "task", "claim", "2")
	mustContain(t, "approved task", c.Do(pm.Addr, "snapshot", "--json"), `"review_state":"approved"`, `"review_note":"verified"`, `"note":"totals match"`)
}
