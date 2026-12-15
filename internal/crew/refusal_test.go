package crew

import (
	"strings"
	"testing"
	"time"
)

func TestRefusalNoticesTellEachHolderOnce(t *testing.T) {
	ui := Lease{Glob: "src/ui/**", Member: "design"}
	api := Lease{Glob: "api/*.go", Member: "api"}
	got := RefusalNotices("commit", []Conflict{
		{Path: "src/ui/a.tsx", Lease: ui}, {Path: "api/x.go", Lease: api}, {Path: "src/ui/b.tsx", Lease: ui},
	})
	want := []string{
		"@design I could not commit src/ui/a.tsx, src/ui/b.tsx: your lease on src/ui/** holds them. Run baton unlease src/ui/** once you are done with them.",
		"@api I could not commit api/x.go: your lease on api/*.go holds it. Run baton unlease api/*.go once you are done with it.",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
}

func TestRefusalNoticesNameAFewPathsAndEveryLease(t *testing.T) {
	a, b := Lease{Glob: "a/**", Member: "qa"}, Lease{Glob: "b/**", Member: "qa"}
	var cs []Conflict
	for _, p := range []string{"a/1", "a/2", "b/3", "b/4", "b/5"} {
		l := a
		if p[0] == 'b' {
			l = b
		}
		cs = append(cs, Conflict{Path: p, Lease: l})
	}
	got := RefusalNotices("edit", cs)
	want := "@qa I could not edit a/1, a/2, b/3 and 2 more: your leases on a/**, b/** hold them. Run baton unlease once you are done with them."
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %q", got)
	}
}

func TestToldLooksOnlyAtRecentNoticesFromTheSender(t *testing.T) {
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	text := "@qa I could not edit a/1: your lease on a/** holds it. Run baton unlease a/** once you are done with it."
	posts := []Post{
		{From: "pm", Text: text, Notice: true, At: at.Add(-11 * time.Minute)},
		{From: "api", Text: text, Notice: true, At: at},
		{From: "pm", Text: text, At: at},
	}
	if Told(posts, "pm", text, at.Add(-10*time.Minute)) {
		t.Fatal("an old notice, another sender's, or a plain cue counted")
	}
	posts = append(posts, Post{From: "pm", Text: text, Notice: true, At: at.Add(-time.Minute)})
	if !Told(posts, "pm", text, at.Add(-10*time.Minute)) {
		t.Fatal("missed the notice from a minute ago")
	}
}
