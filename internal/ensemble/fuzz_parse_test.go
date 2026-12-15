package ensemble

import (
	"path"
	"slices"
	"strings"
	"testing"
	"unicode"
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
	c := &Ensemble{ID: "abcdef", Conductor: "pm", Players: map[string]*Player{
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
			if n != "all" && n != You && c.Players[n] == nil {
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
