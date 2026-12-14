package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
)

func TestLogPrintsTheBoardCompactly(t *testing.T) {
	h := newHarness(t)
	h.crew()
	h.ok("cue", "@engineer the cart is yours\nsecond line")
	h.env["HC_TERMINAL_ID"] = "t2"
	h.ok("cue", "@pm @you "+strings.Repeat("long plan ", 80))
	h.env["HC_TERMINAL_ID"] = ""
	h.ok("tutti", "standup at "+strings.Repeat("x", 150))

	hhmm := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC).Local().Format("15:04")
	want := []string{
		"#1 " + hhmm + " pm -> engineer: @engineer the cart is yours …",
		"#2 " + hhmm + " engineer -> pm, you: @pm @you long plan long plan",
		"#3 " + hhmm + " you -> all: @all standup at xxx",
	}
	lines := strings.Split(strings.TrimSuffix(h.ok("log"), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("log = %q", lines)
	}
	for i, w := range want {
		if !strings.HasPrefix(lines[i], w) {
			t.Fatalf("line %d = %q, want prefix %q", i+1, lines[i], w)
		}
	}
	if !strings.HasSuffix(lines[1], "[long, 0.8 KB: baton read 2]") {
		t.Fatalf("long post = %q", lines[1])
	}
	if !strings.HasSuffix(lines[2], "x…") || len([]rune(lines[2])) > 140 {
		t.Fatalf("a long first line was not cut: %q", lines[2])
	}

	only := func(args ...string) string {
		t.Helper()
		var seqs []string
		for _, l := range strings.Split(strings.TrimSpace(h.ok(append([]string{"log"}, args...)...)), "\n") {
			if l != "" {
				seqs = append(seqs, strings.Fields(l)[0])
			}
		}
		return strings.Join(seqs, " ")
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--from", "engineer"}, "#2"},
		{[]string{"--to", "engineer"}, "#1 #3"}, // @all counts
		{[]string{"--to", "you"}, "#2"},
		{[]string{"--grep", "CART"}, "#1"},
		{[]string{"--since", "1"}, "#2 #3"},
		{[]string{"-n", "1"}, "#3"},
		{[]string{"-n", "0", "--from", "you", "--grep", "standup"}, "#3"},
		{[]string{"--from", "engineer", "--to", "pm", "--grep", "nothing like this"}, ""},
		{[]string{"--to", "all"}, "#3"},
	} {
		if got := only(tc.args...); got != tc.want {
			t.Errorf("log %v = %q, want %q", tc.args, got, tc.want)
		}
	}

	var posts []crew.Post
	if err := json.Unmarshal([]byte(h.ok("log", "--json", "--from", "engineer")), &posts); err != nil || len(posts) != 1 || posts[0].Att == "" {
		t.Fatalf("json = %+v, %v", posts, err)
	}
	if out := h.ok("log", "--json", "--grep", "nothing like this"); out != "[]\n" {
		t.Fatalf("empty json = %q", out)
	}
	if _, errs, code := h.run("log", "3"); code != 1 || !strings.Contains(errs, "baton read 3") {
		t.Fatalf("log 3: exit %d, %s", code, errs)
	}
	// A name not in the crew gets a note but still filters, without matching @all posts by --to.
	for _, args := range [][]string{{"--to", "egnineer"}, {"--from", "nobody"}, {"--from", "all"}} {
		out, errs, code := h.run(append([]string{"log"}, args...)...)
		if code != 0 || out != "" || !strings.Contains(errs, "is not in the crew now; members: engineer, pm") {
			t.Errorf("log %v: exit %d, %q, %s", args, code, out, errs)
		}
	}
	if _, errs, code := h.run("log", "-n", "-3"); code != 1 || !strings.Contains(errs, "-n -3") {
		t.Fatalf("log -n -3: exit %d, %s", code, errs)
	}
}

func TestLogReadsTheMirrorUnderTheOutbox(t *testing.T) {
	h, s, _, c := remoteHarness(t)
	ctx := context.Background()
	if _, err := s.Post(ctx, c, "pm", "@lap rebase on main"); err != nil {
		t.Fatal(err)
	}
	if out := h.ok("log"); out != "" {
		t.Fatalf("log before the mirror = %q", out)
	}
	s.Mirror(ctx, c, "lap")
	if out := h.ok("log"); !strings.Contains(out, "#1 ") || !strings.Contains(out, "pm -> lap: @lap rebase on main") {
		t.Fatalf("log on lap = %q", out)
	}
}

func TestLogLineFitsWideTextInColumns(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	p := crew.Post{Seq: 1, From: "pm", To: []string{"you"}, Text: strings.Repeat("貓", 150), At: now}
	line := logLine(p, now)
	_, text, _ := strings.Cut(line, ": ")
	if want := strings.Repeat("貓", logWidth/2) + "…"; text != want {
		t.Fatalf("text = %q (%d runes), want %d wide runes and …", text, len([]rune(text)), logWidth/2)
	}
	mixed, cut := fitColumns("ab貓c", 3)
	if mixed != "ab" || !cut {
		t.Fatalf("fitColumns = %q, %v", mixed, cut)
	}
	if s, cut := fitColumns("short", 10); s != "short" || cut {
		t.Fatalf("fitColumns short = %q, %v", s, cut)
	}
}

func TestClockAddsTheDateForOtherDays(t *testing.T) {
	now := time.Date(2026, 12, 13, 22, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 12, 13, 9, 5, 0, 0, time.Local), "09:05"},
		{time.Date(2026, 12, 12, 23, 59, 0, 0, time.Local), "Dec 12 23:59"},
		{time.Date(2025, 12, 13, 9, 5, 0, 0, time.Local), "2025-12-13 09:05"},
	} {
		if got := clock(tc.at, now); got != tc.want {
			t.Errorf("clock(%v) = %q, want %q", tc.at, got, tc.want)
		}
	}
}
