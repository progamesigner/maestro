package tasksource

import (
	"reflect"
	"strings"
	"testing"
)

func TestMarkdownChecklist(t *testing.T) {
	const body = "---\ntitle: Notes\n---\n# Today\n- [ ] Plan\n  * [ ] Write\n  + [X] Done\n  1. [ ] Check\n~~~~go\n- [ ] Example\n~~~\n- [ ] Still code\n~~~~\n```\n- [ ] Example\n```\n- [ ] Ship"
	read := func(s string) []Item {
		t.Helper()
		got, err := Parse(map[string]string{"INDEX.md": s})
		if err != nil || len(got) != 4 {
			t.Fatalf("%+v, %v", got, err)
		}
		return got
	}
	got := read(body)
	if !reflect.DeepEqual(got, read(strings.Replace(body, "# Today", "Intro\r\n# Today", 1))) {
		t.Fatal("IDs changed with line numbers")
	}
	for i, title := range []string{"Plan", "Write", "Check", "Ship"} {
		parent := ""
		if i == 1 || i == 2 {
			parent = got[0].ID
		}
		if got[i].Title != title || got[i].Parent != parent || !strings.HasPrefix(got[i].ID, "INDEX.md#") {
			t.Fatalf("%+v", got)
		}
	}
}

func TestMarkdownCards(t *testing.T) {
	docs := map[string]string{
		"a.md":          "---\ntitle: Cart\naction: Check totals\nacceptance: [Correct, Fast]\ndependencies: ['[[work/build.md|Build]]', old]\nparent: '[[group]]'\n---\n- [ ] ignored",
		"work/build.md": "---\nproject:board:action: Build\nproject:board:acceptance: [Works]\nproject:board:parent: '[[group]]'\nproject:board:dependencies: ['[[old]]']\n---",
		"group.md":      "---\ntitle: Group\nstate: todo\n---",
		"old.md":        "---\nproject:board:state: done\n---",
		"notes.md":      "---\ntitle: Random\ntags: [note]\n---",
		"skip.md":       "---\naction: No\nstatus: dropped\n---\n- [ ] ignored",
	}
	want := []Item{
		{ID: "group.md", Title: "Group"},
		{ID: "work/build.md", Title: "Build", Parent: "group.md", Acceptance: []string{"Works"}},
		{ID: "a.md", Title: "Cart — Check totals", Parent: "group.md", Dependencies: []string{"work/build.md"}, Acceptance: []string{"Correct", "Fast"}},
	}
	got, err := Parse(docs)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestMarkdownRejectsInvalidPlans(t *testing.T) {
	for _, body := range []string{"parent: missing", "dependencies: [b]", "parent: c", "parent: a", "action: duplicate", "project:board:action: duplicate", "acceptance: [42]", "dependencies: [[b]]", "dependencies: [gone]"} {
		docs := map[string]string{
			"a.md":    "---\naction: Test\n" + body + "\n---",
			"x/b.md":  "---\naction: B\n---",
			"y/b.md":  "---\naction: B\n---",
			"c.md":    "---\naction: C\ndependencies: [a]\n---",
			"gone.md": "---\nstate: dropped\n---",
		}
		if got, err := Parse(docs); err == nil || got != nil {
			t.Errorf("%s: %+v %v", body, got, err)
		}
	}
	for _, s := range []string{"- [ ] Same\n- [ ] Same", "---\naction: Missing end"} {
		if _, err := Parse(map[string]string{"test.md": s}); err == nil {
			t.Error("accepted invalid plan")
		}
	}
}

func TestMarkdownQualifiedLinks(t *testing.T) {
	docs := map[string]string{
		"alpha/build.md": "---\naction: Build A\n---",
		"beta/build.md":  "---\naction: Build B\n---",
		"0.md":           "---\naction: Ship\ndependencies: ['[[beta/build]]', beta/build.md, '[[alpha/build.md|A]]']\n---",
	}
	want := []Item{
		{ID: "beta/build.md", Title: "Build B"},
		{ID: "alpha/build.md", Title: "Build A"},
		{ID: "0.md", Title: "Ship", Dependencies: []string{"beta/build.md", "alpha/build.md"}},
	}
	for range 5 {
		got, err := Parse(docs)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v %v", got, err)
		}
	}
}

func TestMarkdownInvalidState(t *testing.T) {
	got, err := Parse(map[string]string{"a.md": "---\naction: Ship\nstate: [done]\n---"})
	if err == nil || got != nil {
		t.Fatalf("invalid state imported: %+v", got)
	}
}

func TestMarkdownVaultPrefix(t *testing.T) {
	docs := map[string]string{
		"a.md":          "---\naction: Ship\nparent: '[[Vault/Plan/group|Group]]'\ndependencies: ['[[Vault/Plan/work/build.md|Build]]', '[[local]]']\n---",
		"group.md":      "---\naction: Group\n---",
		"work/build.md": "---\naction: Build\n---",
		"local.md":      "---\naction: Local\n---",
	}
	got, err := parseMarkdown(docs, "Vault/Plan/")
	if err != nil || len(got) != 4 || got[3].Parent != "group.md" || !reflect.DeepEqual(got[3].Dependencies, []string{"work/build.md", "local.md"}) {
		t.Fatalf("%+v %v", got, err)
	}
	for _, prefix := range []string{"", "Vault/Plans/", "Plan/"} {
		if _, err := parseMarkdown(docs, prefix); err == nil {
			t.Errorf("accepted unrelated prefix %q", prefix)
		}
	}
}
