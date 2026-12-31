package tasksource

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func muninnFixture(t *testing.T, handler http.HandlerFunc) func(string) string {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return func(key string) string {
		if key != "MAESTRO_MUNINN_Team_1" {
			t.Fatalf("unexpected key %q", key)
		}
		return fmt.Sprintf(`{"url":"%s/private","agent":"writer","user":"reader","headers":{"Authorization":"secret"}}`, s.URL)
	}
}

func TestMuninnRejectsListBeforeReading(t *testing.T) {
	for _, bad := range []string{"tasks2/a.md", "tasks/../outside.md", "tasks//a.md", "tasks/./a.md", `tasks/..\a.md`, "tasks/a.md", "tasks/%2e%2e/a.md", "/tasks/a.md"} {
		t.Run(bad, func(t *testing.T) {
			env := muninnFixture(t, func(w http.ResponseWriter, r *http.Request) {
				var call struct{ Params struct{ Name string } }
				if json.NewDecoder(r.Body).Decode(&call) != nil || call.Params.Name != "list_memory_notes" {
					t.Error("unexpected call")
					return
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"items":["tasks/a.md",%q]}}}`, bad)
			})
			if _, err := ReadMuninn(t.Context(), Config{Profile: "Team_1", Path: "tasks"}, env); err == nil {
				t.Fatal("accepted unsafe list")
			}
		})
	}
}

func TestMuninnRequiresProfileAndPath(t *testing.T) {
	for _, name := range []string{"", "1A", "A-B", "A\n", strings.Repeat("x", 33)} {
		if _, err := ReadMuninn(context.Background(), Config{Profile: name, Path: "a.md"}, func(string) string { t.Fatal("looked up invalid profile"); return "" }); err == nil {
			t.Fatal("accepted invalid profile")
		}
	}
	for _, p := range []string{"", ".", "/", "/a.md", "../a", "a/../x.md", "a\\b"} {
		if _, err := ReadMuninn(t.Context(), Config{Profile: "Team_1", Path: p}, func(string) string { t.Fatal("looked up profile for invalid path"); return "" }); err == nil {
			t.Fatal("accepted invalid path")
		}
	}
}

func TestMuninnRead(t *testing.T) {
	for _, source := range []string{"work/a.md", "work/"} {
		t.Run(source, func(t *testing.T) {
			env := muninnFixture(t, func(w http.ResponseWriter, r *http.Request) {
				var call struct {
					ID     int
					Method string
					Params struct {
						Name      string
						Arguments map[string]any
					}
				}
				if json.NewDecoder(r.Body).Decode(&call) != nil || call.ID != 1 || call.Method != "tools/call" || r.Method != "POST" || r.Header.Get("Authorization") != "secret" || r.URL.Path != "/private" || !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
					t.Error("unexpected MCP request")
					return
				}
				args := call.Params.Arguments
				if args["agent"] != "writer" || args["user"] != "reader" {
					t.Error("scope changed")
					return
				}
				switch call.Params.Name {
				case "list_memory_notes":
					if source != "work/" || args["path_prefix"] != "work" {
						t.Error("unexpected listing")
						return
					}
					switch args["cursor"] {
					case nil:
						fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"items":["work/a.md"],"next_cursor":"next"}}}`)
					case "next":
						fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"items":["work/sub/b.md"],"next_cursor":null}}}`)
					default:
						t.Error("unexpected cursor")
					}
				case "read_memory_note":
					if args["path"] != "work/a.md" && !(source == "work/" && args["path"] == "work/sub/b.md") {
						t.Error("unexpected path")
						return
					}
					w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
					fmt.Fprintln(w, "event: message")
					fmt.Fprintln(w, `data: {"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"content":"- [ ] Build"}}}`)
				default:
					t.Error("unexpected tool")
				}
			})
			items, err := ReadMuninn(t.Context(), Config{Profile: "Team_1", Path: source}, env)
			want := 1
			if source == "work/" {
				want = 2
			}
			if err != nil || len(items) != want || !strings.HasPrefix(items[0].ID, "a.md#") || want == 2 && !strings.HasPrefix(items[1].ID, "sub/b.md#") {
				t.Fatalf("items %v, error %v", items, err)
			}
		})
	}
}

