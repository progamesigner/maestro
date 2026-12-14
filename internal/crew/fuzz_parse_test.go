package crew

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/progamesigner/maestro/internal/hc"
)

// FuzzMentions feeds any text to the @name parser and to the check every post goes through.
func FuzzMentions(f *testing.F) {
	for _, s := range []string{
		"@engineer the cart is yours", "@engineer, @qa: review", "@all done", "@you decide", "@", "@,", "@:",
		"@@engineer", "  @engineer\t@engineer x", "@engineer @qa x", "@engineer's turn", "hi @engineer",
		"@ENGINEER x", "@zed x", "@engineer @zed x", "@all\n@you\nx",
	} {
		f.Add(s)
	}
	c := &Crew{ID: "abcdef", Lead: "pm", Members: map[string]*Member{
		"pm": {Name: "pm"}, "engineer": {Name: "engineer"}, "qa": {Name: "qa"},
	}}
	f.Fuzz(func(t *testing.T, text string) {
		to := Recipients(text)
		for i, n := range to {
			if slices.Contains(to[:i], n) {
				t.Fatalf("Recipients(%q) lists %q twice", text, n)
			}
			if strings.ContainsFunc(n, unicode.IsSpace) {
				t.Fatalf("Recipients(%q) gave %q, which holds white space", text, n)
			}
		}
		got, err := c.CheckPost("pm", text)
		if err != nil {
			return
		}
		if len(got) == 0 {
			t.Fatalf("CheckPost(%q) accepted a post to nobody", text)
		}
		for _, n := range got {
			if n != "all" && n != You && c.Members[n] == nil {
				t.Fatalf("CheckPost(%q) accepted a post to %q", text, n)
			}
		}
	})
}

// FuzzValidGlob checks that a pattern ValidGlob accepts is safe to use later: it stays valid once stored in
// its clean form, and path.Match never fails on any of its parts, whatever the name.
func FuzzValidGlob(f *testing.F) {
	for _, s := range []string{"src/ui/**", "a[", "a[]", "[a-", "\\", "a/\\", "[^]", "[]a]", "**/[!x]", "x[\\]]", "./a//b/", "a/[b-a]/c"} {
		f.Add(s, "src/ui/x")
	}
	f.Fuzz(func(t *testing.T, glob, name string) {
		if ValidGlob(glob) != nil {
			return
		}
		g := cleanPath(glob)
		if err := ValidGlob(g); err != nil {
			t.Fatalf("ValidGlob accepts %q but not its clean form %q: %v", glob, g, err)
		}
		for _, part := range strings.Split(g, "/") {
			for _, seg := range append(strings.Split(name, "/"), "", "a", "]", "\\") {
				if _, err := path.Match(part, seg); err != nil {
					t.Fatalf("ValidGlob accepts %q, but part %q fails on %q: %v", glob, part, seg, err)
				}
			}
		}
		Match(glob, name)
	})
}

// mayPost tells whether op o can make post p: a cue its cleaned text, a pass or a task op a notice naming
// who it is for or the task, and no other op a post at all. The hub does not mark a remote notice as one;
// that only matters for posts from you, which never come through an outbox.
func mayPost(o Op, p Post) bool {
	switch o.Op {
	case OpCue:
		var a CueArgs
		json.Unmarshal(o.Args, &a)
		return !p.Notice && (p.Att != "" || strings.TrimSpace(refCleanText(a.Text)) == p.Text)
	case OpPass:
		var a PassArgs
		json.Unmarshal(o.Args, &a)
		return a.To != "" && strings.Contains(p.Text, "@"+a.To)
	case OpTaskAdd, OpTaskClaim, OpTaskDone, OpTaskDrop, OpTaskGive, OpTaskReopen:
		var a TaskArgs
		json.Unmarshal(o.Args, &a)
		return strings.Contains(p.Text, "task #") && (o.Op != OpTaskAdd || a.To != "" && strings.Contains(p.Text, "@"+a.To))
	}
	return false
}

