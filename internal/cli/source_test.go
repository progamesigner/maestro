package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceLifecycle(t *testing.T) {
	h := newHarness(t)
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(h.dir, "plan.md"), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("- [ ] Test\n")
	flags := []string{"--source", "markdown", "--source-path", "plan.md"}
	preview := func(added int, target ...string) string {
		out := h.ok(append(append([]string{"source", "preview", "--json"}, target...), flags...)...)
		var p struct {
			Token string
			Added int
			Items []struct{ Title string }
		}
		if json.Unmarshal([]byte(out), &p) != nil || len(p.Token) != 64 || p.Added != added || len(p.Items) == 0 || p.Items[0].Title != "Test" {
			t.Fatal(out)
		}
		return p.Token
	}
	token := preview(1, "--cwd", h.dir)
	args := append([]string{"init", "--cwd", h.dir, "--title", "Trial", "--no-courier", "--json"}, flags...)
	args = append(args, "--source-token", token)
	write("- [ ] Changed\n")
	if _, e, n := h.run(args...); n == 0 || !strings.Contains(e, "preview") {
		t.Fatal(e)
	}
	write("- [ ] Test\n")
	var init struct{ Ensemble string }
	if json.Unmarshal([]byte(h.ok(args...)), &init) != nil || init.Ensemble == "" {
		t.Fatal("missing ensemble")
	}
	h.conforms(loadSchema(t), "#", "snapshot", "--json")
	target := []string{"--ensemble", init.Ensemble}
	preview(0, target...)
	write("- [ ] Test\n- [ ] Ship\n")
	apply := append(append([]string{"source", "apply"}, target...), flags...)
	if _, _, n := h.run(append(apply, "--source-token", token)...); n == 0 {
		t.Fatal("reused new ensemble token")
	}
	h.ok(append(apply, "--source-token", preview(1, target...))...)
	preview(0, target...)
	h.ok("source", "clear", "--ensemble", init.Ensemble)
	if out := h.ok("snapshot", "--json"); strings.Contains(out, "task_source") || strings.Count(out, `"title":"Ship"`) != 1 {
		t.Fatal(out)
	}
}

func TestSourceOptIn(t *testing.T) {
	h := newHarness(t)
	for _, flags := range [][]string{{"--source", "markdown"}, {"--source-path", "."}, {"--source", "other", "--source-path", "."}, {"--source", "muninn", "--source-path", "Notes"}, {"--source", "markdown", "--source-path", ".", "--source-profile", "A"}, {"--source-token", "stale"}} {
		if _, _, n := h.run(append([]string{"init", "--title", "Test", "--cwd", h.dir, "--no-courier"}, flags...)...); n == 0 {
			t.Fatal(flags)
		}
	}
	h.ok("init", "--title", "Manual", "--cwd", h.dir, "--no-courier")
	if out := h.ok("snapshot", "--json"); strings.Contains(out, "task_source") {
		t.Fatal(out)
	}
}

func TestSourceProfile(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("missing profile header")
		}
		var request struct {
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.Params.Name != "read_memory_note" || request.Params.Arguments["path"] != "Plans/Cart.md" {
			t.Error("unexpected note request")
		}
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"content":"- [ ] Ship"}}}`))
	}))
	defer srv.Close()
	h.env["MAESTRO_MUNINN_Team_A"] = `{"url":"` + srv.URL + `","agent":"planner","user":"team","headers":{"Authorization":"Bearer test-only"}}`
	flags := []string{"--source", "muninn", "--source-profile", "Team_A", "--source-path", "Plans/Cart.md"}
	out := h.ok(append([]string{"source", "preview", "--json"}, flags...)...)
	var plan struct{ Token string }
	if json.Unmarshal([]byte(out), &plan) != nil || !strings.Contains(out, "Ship") || strings.Contains(out, "test-only") {
		t.Fatal("bad preview")
	}
	args := append([]string{"init", "--title", "Cart", "--no-courier"}, flags...)
	h.ok(append(args, "--source-token", plan.Token)...)
	delete(h.env, "MAESTRO_MUNINN_Team_A")
	snap := h.conforms(loadSchema(t), "#", "snapshot", "--json")
	if !strings.Contains(snap, `"profile":"Team_A"`) || strings.Contains(snap, "test-only") || strings.Contains(snap, srv.URL) || !strings.Contains(snap, "Ship") {
		t.Fatal("expected saved plan without connection details")
	}
}
