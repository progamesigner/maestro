package cli

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

// probeAnswers fakes the machines: the probe for an installed baton finds installed, any other command fails.
func probeAnswers(h *harness, installed string) func() []hc.ExecSpec {
	var mu sync.Mutex
	var asked []hc.ExecSpec
	h.core.ExecFunc = func(_ context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		mu.Lock()
		asked = append(asked, spec)
		mu.Unlock()
		if spec.Argv[0] == "sh" && installed != "" {
			return hc.ExecResult{Stdout: []byte(installed)}, nil
		}
		return hc.ExecResult{Code: 1}, nil
	}
	return func() []hc.ExecSpec {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
}

func TestSpawnOnAMachineFindsBatonAndMirrors(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	box := h.core.AddMachine("box")
	asked := probeAnswers(h, "/home/me/.local/bin/baton")
	h.ok("add", "qa", "--agent", "codex", "--spawn", "--on", "box", "--mode", "readonly", "--cwd", "/srv/shop")
	run := h.core.Runs[len(h.core.Runs)-1]
	if brief := run.Spec.Argv[len(run.Spec.Argv)-1]; !strings.Contains(brief, "baton is /home/me/.local/bin/baton") {
		t.Fatalf("brief lacks the installed path:\n%s", brief)
	}
	if got := asked(); got[0].On != "box" {
		t.Fatalf("probed %+v", got[0])
	}
	// Its first baton read on box finds the crew, with qa in it.
	c, err := (&crew.Store{Core: box}).Load(context.Background(), id)
	if err != nil || c.Members["qa"] == nil {
		t.Fatalf("box's copy: %+v, %v", c, err)
	}

	n := len(asked())
	h.ok("add", "dev", "--agent", "codex", "--spawn", "--on", "box", "--mode", "readonly", "--cwd", "/srv/shop", "--remote-baton", "/opt/bin/baton")
	run = h.core.Runs[len(h.core.Runs)-1]
	if brief := run.Spec.Argv[len(run.Spec.Argv)-1]; !strings.Contains(brief, "baton is /opt/bin/baton") || len(asked()) != n {
		t.Fatalf("--remote-baton: probes %d → %d, brief:\n%s", n, len(asked()), brief)
	}

	probeAnswers(h, "")
	h.ok("add", "ops", "--agent", "codex", "--spawn", "--on", "box", "--mode", "readonly", "--cwd", "/srv/shop")
	run = h.core.Runs[len(h.core.Runs)-1]
	if brief := run.Spec.Argv[len(run.Spec.Argv)-1]; strings.Contains(brief, "On this machine baton is") {
		t.Fatalf("a PATH baton needs no note:\n%s", brief)
	}

	h.fails("--remote-baton needs --spawn --on", "add", "x", "--agent", "codex", "--spawn", "--remote-baton", "/opt/bin/baton")
}

func TestCourierCollectsRemoteOutboxes(t *testing.T) {
	h := newHarness(t)
	id := h.crew()
	lap := h.core.AddMachine("lap")
	st := &crew.Store{Core: h.core}
	if _, err := st.Add(context.Background(), id, crew.Member{Name: "lap", Terminal: "lap/t7", Mode: crew.Worktree}); err != nil {
		t.Fatal(err)
	}
	asked := probeAnswers(h, "/home/me/.local/bin/baton")
	h.env["MAESTRO_REMOTE_BATON"] = ""
	k := h.start("courier", "--crew", id)
	defer k.stop()
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("never: %s; courier said %q", what, k.out.String())
			}
		}
	}
	waitFor("the courier collects with the installed baton", func() bool {
		return strings.Contains(k.out.String(), "collecting lap's outbox on lap with /home/me/.local/bin/baton")
	})
	waitFor("an outbox wait on lap", func() bool {
		return slices.ContainsFunc(asked(), func(s hc.ExecSpec) bool {
			return s.On == "lap" && s.Argv[0] == "/home/me/.local/bin/baton" && s.Argv[1] == "outbox"
		})
	})
	waitFor("lap's copy of the crew", func() bool {
		_, err := (&crew.Store{Core: lap}).Load(context.Background(), id)
		return err == nil
	})
}

// usageCommands lists the commands that `baton help` shows.
func usageCommands(text string) map[string]bool {
	out := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^ +baton ([a-z][a-z-]*)`).FindAllStringSubmatch(text, -1) {
		out[m[1]] = true
	}
	return out
}

func TestHelpAndReadmeListEveryCommand(t *testing.T) {
	builtIn := map[string]bool{"hook": true} // Run handles these before the commands map
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile("(?s)## Command line.*?```text\n(.*?)```").FindSubmatch(readme)
	if block == nil {
		t.Fatal("README.md has no command block")
	}
	// The README block puts two commands on some lines.
	lines := strings.ReplaceAll("\n"+string(block[1]), "\n", "\n  ")
	listed := usageCommands(strings.ReplaceAll(lines, "  baton ", "\n  baton "))
	// README shortens some lines; these it spells out with every flag that baton help shows.
	for _, name := range []string{"init", "add", "courier"} {
		for _, line := range regexp.MustCompile(`(?m)^ +baton `+name+` .*$`).FindAllString(usage, -1) {
			for _, flag := range regexp.MustCompile(`--[a-z-]+`).FindAllString(line, -1) {
				if !regexp.MustCompile(`(?m)baton ` + name + ` .*` + flag + `\b`).Match(block[1]) {
					t.Errorf("README.md's baton %s lacks %s, which baton help shows", name, flag)
				}
			}
		}
	}
	for where, shown := range map[string]map[string]bool{"baton help": usageCommands(usage), "README.md": listed} {
		for name := range commands {
			if !shown[name] {
				t.Errorf("%s does not list baton %s", where, name)
			}
		}
		for name := range shown {
			if commands[name] == nil && offline[name] == nil && !builtIn[name] {
				t.Errorf("%s lists baton %s, which does not exist", where, name)
			}
		}
	}
}
