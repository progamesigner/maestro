package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
)

type initJSON struct {
	Ensemble  string `json:"ensemble"`
	Title     string `json:"title"`
	Conductor string `json:"conductor"`
	Players   []struct {
		Name, Agent, Role, Mode, Terminal string
	} `json:"players"`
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
	if got.Courier == nil || got.Players == nil {
		h.t.Fatalf("courier or players missing: %s", out)
	}
	return got, out
}

func TestInitJSONConductor(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	got, _ := h.initJSON("--conductor", "claude", "--title", "Checkout", "--goal", "Ship it")
	if got.Title != "Checkout" || got.Conductor != "conductor" || len(got.Ensemble) != 6 {
		t.Fatalf("got %+v", got)
	}
	if len(got.Players) != 1 || got.Players[0].Name != "conductor" {
		t.Fatalf("players = %+v", got.Players)
	}
	addr := map[string]string{}
	courier := ""
	for _, r := range h.core.Runs {
		if n := r.Spec.Labels["maestro.player"]; n != "" {
			addr[n] = r.Address
		} else {
			courier = r.Address
		}
	}
	r := got.Players[0]
	if r.Agent != "claude" || r.Role != "conductor" || r.Mode != "shared" || r.Terminal != addr["conductor"] {
		t.Errorf("review = %+v, terminals %v", r, addr)
	}
	if *got.Courier == "" || *got.Courier != courier {
		t.Errorf("courier = %q, want %q", *got.Courier, courier)
	}
}

func TestInitJSONPlainAndConductorSelf(t *testing.T) {
	h := newHarness(t)
	got, out := h.initJSON("--title", "Solo", "--no-courier")
	if got.Conductor != "you" || *got.Courier != "" || !strings.Contains(out, `"players":[]`) {
		t.Errorf("plain init = %s", out)
	}
	h.env["HC_TERMINAL_ID"] = "t1"
	h.core.AddTerminal("t1", nil)
	got, _ = h.initJSON("--title", "Led", "--conduct-here", "--name", "pm", "--agent", "claude")
	if got.Conductor != "pm" || len(got.Players) != 1 || got.Players[0].Terminal != "t1" || got.Players[0].Role != "conductor" || *got.Courier == "" {
		t.Errorf("conduct-here init = %+v", got)
	}
}

func TestInitJSONFailures(t *testing.T) {
	courier := func(s hc.RunSpec) error {
		if s.Labels[ensemble.LabelKind] == "courier" {
			return errors.New("no room for a courier")
		}
		return nil
	}
	conductor := func(s hc.RunSpec) error {
		if s.Labels[ensemble.LabelPlayer] == "conductor" {
			return errors.New("no claude here")
		}
		return nil
	}
	started := []string{"--conductor", "claude", "--title", "T", "--goal", "G"}
	for _, tc := range []struct {
		name    string
		args    []string
		failRun func(hc.RunSpec) error
		failLog bool
		code    int
		players int // -1: stdout must be empty
		stderr  []string
	}{
		{"plain courier fails", []string{"--title", "T"}, courier, false, 0, 0, []string{"could not start the courier", "no room for a courier", "courier --ensemble"}},
		{"conductor courier fails", started, courier, false, 0, 1, []string{"could not start the courier"}},
		{"rollback", started, conductor, false, 1, -1, []string{"could not start conductor", "closed ensemble"}},
		{"goal post fails", started, nil, true, 1, 1, []string{"runs, but the goal post to conductor failed"}},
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
			if tc.players < 0 {
				if out != "" {
					t.Errorf("stdout = %q, want nothing", out)
				}
				return
			}
			var got initJSON
			if strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &got) != nil {
				t.Fatalf("stdout is not one JSON line: %q", out)
			}
			if len(got.Players) != tc.players || got.Ensemble == "" || got.Courier == nil {
				t.Fatalf("json = %s", out)
			}
			if tc.failLog && !strings.Contains(errs, "ensemble "+got.Ensemble+" runs") {
				t.Errorf("stderr does not name ensemble %s: %s", got.Ensemble, errs)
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
	out, errs, code := h.run("init", "--json", "--conductor", "claude", "--title", "T", "--goal", "G", "--model", "x", "--conductor", "gemini")
	if code == 0 || out != "" || !strings.Contains(errs, "known agents") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errs)
	}
}
