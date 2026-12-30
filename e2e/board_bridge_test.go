//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBoardBridge(t *testing.T) {
	if os.Getenv("MAESTRO_TEST_BOARD") != "1" {
		t.Skip("set MAESTRO_TEST_BOARD=1 with Python and PyYAML installed")
	}
	c, pm, _ := ensemble(t, "--no-courier")
	var snap struct{ Ensemble struct{ ID string } }
	if err := json.Unmarshal([]byte(c.Do(pm.Addr, "snapshot", "--json")), &snap); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bridge, err := filepath.Abs("../tools/board/bridge.py")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plan", "build"} {
		deps := "[]"
		if name == "build" {
			deps = `["[[plan]]"]`
		}
		data := "---\ntags: [board-item]\ntitle: " + name + "\nproject:board:state: todo\nproject:board:owner: 未指派\nproject:board:checked: " + time.Now().Format(time.DateOnly) + "\nproject:board:action: verify\nproject:board:acceptance: [green]\nproject:board:dependencies: " + deps + "\n---\nBody\n"
		if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(mode string) {
		_, err := c.WithEnv("PYTHONPATH="+os.Getenv("PYTHONPATH")).Run(dir, pm.Addr, "python3", "-B", bridge, mode, "--baton", c.Baton, "--ensemble", snap.Ensemble.ID, "--root", dir, "--card", "build.md", "--card", "plan.md", "--apply")
		if err != nil {
			t.Fatal(err)
		}
	}
	run("import")
	run("import")
	out := c.Do(pm.Addr, "task", "list", "--json")
	if strings.Count(out, `"key":`) != 2 || !strings.Contains(out, `"dependencies":[1]`) {
		t.Fatal(out)
	}
	c.Do(pm.Addr, "task", "done", "1", "--note", "local details")
	run("evidence")
	run("evidence")
	b, err := os.ReadFile(filepath.Join(dir, "plan.md"))
	if err != nil || strings.Count(string(b), "task #1") != 1 || strings.Contains(string(b), "local details") {
		t.Fatal(string(b), err)
	}
}
