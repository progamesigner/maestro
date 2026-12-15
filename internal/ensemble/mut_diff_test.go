package ensemble

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// A worktree player's base may be a SHA-256 commit id as well as a SHA-1 one; git gets it as given.
func TestDiffTakesSHA1AndSHA256Bases(t *testing.T) {
	for _, base := range []string{strings.Repeat("a1", 20), strings.Repeat("b2", 32)} {
		var calls [][]string
		core := hctest.New()
		core.ExecFunc = func(_ context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
			calls = append(calls, spec.Argv)
			return hc.ExecResult{Stdout: []byte(" a | 1 +\n")}, nil
		}
		m := &Player{Name: "dev", Mode: Worktree, Cwd: "/src", Base: base}
		if _, err := Diff(context.Background(), core, m, true); err != nil || !slices.ContainsFunc(calls, func(a []string) bool { return slices.Contains(a, base) }) {
			t.Errorf("base of %d hex digits: err %v, git %v", len(base), err, calls)
		}
	}
}
