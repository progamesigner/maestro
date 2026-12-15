package ensemble

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

func TestDiffNeverTakesTheBaseAsAnOption(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "start"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	victim := filepath.Join(t.TempDir(), "bashrc")
	os.WriteFile(victim, []byte("keep me\n"), 0o644)
	core := hctest.New()
	core.ExecFunc = hctest.LocalExec
	m := &Player{Name: "dev", Mode: Worktree, Cwd: dir, Base: "--output=" + victim}
	if _, err := Diff(context.Background(), core, m, true); err == nil {
		t.Error("diff took an option for a base")
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep me\n" {
		t.Fatalf("diff wrote over %s: %q", victim, b)
	}
}

func TestDiffRefusesABaseThatIsNotACommit(t *testing.T) {
	core := hctest.New()
	core.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
		t.Fatal("ran git for a bad base")
		return hc.ExecResult{}, nil
	}
	for _, base := range []string{"main", "HEAD~1", "--output=x", "abc"} {
		m := &Player{Name: "dev", Mode: Worktree, Cwd: "/src", Base: base}
		if _, err := Diff(context.Background(), core, m, false); err == nil || !strings.Contains(err.Error(), "not a commit") {
			t.Errorf("base %q: err = %v", base, err)
		}
	}
}
