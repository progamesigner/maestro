package tasksource

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func browseFixture(t *testing.T, reply func(map[string]any) string) func(string) string {
	return muninnFixture(t, func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if json.NewDecoder(r.Body).Decode(&call) != nil || call.Params.Name != "list_memory_notes" {
			t.Error("expected list metadata only")
			return
		}
		args := call.Params.Arguments
		if args["agent"] != "writer" || args["user"] != "reader" || r.Header.Get("Authorization") != "secret" {
			t.Error("wrong scope or credentials")
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":%s}}`, reply(args))
	})
}

func TestBrowse(t *testing.T) {
	env := browseFixture(t, func(args map[string]any) string {
		if args["path_prefix"] != "Agents/work" || args["limit"] != float64(muninnNotes) {
			t.Error("wrong folder or limit")
		}
		switch args["view"] {
		case "dirs":
			if args["cursor"] != nil {
				t.Error("repeated completed listing")
			}
			return `{"items":["Agents","Agents/work","Agents/work/sub","Agents/work/sub/deep"]}`
		case "files":
			switch args["cursor"] {
			case nil:
				return `{"items":["Agents/work/sub/a.md"],"next_cursor":"MQ=="}`
			case "MQ==":
				return `{"items":["Agents/work/z.md"],"next_cursor":null}`
			}
		}
		t.Error("unexpected listing")
		return "{}"
	})
	page, err := Browse(t.Context(), "Team_1", "Agents/work", "", env)
	if err != nil || page.NextCursor == "" || strings.Join(page.Folders, ",") != "Agents/work/sub" || len(page.Notes) != 0 {
		t.Fatalf("%+v %v", page, err)
	}
	page, err = Browse(t.Context(), "Team_1", "Agents/work", page.NextCursor, env)
	data, _ := json.Marshal(page)
	if err != nil || string(data) != `{"folders":[],"notes":["Agents/work/z.md"]}` {
		t.Fatalf("%s %v", data, err)
	}
}

func TestBrowseRootAndConnection(t *testing.T) {
	env := browseFixture(t, func(args map[string]any) string {
		if _, ok := args["path_prefix"]; ok {
			t.Error("root must omit prefix")
		}
		if args["limit"] == float64(1) {
			return `{"items":[]}`
		}
		if args["view"] == "dirs" {
			return `{"items":["Agents","Agents/work"]}`
		}
		return `{"items":["Agents/a.md","root.md"]}`
	})
	if err := TestConnection(t.Context(), "Team_1", env); err != nil {
		t.Fatal(err)
	}
	page, err := Browse(t.Context(), "Team_1", "", "", env)
	if err != nil || strings.Join(page.Folders, ",") != "Agents" || strings.Join(page.Notes, ",") != "root.md" {
		t.Fatalf("%+v %v", page, err)
	}
}

func TestBrowseRejectsInvalidData(t *testing.T) {
	for _, body := range []string{`{}`, `{"items":[],"stale":true}`, `{"items":["other/a.md"]}`, `{"items":["other/100%.md"]}`, `{"items":["work/../100%.md"]}`, `{"items":["work/../a.md"]}`, `{"items":[],"next_cursor":"more"}`, `{"items":["work/a.md","work/b.md"],"next_cursor":""}`} {
		env := browseFixture(t, func(map[string]any) string { return body })
		if _, err := Browse(t.Context(), "Team_1", "work", "", env); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	for _, input := range [][2]string{{"../a", ""}, {"", "bad"}, {"", strings.Repeat("x", 5000) + "."}} {
		if _, err := Browse(t.Context(), "Team_1", input[0], input[1], func(string) string { t.Fatal("unexpected profile lookup"); return "" }); err == nil {
			t.Error("accepted invalid input")
		}
	}
}

func TestBrowseUnsupportedNames(t *testing.T) {
	env := browseFixture(t, func(args map[string]any) string {
		if args["limit"] == float64(1) {
			return `{"items":["100%.md"]}`
		}
		if args["view"] == "dirs" {
			return `{"items":["100%","ok"]}`
		}
		return `{"items":["100%.md","other.txt","ok.md"]}`
	})
	if err := TestConnection(t.Context(), "Team_1", env); err != nil {
		t.Fatal(err)
	}
	page, err := Browse(t.Context(), "Team_1", "", "", env)
	if err != nil || strings.Join(page.Folders, ",") != "ok" || strings.Join(page.Notes, ",") != "ok.md" {
		t.Fatalf("%+v %v", page, err)
	}
}
