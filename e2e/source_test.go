//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourcePlan(t *testing.T) {
	c := Start(t)
	repo := t.TempDir()
	for name, card := range map[string]string{
		"Build.md": "---\ntitle: Build\nstate: todo\n---\n",
		"Ship.md":  "---\ntitle: Ship\nproject:board:dependencies: ['[[Build]]']\nproject:board:acceptance: [Tests pass]\n---\n",
	} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(card), 0600); err != nil {
			t.Fatal(err)
		}
	}
	flags := []string{"--source", "markdown", "--source-path", "."}
	out := c.Do("", append([]string{"source", "preview", "--json", "--cwd", repo}, flags...)...)
	var plan struct {
		Token string
		Added int
	}
	if json.Unmarshal([]byte(out), &plan) != nil || plan.Added != 2 {
		t.Fatal(out)
	}
	args := append([]string{"init", "--title", "Plan", "--cwd", repo, "--no-courier", "--json"}, flags...)
	out = c.Do("", append(args, "--source-token", plan.Token)...)
	var created struct{ Ensemble string }
	if json.Unmarshal([]byte(out), &created) != nil || created.Ensemble == "" {
		t.Fatal(out)
	}
	out = c.Do("", "snapshot", "--json", "--ensemble", created.Ensemble)
	for _, want := range []string{`"kind":"markdown"`, `"dependencies":[1]`, `"acceptance":["Tests pass"]`} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	if _, err := c.Try("", "task", "claim", "2"); err == nil {
		t.Fatal("claimed before prerequisite")
	}
	c.Do("", "source", "clear", "--ensemble", created.Ensemble)
	if out := c.Do("", "task", "list", "--json"); !strings.Contains(out, "Ship") {
		t.Fatal(out)
	}
}
