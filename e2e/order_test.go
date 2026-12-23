//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
)

// TestCourierAndCueKeepOrder: the engineer turns idle, so the courier starts typing #n in, while a cue posts
// #n+1. The engineer must get #n before #n+1, each once.
func TestCourierAndCueKeepOrder(t *testing.T) {
	c, pm, eng := ensemble(t)
	courier(t, c)
	for round := range 3 {
		first, second := fmt.Sprintf("@engineer first %d", round), fmt.Sprintf("@engineer second %d", round)
		eng.Set("working")
		c.Do(pm.Addr, "cue", first)
		eng.Set("idle")
		c.Do(pm.Addr, "cue", second)
		n1, n2 := 2*round+1, 2*round+2
		s := c.WaitScreen(eng.Addr, fmt.Sprintf("> [maestro #%d from pm] %s", n2, second))
		i := strings.Index(s, fmt.Sprintf("> [maestro #%d from pm] %s", n1, first))
		j := strings.Index(s, fmt.Sprintf("> [maestro #%d from pm] %s", n2, second))
		if i < 0 || i > j {
			t.Fatalf("round %d: want #%d before #%d; screen:\n%s", round, n1, n2, s)
		}
		if n := strings.Count(s, "> [maestro #"); n != n2 {
			t.Fatalf("round %d: %d posts went in, want %d; screen:\n%s", round, n, n2, s)
		}
	}
}

// TestDonePlayerGetsPosts: herdr-core's send takes only idle or working as its condition, so a player that
// reports done needs its own path.
func TestDonePlayerGetsPosts(t *testing.T) {
	c, pm, eng := ensemble(t, "--no-courier")
	eng.Set("done")
	mustContain(t, "cue", c.Do(pm.Addr, "cue", "@engineer you are done, here is more"), "Delivered to engineer.")
	c.WaitScreen(eng.Addr, "> [maestro #1 from pm] @engineer you are done, here is more")
}

// TestBackgroundWorkDoesNotHoldPosts: Claude Code reports working while a shell it started runs on after its turn.
func TestBackgroundWorkDoesNotHoldPosts(t *testing.T) {
	c, pm, eng := ensemble(t)
	courier(t, c)
	eng.Set("working")
	mustContain(t, "cue", c.Do(pm.Addr, "cue", "@engineer when your turn is over"), "engineer (working)")
	eng.Set("working app=claude-code msg=1 shell still running")
	c.WaitScreen(eng.Addr, "> [maestro #1 from pm] @engineer when your turn is over")
	mustContain(t, "cue", c.Do(pm.Addr, "cue", "@engineer one more"), "#2")
	c.WaitScreen(eng.Addr, "> [maestro #2 from pm] @engineer one more")
}

// TestCourierDeliversWhenPlayerTurnsDone is the courier's side of the same path.
func TestCourierDeliversWhenPlayerTurnsDone(t *testing.T) {
	c, pm, eng := ensemble(t)
	courier(t, c)
	eng.Set("working")
	c.Do(pm.Addr, "cue", "@engineer when you are done")
	eng.Set("done")
	c.WaitScreen(eng.Addr, "> [maestro #1 from pm] @engineer when you are done")
}