// FuzzOutboxDecode hands the hub any output from `baton outbox wait` on lap. Whatever it holds, the hub must
// not crash, must apply each op number at most once, and must post only what lap's ops carry.
func FuzzOutboxDecode(f *testing.F) {
	for _, s := range []string{
		`[]`, `null`, `{}`, `[{"n":1,"op":"cue","args":{"text":"@engineer hi"}}]`,
		`[{"n":1,"op":"cue","args":{"text":"@engineer a"}},{"n":1,"op":"lease","args":{"glob":"src/**","ttl":"1h"}}]`,
		`[{"n":2,"op":"lease","args":{"glob":"src/**","ttl":"1h"}},{"n":2,"op":"unlease","args":{}}]`,
		`[{"n":-1,"op":"cue","args":{"text":"@pm x"}},{"n":0,"op":"pass","args":{"to":"pm"}}]`,
		`[{"n":3,"op":"cue","args":null},{"n":4,"op":"nope","args":[]},{"n":5,"op":"lease","args":{"glob":"[","ttl":"-1h"}}]`,
		`[{"n":9007199254740993,"op":"cue","args":{"text":"@pm big"}}]`,
		// The hub stores cleaned text: CRLF becomes LF, controls, bidi and bytes that are not UTF-8 go.
		`[{"n":1,"op":"cue","args":{"text":"@engineer a\r\nb"}}]`,
		`[{"n":1,"op":"cue","args":{"text":"@engineer \u001b[31mred\u202e\u2028x"}}]`,
		"[{\"n\":1,\"op\":\"cue\",\"args\":{\"text\":\"@engineer bad \xff byte\"}}]",
		// Task ops and pass post notices.
		`[{"n":1,"op":"task-add","args":{"title":"Review","to":"engineer"}},{"n":2,"op":"task-add","args":{"title":"Open"}}]`,
		`[{"n":1,"op":"task-add","args":{"title":"Mine","to":"lap"}},{"n":2,"op":"task-done","args":{"n":1,"note":"ok"}},` +
			`{"n":3,"op":"task-reopen","args":{"n":1,"note":"again"}}]`,
		`[{"n":1,"op":"task-add","args":{"title":"Mine","to":"lap"}},{"n":2,"op":"task-give","args":{"n":1,"to":"engineer"}},` +
			`{"n":3,"op":"task-add","args":{"title":"Open"}},{"n":4,"op":"task-claim","args":{"n":2}},{"n":5,"op":"task-drop","args":{"n":2}},` +
			`{"n":6,"op":"pass","args":{"to":"engineer"}}]`, // lap does not lead: give and pass are refused
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, out []byte) {
		s, hub, c, _ := remoteCrew(t)
		ctx := context.Background()
		hub.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
			return hc.ExecResult{Stdout: out}, nil
		}
		var ops []Op
		if json.Unmarshal(out, &ops) != nil {
			ops = nil
		}
		s.Drain(ctx, c, "lap", "lap")
		before, _ := s.Posts(ctx, c, 0)
		s.Drain(ctx, c, "lap", "lap") // the same output again, as when an ack did not reach lap
		posts, err := s.Posts(ctx, c, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(posts) != len(before) {
			t.Fatalf("draining the same output again posted %d more", len(posts)-len(before))
		}
		keys := map[string]bool{}
		for _, p := range posts {
			if keys[p.Op] {
				t.Fatalf("op %s posted twice", p.Op)
			}
			keys[p.Op] = true
			n, err := strconv.Atoi(strings.TrimPrefix(p.Op, "lap#"))
			if err != nil || !strings.HasPrefix(p.Op, "lap#") {
				t.Fatalf("posted %+v under no op of lap", p)
			}
			if !slices.ContainsFunc(ops, func(o Op) bool { return o.N == n && mayPost(o, p) }) {
				t.Fatalf("posted %+v, which op #%d of %s cannot make", p, n, out)
			}
		}
		rec, _, _ := get[applied](ctx, hub, appliedDoc(c.ID))
		applied := map[int]int{}
		for _, f := range rec.Members["lap"].failedOrNil() {
			applied[f.N]++
			if applied[f.N] > 1 {
				t.Fatalf("op #%d was refused twice", f.N)
			}
		}
		c2, _ := s.Load(ctx, c.ID)
		for _, l := range c2.Live(time.Now()) {
			if err := ValidGlob(l.Glob); err != nil {
				t.Fatalf("stored lease %q: %v", l.Glob, err)
			}
		}
		// An op number names one op: the hub must end as if it had seen only the first op of each number.
		var first []Op
		for _, o := range ops {
			if !slices.ContainsFunc(first, func(p Op) bool { return p.N == o.N }) {
				first = append(first, o)
			}
		}
		if len(first) == len(ops) {
			return
		}
		want, _ := json.Marshal(first)
		s2, hub2, c3, _ := remoteCrew(t)
		hub2.ExecFunc = func(context.Context, hc.ExecSpec) (hc.ExecResult, error) {
			return hc.ExecResult{Stdout: want}, nil
		}
		s2.Drain(ctx, c3, "lap", "lap")
		if got, exp := outcome(t, s, c.ID), outcome(t, s2, c3.ID); got != exp {
			t.Fatalf("ops with repeated numbers\ngot:  %s\nwant: %s", got, exp)
		}
	})
}

// outcome is the lead, the leases and the posts of a crew, without its id.
func outcome(t *testing.T, s *Store, id string) string {
	t.Helper()
	ctx := context.Background()
	c, err := s.Load(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	posts, _ := s.Posts(ctx, c, 0)
	var texts []string
	for _, p := range posts {
		texts = append(texts, p.Op+" "+p.Text)
	}
	b, _ := json.Marshal(map[string]any{"lead": c.Lead, "leases": c.Live(t0), "posts": texts})
	return string(b)
}

func (m *appliedMember) failedOrNil() []Failed {
	if m == nil {
		return nil
	}
	return m.Failed
}
