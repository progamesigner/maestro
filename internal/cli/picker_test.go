package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSourcePicker(t *testing.T) {
	h := newHarness(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Params.Name != "list_memory_notes" || req.Params.Arguments["agent"] != "default" || req.Params.Arguments["user"] != "default" {
			t.Error("expected scoped list only")
		}
		if req.Params.Arguments["view"] == "dirs" {
			w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"items":["Plans"]}}}`))
			return
		}
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"items":["Plans/Cart.md"]}}}`))
	}))
	defer srv.Close()
	const name = "MAESTRO_MUNINN_PickerDemo"
	h.env[name] = `{"url":"` + srv.URL + `","agent":"default","user":"default","headers":{"X-Test":"private"}}`
	t.Setenv(name, h.env[name])
	run := func(args ...string) string {
		var out, errs strings.Builder
		e := System(func(k string) string { return h.env[k] }, &out, &errs, "baton")
		e.Dial = nil
		if Run(context.Background(), e, append([]string{"source"}, args...)) != 0 {
			t.Fatal(errs.String())
		}
		if strings.Contains(out.String(), srv.URL) || strings.Contains(out.String(), "private") {
			t.Fatal("exposed profile")
		}
		return out.String()
	}
	var list struct{ Profiles []string }
	if json.Unmarshal([]byte(run("profiles", "--json")), &list) != nil || !strings.Contains(strings.Join(list.Profiles, ","), "PickerDemo") {
		t.Fatal(list)
	}
	if !strings.Contains(run("test", "--source-profile", "PickerDemo", "--json"), `"ok":true`) {
		t.Fatal("test failed")
	}
	if !strings.Contains(run("browse", "--source-profile", "PickerDemo", "--source-path", "Plans", "--json"), "Plans/Cart.md") {
		t.Fatal("missing note")
	}
}
