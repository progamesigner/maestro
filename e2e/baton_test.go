//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// ensemble starts a core with a working conductor pm and an idle engineer, both in ensemble "E2E ensemble".
// Extra arguments go to baton init, such as --no-courier.
func ensemble(t *testing.T, init ...string) (c *Core, pm, eng *Agent) {
	t.Helper()
	c = Start(t)
	pm = c.Agent("pm", "working")
	eng = c.Agent("eng", "idle")
	c.Do(pm.Addr, append([]string{"init", "--title", "E2E ensemble", "--conduct-here", "--name", "pm", "--agent", "claude"}, init...)...)
	c.Do(pm.Addr, "add", "engineer", "--agent", "codex", "--terminal", eng.Addr)
	return c, pm, eng
}

func mustContain(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("%s does not contain %q:\n%s", what, w, got)
		}
	}
}

func TestInitAndAdd(t *testing.T) {
	c, pm, eng := ensemble(t)
	out := c.Do(pm.Addr, "status")
	mustContain(t, "status", out, "E2E ensemble", "conducted by pm")
	for name, want := range map[string][2]string{"pm": {pm.Addr, "working"}, "engineer": {eng.Addr, "idle"}} {
		if row := statusRow(t, out, name); row["TERMINAL"] != want[0] || row["STATUS"] != want[1] {
			t.Errorf("status row %v, want terminal %s and status %s", row, want[0], want[1])
		}
	}
}

func TestCueDeliveredToIdle(t *testing.T) {
	c, pm, eng := ensemble(t, "--no-courier") // with a courier, either one may deliver first
	out := c.Do(pm.Addr, "cue", "@engineer please take the cart")
	mustContain(t, "cue", out, "Posted #1.", "Delivered to engineer.")
	c.WaitScreen(eng.Addr, "> [maestro #1 from pm] @engineer please take the cart")
}

func TestCueQueuedWhileWorkingThenDelivered(t *testing.T) {
	c, pm, eng := ensemble(t, "--no-courier") // only the later cue may deliver the queued post
	eng.Set("working")
	out := c.Do(pm.Addr, "cue", "@engineer second note")
	mustContain(t, "cue", out, "Posted #1.", "Queued until idle: engineer (working).")
	if s := c.Screen(eng.Addr); strings.Contains(s, "second note") {
		t.Fatalf("a working agent was typed into:\n%s", s)
	}
	eng.Set("idle")
	out = c.Do(pm.Addr, "cue", "@engineer third note")
	mustContain(t, "cue", out, "Posted #2.", "Delivered to engineer.")
	s := c.WaitScreen(eng.Addr, "[maestro #2 from pm] @engineer third note")
	mustContain(t, "engineer's screen", s, "[maestro #1 from pm] @engineer second note")
}

func TestLongPostByReference(t *testing.T) {
	c, pm, eng := ensemble(t)
	long := "@engineer plan: " + strings.Repeat("detail ", 150) + "END-OF-PLAN"
	c.Do(pm.Addr, "cue", long)
	s := c.WaitScreen(eng.Addr, "Read it: baton read 1")
	mustContain(t, "engineer's screen", s, "[maestro #1 from pm, 1.1 KB] @engineer plan: detail")
	if strings.Contains(s, "END-OF-PLAN") {
		t.Fatalf("the full body was typed in:\n%s", s)
	}
	mustContain(t, "read 1", c.Do(eng.Addr, "read", "1"), "#1 from pm via "+pm.Addr+" to engineer", long) // via: the terminal pm posted from
	mustContain(t, "read --me", c.Do(eng.Addr, "read", "--me"), "[maestro #1 from pm via "+pm.Addr+", 1.1 KB]", "baton read 1")
}

func TestLeaseBlocksAnotherPlayersCommit(t *testing.T) {
	c, pm, eng := ensemble(t)
	repo := c.Repo()
	WriteFile(t, repo, "src/ui/cart.tsx", "a\n")
	WriteFile(t, repo, "README.md", "b\n")
	mustContain(t, "lease", c.Do(eng.Addr, "lease", "src/ui/**", "--ttl", "30m"), "engineer holds src/ui/**")
	if _, err := c.Run(repo, "", c.Baton, "hook", "install"); err != nil {
		t.Fatal(err)
	}
	c.Git(repo, "", "add", ".")

	_, err := c.Run(repo, pm.Addr, "git", "commit", "-qm", "pm tries")
	if err == nil {
		t.Fatal("pm committed a path the engineer holds")
	}
	mustContain(t, "pm's commit error", err.Error(), "pm cannot commit", "src/ui/cart.tsx", "engineer holds src/ui/**")

	c.Git(repo, eng.Addr, "commit", "-qm", "engineer commits")
	WriteFile(t, repo, "src/ui/x.tsx", "c\n")
	c.Git(repo, "", "add", ".")
	c.Git(repo, "", "commit", "-qm", "outside herdr")
	mustContain(t, "git log", c.Git(repo, "", "log", "--format=%s"), "outside herdr", "engineer commits")
}

func TestPassTheBaton(t *testing.T) {
	c, pm, eng := ensemble(t)
	mustContain(t, "pass", c.Do(pm.Addr, "pass", "engineer"), "engineer now conducts ensemble")
	c.WaitScreen(eng.Addr, "You conduct this ensemble now")
	mustContain(t, "status", c.Do(eng.Addr, "status"), "conducted by engineer")
}
