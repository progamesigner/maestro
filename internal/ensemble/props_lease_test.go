package ensemble

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// refRegexp is a reference for lease globs written independently of Match: the cleaned glob becomes a regular
// expression over the path written as "/seg/seg". `**` as a whole segment is any number of segments; other
// segments follow path.Match, whose `*`, `?` and classes never cross a slash. A glob without wildcards is a
// literal that also covers everything under it.
func refRegexp(glob string) (*regexp.Regexp, error) {
	g := refClean(glob)
	if !strings.ContainsAny(g, "*?[") {
		return regexp.Compile("^" + regexp.QuoteMeta("/"+g) + "(?s:/.*)?$") // file names may hold newlines
	}
	var re strings.Builder
	re.WriteString("^")
	for _, part := range strings.Split(g, "/") {
		if part == "**" {
			re.WriteString("(?:/[^/]*)*")
			continue
		}
		seg, err := segRegexp(part)
		if err != nil {
			return nil, err
		}
		re.WriteString("/" + seg)
	}
	re.WriteString("$")
	return regexp.Compile(re.String())
}

// refClean is the clean form of a pattern or path: surrounding white space and redundant parts removed,
// repeated until stable, relative to the repository root.
func refClean(p string) string {
	for prev := ""; prev != p; {
		prev, p = p, strings.TrimPrefix(path.Clean("/"+strings.TrimSpace(p)), "/")
	}
	return p
}

// segRegexp translates one path.Match pattern segment.
func segRegexp(p string) (string, error) {
	var out strings.Builder
	rs := []rune(p)
	esc := func(i int) (rune, int, error) {
		if i >= len(rs) {
			return 0, i, fmt.Errorf("%q ends early", p)
		}
		if rs[i] == '\\' {
			if i+1 >= len(rs) {
				return 0, i, fmt.Errorf("%q ends in a backslash", p)
			}
			return rs[i+1], i + 2, nil
		}
		if rs[i] == '-' || rs[i] == ']' {
			return 0, i, fmt.Errorf("%q has a bad class", p)
		}
		return rs[i], i + 1, nil
	}
	for i := 0; i < len(rs); {
		switch rs[i] {
		case '*':
			out.WriteString("[^/]*")
			i++
		case '?':
			out.WriteString("[^/]")
			i++
		case '\\':
			if i+1 >= len(rs) {
				return "", fmt.Errorf("%q ends in a backslash", p)
			}
			out.WriteString(regexp.QuoteMeta(string(rs[i+1])))
			i += 2
		case '[':
			i++
			neg := i < len(rs) && rs[i] == '^'
			if neg {
				i++
			}
			var items []string
			for n := 0; ; n++ {
				if i < len(rs) && rs[i] == ']' && n > 0 {
					i++
					break
				}
				lo, j, err := esc(i)
				if err != nil {
					return "", err
				}
				hi := lo
				if j < len(rs) && rs[j] == '-' {
					if hi, j, err = esc(j + 1); err != nil {
						return "", err
					}
				}
				i = j
				if lo <= hi { // an inverted range matches nothing
					items = append(items, fmt.Sprintf(`\x{%x}-\x{%x}`, lo, hi))
				}
			}
			switch {
			case neg:
				out.WriteString("[^/" + strings.Join(items, "") + "]")
			case len(items) == 0:
				out.WriteString(`[^\x00-\x{10FFFF}]`)
			default:
				out.WriteString("[" + strings.Join(items, "") + "]")
			}
		default:
			out.WriteString(regexp.QuoteMeta(string(rs[i])))
			i++
		}
	}
	return out.String(), nil
}

// outsideRepo reports whether a path names something outside the repository it is relative to: it is absolute,
// or walking its parts from the root climbs above the root at some point.
func outsideRepo(name string) bool {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, "/") {
		return true
	}
	depth := 0
	for _, seg := range strings.Split(name, "/") {
		switch seg {
		case "", ".":
		case "..":
			if depth--; depth < 0 {
				return true
			}
		default:
			depth++
		}
	}
	return false
}

func checkMatch(t *testing.T, glob, name string) {
	t.Helper()
	if ValidGlob(glob) != nil || !utf8.ValidString(glob) {
		return
	}
	re, err := refRegexp(glob)
	if err != nil {
		t.Fatalf("ValidGlob accepted %q, which the reference rejects: %v", glob, err)
	}
	got := Match(glob, name)
	if outsideRepo(name) {
		if got {
			t.Fatalf("Match(%q, %q): a lease covers a path outside the repository", glob, name)
		}
		return
	}
	n := refClean(name)
	if want := re.MatchString("/" + n); got != want {
		t.Fatalf("Match(%q, %q) = %v, the reference (%s) says %v", glob, name, got, re, want)
	}
}

var matchSeeds = []struct{ glob, name string }{
	{"src/ui/**", "src/ui/cart.tsx"},
	{"src/ui/**", "src/ui"},
	{"src/ui/**", "src/uix/a"},
	{"**/*.go", "a/b/c.go"},
	{"**", "x"},
	{"a/**/b", "a/b"},
	{"a/**/b", "a/x/y/b"},
	{"a/**/**/b", "a/b"},
	{"src/*/x", "src/a/b/x"},
	{"[a-c]?", "b1"},
	{"[^a]*", "abc"},
	{"[\\]x]", "]"},
	{`\*`, "*"},
	{"src", "src/x"},
	{"./src//ui/", "src/ui/a"},
	{"src/ui/**", "../src/ui/a"},
	{"src/ui/**", "/src/ui/a"},
	{"**", "../x"},
	{"x", "a/../../x"},
	{"é?", "éñ"},
	{"*", "\xff"},
	{"[z-a]", "q"},
}

// TestMatchAgreesWithReference runs the seeds and every pairing of a small alphabet of segments.
func TestMatchAgreesWithReference(t *testing.T) {
	for _, s := range matchSeeds {
		checkMatch(t, s.glob, s.name)
	}
	globParts := []string{"a", "b", "*", "**", "?", "[ab]", "a*", ".."}
	nameParts := []string{"a", "b", "ab", ".", "..", ""}
	var globs, names []string
	for _, x := range globParts {
		for _, y := range globParts {
			globs = append(globs, x, x+"/"+y, x+"/"+y+"/b")
		}
	}
	for _, x := range nameParts {
		for _, y := range nameParts {
			for _, z := range nameParts {
				names = append(names, x+"/"+y+"/"+z)
			}
		}
	}
	for _, g := range globs {
		for _, n := range names {
			checkMatch(t, g, n)
		}
	}
}

// TestMatchFollowsTheReadme pins the examples the README gives for lease patterns.
func TestMatchFollowsTheReadme(t *testing.T) {
	for _, c := range []struct {
		glob, name string
		want       bool
	}{
		{"src/ui/**", "src/ui", true},
		{"src/ui/**", "src/ui/a/b.tsx", true},
		{"src/ui/**", "src/uix", false},
		{"src/*.go", "src/a/b.go", false},
		{"src/ui", "src/ui/cart.tsx", true},
		{"src/ui", "src/uix", false},
		{"src/ui/**", "../src/ui/a", false},
	} {
		if got := Match(c.glob, c.name); got != c.want {
			t.Errorf("Match(%q, %q) = %v, the README says %v", c.glob, c.name, got, c.want)
		}
	}
}

func FuzzMatch(f *testing.F) {
	for _, s := range matchSeeds {
		f.Add(s.glob, s.name)
	}
	f.Fuzz(checkMatch)
}
