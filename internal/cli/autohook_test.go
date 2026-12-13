package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hooksIn reports which Maestro hooks the repository at h.dir has: git (both git hooks) and claude.
func (h *harness) hooksIn() (git, claude bool) {
	h.t.Helper()
	git = true
	for _, name := range []string{"pre-commit", "pre-push"} {
		b, _ := os.ReadFile(filepath.Join(h.dir, ".git", "hooks", name))
		git = git && strings.Contains(string(b), hookMarker)
	}
	b, _ := os.ReadFile(filepath.Join(h.dir, ".claude", "settings.local.json"))
	return git, strings.Contains(string(b), toolCheck)
}

func TestShapeInstallsHooks(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.repo(false)
	out := h.ok("init", "--shape", "pair", "--title", "Checkout", "--goal", "Ship the cart")
	if git, claude := h.hooksIn(); !git || !claude {
		t.Fatalf("hooks after init --shape: git %v, claude %v\n%s", git, claude, out)
	}
	if !strings.Contains(out, "lease hooks") || !strings.Contains(out, "Claude Code now checks leases") {
		t.Errorf("init should say it installed the hooks:\n%s", out)
	}
	// A second crew in the same repository finds them and says nothing about hooks.
	out = h.ok("init", "--shape", "pair", "--title", "Again", "--goal", "Ship it again")
	if strings.Contains(out, "hook") {
		t.Errorf("hooks were there already, yet:\n%s", out)
	}
}

func TestShapeNoHooks(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.repo(false)
	h.ok("init", "--shape", "pair", "--title", "Checkout", "--goal", "Ship the cart", "--no-hooks")
	if git, claude := h.hooksIn(); git || claude {
		t.Fatalf("--no-hooks installed git %v, claude %v", git, claude)
	}
}

func TestShapeOutsideARepository(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	out := h.ok("init", "--shape", "pair", "--title", "Checkout", "--goal", "Ship the cart")
	if !strings.Contains(out, "not in a git repository") {
		t.Errorf("init should say why it installed no hooks:\n%s", out)
	}
}

func TestShapeJSONTellsHooksOnStderr(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.repo(false)
	out, errs, code := h.run("init", "--shape", "pair", "--title", "Checkout", "--goal", "Ship the cart", "--json")
	if code != 0 || strings.Count(out, "\n") != 1 || !strings.Contains(errs, "lease hooks") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

func TestSpawnSharedInstallsHooks(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.repo(true)
	h.crew()
	h.ok("add", "review", "--agent", "codex", "--spawn", "--mode", "readonly")
	if git, claude := h.hooksIn(); git || claude {
		t.Fatalf("a readonly member installed git %v, claude %v", git, claude)
	}
	h.ok("add", "impl", "--agent", "codex", "--spawn")
	if git, claude := h.hooksIn(); !git || claude {
		t.Fatalf("a shared codex member: git %v, claude %v (want git only)", git, claude)
	}
	out := h.ok("add", "impl2", "--agent", "claude", "--spawn")
	if git, claude := h.hooksIn(); !git || !claude {
		t.Fatalf("a shared claude member: git %v, claude %v", git, claude)
	}
	if !strings.Contains(out, "Claude Code now checks leases") {
		t.Errorf("add should say it installed the Claude Code hook:\n%s", out)
	}
	h.ok("add", "impl3", "--agent", "claude", "--spawn", "--no-hooks")
}

func TestSpawnNoHooks(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.repo(true)
	h.crew()
	h.ok("add", "impl", "--agent", "claude", "--spawn", "--no-hooks")
	if git, claude := h.hooksIn(); git || claude {
		t.Fatalf("--no-hooks installed git %v, claude %v", git, claude)
	}
}
