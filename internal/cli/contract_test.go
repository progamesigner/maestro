package cli

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// The --json outputs, made live against the fake core, must follow docs/snapshot.schema.json.

func (h *harness) conforms(s *schema, ref string, args ...string) string {
	h.t.Helper()
	out := h.ok(args...)
	if bad := s.check(ref, []byte(out)); len(bad) > 0 {
		h.t.Errorf("baton %s does not follow %s:\n  %s\n%s", strings.Join(args, " "), ref, strings.Join(bad, "\n  "), out)
	}
	return out
}

func TestSnapshotFollowsTheSchema(t *testing.T) {
	s := loadSchema(t)
	h := newHarness(t)
	h.conforms(s, "#", "snapshot", "--json") // no ensemble

	h.getwd = h.dir
	h.ensemble() // pm conducts from t1; engineer at t2
	h.roomFor("5")
	h.repo(true)
	h.core.AddTerminal("t3", nil)
	h.ok("add", "qa", "--agent", "agy", "--role", "qa", "--mode", "readonly", "--terminal", "t3")
	h.ok("add", "dev", "--agent", "pi", "--spawn")
	h.core.Kill(t.Context(), h.core.Runs[0].Address) // gone
	h.ok("add", "spare", "--agent", "pi")            // no terminal: status ""
	forty := 40
	h.core.Report("t3", hc.AgentStatus{State: "blocked", Kind: "permission", Msg: "run npm test", Progress: &forty}, time.Date(2026, 12, 13, 9, 50, 0, 0, time.UTC))
	h.core.Report("t2", hc.AgentStatus{State: "idle"}, time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC))

	h.ok("cue", "@you ship the cart behind a flag?")
	h.ok("cue", "@engineer "+strings.Repeat("a long brief ", 80)) // kept as an attachment
	h.ok("task", "add", "Test the cart", "--to", "qa")
	h.ok("task", "add", "Open one")
	h.ok("task", "add", "Done one", "--to", "engineer")
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("task", "done", "3", "--note", "merged")
	h.ok("lease", "src/ui/**")

	for _, as := range []string{"t1", "t2", ""} { // the conductor, a player, and you
		h.env["HC_TERMINAL_ID"] = as
		h.conforms(s, "#", "snapshot", "--json")
		h.conforms(s, "#", "snapshot", "--json", "--posts", "1")
	}
	// The run above must have met every shape the schema allows, or passing says little.
	out := h.conforms(s, "#", "snapshot", "--json")
	for _, want := range []string{`"status":"gone"`, `"status":"blocked"`, `"status":""`, `"progress":40`,
		`"type":"blocked"`, `"type":"post"`, `"type":"idle"`, `"type":"error"`, `"state":"open","note":""`, `"state":"done"`, `"glob":"src/ui/**"`} {
		if !strings.Contains(strings.ReplaceAll(out, `"owner":"",`, ""), want) {
			t.Errorf("the snapshot never shows %s:\n%s", want, out)
		}
	}
	if !regexp.MustCompile(`"att":"[0-9a-f]+","size":[1-9]`).MatchString(out) {
		t.Errorf("the snapshot never shows a long post:\n%s", out)
	}
	for what, re := range map[string]string{"a post's terminal": `"via":"t\d+"`, "when a need began": `"since_ms":[1-9]`} {
		if !regexp.MustCompile(re).MatchString(out) {
			t.Errorf("the snapshot never shows %s:\n%s", what, out)
		}
	}
	h.ok("pass", "you")
	h.conforms(s, "#", "snapshot", "--json") // you conduct
}

func TestOtherJSONOutputsFollowTheSchema(t *testing.T) {
	s := loadSchema(t)
	h := newHarness(t)
	h.getwd = h.dir
	h.repo(true)
	h.conforms(s, "#/$defs/init", "init", "--json", "--conductor", "claude", "--title", "Checkout", "--goal", "Ship it")
	h.conforms(s, "#/$defs/init", "init", "--json", "--title", "Plain", "--no-courier") // no players, no courier

	h2 := newHarness(t)
	h2.getwd = h2.dir
	h2.ensemble()
	h2.repo(true)
	h2.ok("add", "dev", "--agent", "codex", "--spawn")
	addr := h2.core.Runs[0].Address
	h2.core.Screens[addr] = "one\ntwo\n"
	h2.conforms(s, "#/$defs/peek", "peek", "dev", "--json")
	h2.core.SetStatus(addr, "working")
	h2.core.Screens[addr] = "\n"
	h2.conforms(s, "#/$defs/peek", "peek", "dev", "--json", "--lines", "3")

	h2.conforms(s, "#/$defs/log", "log", "--json") // the brief posts only
	h2.ok("cue", "@dev short")
	h2.ok("cue", "@dev "+strings.Repeat("long ", 200))
	h2.conforms(s, "#/$defs/log", "log", "--json")
	h2.conforms(s, "#/$defs/log", "log", "--json", "--grep", "nothing like this")
	h2.conforms(s, "#/$defs/log", "read", "--json")
	last := h2.ok("log", "-n", "1")
	n := strings.TrimPrefix(strings.Fields(last)[0], "#")
	h2.conforms(s, "#/$defs/post", "read", n, "--json")

	h2.conforms(s, "#/$defs/tasks", "task", "list", "--json") // none yet
	h2.ok("task", "add", "Test the cart", "--to", "dev")
	h2.ok("task", "add", "Open one")
	if out := h2.conforms(s, "#/$defs/tasks", "task", "list", "--json"); !strings.Contains(out, `"state":"claimed"`) {
		t.Errorf("task list never shows a claimed task:\n%s", out)
	}
	if out := h2.conforms(s, "#/$defs/log", "log", "--json"); !strings.Contains(out, `"notice":true`) || !strings.Contains(out, `"via":"t1"`) {
		t.Errorf("the log never shows a notice from t1:\n%s", out)
	}
}

func TestDoctorFollowsTheSchema(t *testing.T) {
	s := loadSchema(t)
	h := doctorEnv(t)
	healthy(t, h, h.ensemble())
	h.conforms(s, "#/$defs/doctor", "doctor", "--json")

	h.env["PATH"] = t.TempDir() // no hc: a check fails, and doctor exits 1 with the same shape
	out, errs, code := h.run("doctor", "--json")
	if code != 1 || !strings.Contains(out, `"state":"fail"`) {
		t.Fatalf("doctor --json without hc: exit %d\n%s%s", code, out, errs)
	}
	if bad := s.check("#/$defs/doctor", []byte(out)); len(bad) > 0 {
		t.Errorf("doctor --json without hc does not follow the schema:\n  %s\n%s", strings.Join(bad, "\n  "), out)
	}
	if bad := s.check("#/$defs/doctor", []byte(`{"checks":[{"name":"hc","state":"skip","detail":"","fix":""}]}`)); len(bad) == 0 {
		t.Fatal("state skip passed")
	}
}
