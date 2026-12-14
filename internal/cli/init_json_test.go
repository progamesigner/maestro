package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

type initJSON struct {
	Crew    string `json:"crew"`
	Title   string `json:"title"`
	Lead    string `json:"lead"`
	Members []struct {
		Name, Agent, Role, Mode, Terminal string
	} `json:"members"`
	Courier *string `json:"courier"`
}

// initJSON runs baton init --json and checks that stdout holds exactly one JSON object.
func (h *harness) initJSON(args ...string) (initJSON, string) {
	h.t.Helper()
	out := h.ok(append([]string{"init", "--json"}, args...)...)
	if strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "{") {
		h.t.Fatalf("stdout is not one JSON line: %q", out)
	}
	var got initJSON
	dec := json.NewDecoder(bytes.NewReader([]byte(out)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&got); err != nil {
		h.t.Fatalf("decode %q: %v", out, err)
	}
	if got.Courier == nil || got.Members == nil {
		h.t.Fatalf("courier or members missing: %s", out)
	}
	return got, out
}

func TestInitJSONShape(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	got, _ := h.initJSON("--shape", "trio", "--title", "Checkout", "--goal", "Ship it")
	if got.Title != "Checkout" || got.Lead != "lead" || len(got.Crew) != 6 {
		t.Fatalf("got %+v", got)
	}
	if len(got.Members) != 3 || got.Members[0].Name != "lead" || got.Members[1].Name != "impl" || got.Members[2].Name != "review" {
		t.Fatalf("members = %+v", got.Members)
	}
	addr := map[string]string{}
	courier := ""
	for _, r := range h.core.Runs {
		if n := r.Spec.Labels["maestro.member"]; n != "" {
			addr[n] = r.Address
		} else {
			courier = r.Address
		}
	}
	r := got.Members[2]
	if r.Agent != "codex" || r.Role != "reviewer" || r.Mode != "readonly" || r.Terminal != addr["review"] {
		t.Errorf("review = %+v, terminals %v", r, addr)
	}
	if *got.Courier == "" || *got.Courier != courier {
		t.Errorf("courier = %q, want %q", *got.Courier, courier)
	}
}

func TestInitJSONPlainAndLeadSelf(t *testing.T) {
	h := newHarness(t)
	got, out := h.initJSON("--title", "Solo", "--no-courier")
	if got.Lead != "you" || *got.Courier != "" || !strings.Contains(out, `"members":[]`) {
		t.Errorf("plain init = %s", out)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	h.core.AddTerminal("t1", nil)
	got, _ = h.initJSON("--title", "Led", "--lead-self", "--name", "pm", "--agent", "claude")
	if got.Lead != "pm" || len(got.Members) != 1 || got.Members[0].Terminal != "t1" || got.Members[0].Role != "lead" || *got.Courier == "" {
		t.Errorf("lead-self init = %+v", got)
	}
	// Under a hub the courier starts there; when it cannot, the how-to note stays off stdout.
	h.env["MAESTRO_HUB"] = "hub"
	delete(h.env, "HC_TERMINAL_ID")
	out, errs, code := h.run("init", "--json", "--title", "Remote")
	if code != 0 || !strings.Contains(out, `"courier":""`) || !strings.Contains(errs, "could not start the courier on hub") || !strings.Contains(errs, "courier --crew") {
		t.Errorf("hub init: exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

func TestInitJSONFailures(t *testing.T) {
	courier := func(s hc.RunSpec) error {
		if s.Labels[crew.LabelKind] == "courier" {
			return errors.New("no room for a courier")
		}
		return nil
	}
	review := func(s hc.RunSpec) error {
		if s.Labels[crew.LabelMember] == "review" {
			return errors.New("no codex here")
		}
		return nil
	}
	trio := []string{"--shape", "trio", "--title", "T", "--goal", "G"}
	for _, tc := range []struct {
		name    string
		args    []string
		failRun func(hc.RunSpec) error
		failLog bool
		code    int
		members int // -1: stdout must be empty
		stderr  []string
	}{
		{"plain courier fails", []string{"--title", "T"}, courier, false, 0, 0, []string{"could not start the courier", "no room for a courier", "courier --crew"}},
		{"shape courier fails", trio, courier, false, 0, 3, []string{"could not start the courier"}},
		{"rollback", trio, review, false, 1, -1, []string{"could not start review", "closed crew"}},
		{"goal post fails", trio, nil, true, 1, 3, []string{"runs, but the goal post to lead failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.getwd = h.dir
			h.core.FailRun = tc.failRun
			if tc.failLog {
				h.core.FailSet = func(name string) error {
					if strings.Contains(name, "-log-") {
						return errors.New("disk full")
					}
					return nil
				}
			}
			out, errs, code := h.run(append([]string{"init", "--json"}, tc.args...)...)
			if code != tc.code {
				t.Fatalf("exit %d, want %d; stderr %q", code, tc.code, errs)
			}
			for _, want := range tc.stderr {
				if !strings.Contains(errs, want) {
					t.Errorf("stderr lacks %q: %s", want, errs)
				}
			}
			if tc.members < 0 {
				if out != "" {
					t.Errorf("stdout = %q, want nothing", out)
				}
				return
			}
			var got initJSON
			if strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &got) != nil {
				t.Fatalf("stdout is not one JSON line: %q", out)
			}
			if len(got.Members) != tc.members || got.Crew == "" || got.Courier == nil {
				t.Fatalf("json = %s", out)
			}
			if tc.failLog && !strings.Contains(errs, "crew "+got.Crew+" runs") {
				t.Errorf("stderr does not name crew %s: %s", got.Crew, errs)
			}
			if tc.failRun != nil && *got.Courier != "" {
				t.Errorf("courier = %q", *got.Courier)
			}
		})
	}
}

func TestInitJSONErrorsStayOnStderr(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	out, errs, code := h.run("init", "--json", "--shape", "trio", "--title", "T", "--goal", "G", "--agent-impl", "gemini")
	if code == 0 || out != "" || !strings.Contains(errs, "known agents") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
}
