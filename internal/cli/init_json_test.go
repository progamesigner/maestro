package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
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
	// On a remote member's machine no courier starts, and its how-to note stays off stdout.
	h.env["MAESTRO_HUB"] = "hub"
	delete(h.env, "HC_TERMINAL_ID")
	if got, _ = h.initJSON("--title", "Remote"); *got.Courier != "" {
		t.Errorf("courier = %q", *got.Courier)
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
