package tasksource

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadMarkdownPaths(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "parked.md")
	for _, name := range []string{file, filepath.Join(root, "ignore.txt")} {
		if err := os.WriteFile(name, []byte("---\naction: Try\n---"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, id := range map[string]string{root: "sub/parked.md", file: "parked.md"} {
		got, err := ReadMarkdown(name)
		if err != nil || len(got) != 1 || got[0].ID != id {
			t.Fatalf("%+v %v", got, err)
		}
	}
	link := filepath.Join(root, "alias")
	if err := os.Symlink(sub, link); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{root, link, filepath.Join(link, "parked.md"), "relative", root + "/./sub", filepath.Join(root, "ignore.txt")} {
		if _, err := ReadMarkdown(name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if err := os.Truncate(file, 1<<20+1); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMarkdown(file); err == nil {
		t.Error("accepted oversized file")
	}
}

func TestMarkdownDocumentLimits(t *testing.T) {
	for _, name := range []string{"../a.md", "a//b.md", "/a.md", "a.txt", "a\\b.md"} {
		if _, err := Parse(map[string]string{name: ""}); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if _, err := Parse(map[string]string{"a.md": strings.Repeat("x", 1<<20+1)}); err == nil {
		t.Error("accepted oversized document")
	}
}

func TestMarkdownAggregateLimits(t *testing.T) {
	docs := map[string]string{}
	data := strings.Repeat("x", maxMarkdownFileBytes)
	for i := range maxMarkdownBytes/maxMarkdownFileBytes + 1 {
		docs[fmt.Sprintf("%d.md", i)] = data
	}
	if _, err := Parse(docs); err == nil {
		t.Error("accepted oversized set")
	}
	for i := range maxMarkdownFiles + 1 {
		docs[fmt.Sprintf("%d.md", i)] = ""
	}
	if _, err := Parse(docs); err == nil {
		t.Error("accepted too many files")
	}
	var body strings.Builder
	for i := range maxMarkdownTasks + 1 {
		fmt.Fprintf(&body, "- [ ] Task %d\n", i)
	}
	if _, err := Parse(map[string]string{"a.md": body.String()}); err == nil {
		t.Error("accepted too many tasks")
	}
}