func TestMuninnEndpoint(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://example.org/mcp": true, "http://localhost": true, "http://[::1]:1234": true, "http://127.0.0.2": true,
		"http://example.org": false, "http://localhost.example.org": false, "https://user@example.org": false, "https://example.org/?key=x": false, "http://127.0.0.1/#x": false, "file:///tmp/socket": false,
	} {
		p := muninnProfile{URL: endpoint, Agent: "a", User: "u"}
		if p.valid() != want {
			t.Errorf("unexpected validation of %q", endpoint)
		}
	}
}

func TestMuninnPrivateErrors(t *testing.T) {
	for _, reply := range []string{"redirect", "secret", `{"id":1,"result":{"isError":true,"structuredContent":{"content":"secret"}}}`, `{"id":2,"result":{"structuredContent":{"content":"secret"}}}`, `{"id":1,"result":{"structuredContent":{"stale":true,"content":"secret"}}}`, `{"id":1,"result":{"structuredContent":{"content":"---\naction: x\nparent: secret\n---"}}}`} {
		env := muninnFixture(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/private" {
				t.Error("followed redirect")
				return
			}
			if reply == "redirect" {
				http.Redirect(w, r, "/secret", 307)
				return
			}
			fmt.Fprint(w, reply)
		})
		_, err := ReadMuninn(t.Context(), Config{Profile: "Team_1", Path: "a.md"}, env)
		if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "private") {
			t.Fatal("missing or unsafe error")
		}
	}
}

func TestMuninnBudget(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":1,"result":{"structuredContent":{}}}`)
	}))
	defer s.Close()
	c := muninnClient{profile: muninnProfile{URL: s.URL}, remaining: 60}
	defer c.http.CloseIdleConnections()
	for i := 0; i < 2; i++ {
		err := c.call(t.Context(), "list_memory_notes", map[string]any{}, &struct{}{})
		if (err != nil) != (i == 1) {
			t.Fatal("response budget should run out on second call")
		}
	}
}

func TestMuninnCancelled(t *testing.T) {
	env := muninnFixture(t, func(w http.ResponseWriter, r *http.Request) { t.Error("request after cancellation") })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadMuninn(ctx, Config{Profile: "Team_1", Path: "a.md"}, env); err != context.Canceled {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestMuninnFolderLimit(t *testing.T) {
	env := muninnFixture(t, func(w http.ResponseWriter, r *http.Request) {
		names := make([]string, muninnNotes+1)
		for i := range names {
			names[i] = fmt.Sprintf("tasks/%d.md", i)
		}
		data, _ := json.Marshal(names)
		fmt.Fprintf(w, `{"id":1,"result":{"structuredContent":{"items":%s}}}`, data)
	})
	if _, err := ReadMuninn(t.Context(), Config{Profile: "Team_1", Path: "tasks"}, env); err == nil || !strings.Contains(err.Error(), "256") {
		t.Fatalf("expected note count limit, got %v", err)
	}
}

func TestMuninnVaultLinks(t *testing.T) {
	env := muninnFixture(t, func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Params struct {
				Name      string
				Arguments struct{ Path string }
			}
		}
		if json.NewDecoder(r.Body).Decode(&call) != nil {
			t.Error("invalid request")
			return
		}
		if call.Params.Name == "list_memory_notes" {
			fmt.Fprint(w, `{"id":1,"result":{"structuredContent":{"items":["vault/board/a.md","vault/board/sub/b.md"]}}}`)
			return
		}
		switch call.Params.Arguments.Path {
		case "vault/board/a.md":
			fmt.Fprint(w, `{"id":1,"result":{"structuredContent":{"content":"---\naction: Ship\ndependencies: ['[[vault/board/sub/b.md|Build]]']\n---"}}}`)
		case "vault/board/sub/b.md":
			fmt.Fprint(w, `{"id":1,"result":{"structuredContent":{"content":"---\naction: Build\n---"}}}`)
		default:
			t.Error("unexpected path")
		}
	})
	items, err := ReadMuninn(t.Context(), Config{Profile: "Team_1", Path: "vault/board"}, env)
	if err != nil || len(items) != 2 || items[0].ID != "sub/b.md" || items[1].ID != "a.md" || len(items[1].Dependencies) != 1 || items[1].Dependencies[0] != "sub/b.md" {
		t.Fatalf("items %v, error %v", items, err)
	}
}
