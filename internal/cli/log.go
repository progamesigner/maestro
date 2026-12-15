package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
)

func init() { commands["log"] = (*runner).log }

// logWidth caps the terminal columns of the text shown for one post, so it stays on one line.
const logWidth = 100

// log prints the board for a person: one line per post, oldest first. Under MAESTRO_OUTBOX it reads the mirror,
// like every read.
func (r *runner) log(args []string) error {
	fs, id := r.flags("log")
	from := fs.String("from", "", "only posts from this player (or you)")
	to := fs.String("to", "", "only posts addressed to this player (or you), @all included; all gives only @all posts")
	since := fs.Int("since", 0, "only posts after this number")
	grep := fs.String("grep", "", "only posts whose text contains this, ignoring case; long posts match on their summary")
	n := fs.Int("n", 50, "show the newest N matching posts; 0 shows all")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("baton log takes no arguments; to read post %s use baton read %[1]s", pos[0])
	}
	if *n < 0 {
		return fmt.Errorf("-n %d: give a number of posts, or 0 for all", *n)
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	// A name not in the crew may be a removed member whose posts are still on the board: note it, still filter.
	formerTo := false
	for _, f := range []struct{ flag, name string }{{"--from", *from}, {"--to", *to}} {
		known := f.name == "" || f.name == crew.You || c.Members[f.name] != nil || (f.flag == "--to" && f.name == "all")
		if !known {
			fmt.Fprintf(r.Stderr, "%s %s: %[2]s is not in the ensemble now; players: %s\n", f.flag, f.name, strings.Join(c.MemberNames(), ", "))
			formerTo = formerTo || f.flag == "--to"
		}
	}
	needle := strings.ToLower(*grep)
	posts, err := r.st.Recent(r.ctx, c, *since, *n, func(p crew.Post) bool {
		return (*from == "" || p.From == *from) &&
			// so a typo in --to does not list every @all post
			(*to == "" || (formerTo && slices.Contains(p.To, *to)) || (!formerTo && p.Addressed(*to))) &&
			(needle == "" || strings.Contains(strings.ToLower(p.Text), needle))
	})
	if err != nil {
		return err
	}
	if *asJSON {
		if posts == nil {
			posts = []crew.Post{}
		}
		return json.NewEncoder(r.Stdout).Encode(posts)
	}
	now := r.now()
	for _, p := range posts {
		fmt.Fprintln(r.Stdout, logLine(p, now))
	}
	return nil
}

// logLine is one post as `#12 10:41 pm -> engineer, qa: first line`. A long post ends with its size and the
// command that prints it.
func logLine(p crew.Post, now time.Time) string {
	text, rest, _ := strings.Cut(p.Text, "\n")
	text = strings.TrimSpace(text)
	if cut, ok := fitColumns(text, logWidth); ok {
		text = cut + "…"
	} else if strings.TrimSpace(rest) != "" {
		text += " …"
	}
	line := fmt.Sprintf("#%d %s %s -> %s: %s", p.Seq, clock(p.At, now), crew.Flat(p.From), crew.Flat(strings.Join(p.To, ", ")), crew.Flat(text))
	if p.Att != "" {
		line += fmt.Sprintf(" [long, %.1f KB: baton read %d]", float64(p.Size)/1024, p.Seq)
	}
	return line
}

// clock is when a post was made, in local time: the time alone today, with the date on other days.
func clock(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	switch {
	case at.YearDay() == now.YearDay() && at.Year() == now.Year():
		return at.Format("15:04")
	case at.Year() == now.Year():
		return at.Format("Jan 2 15:04")
	}
	return at.Format("2006-01-02 15:04")
}

// fitColumns cuts text to at most width terminal columns, counting wide East Asian characters as two.
// It reports whether it cut anything.
func fitColumns(text string, width int) (string, bool) {
	cols := 0
	for i, r := range text {
		if cols += runeWidth(r); cols > width {
			return text[:i], true
		}
	}
	return text, false
}

// wideRanges are the common double-width blocks: Hangul Jamo, CJK and Yi, Hangul syllables, CJK compatibility,
// fullwidth forms, emoji and the supplementary ideographic planes.
var wideRanges = [][2]rune{
	{0x1100, 0x115F}, {0x2E80, 0x303E}, {0x3041, 0x33FF}, {0x3400, 0x4DBF}, {0x4E00, 0x9FFF}, {0xA000, 0xA4CF},
	{0xAC00, 0xD7A3}, {0xF900, 0xFAFF}, {0xFE30, 0xFE4F}, {0xFF00, 0xFF60}, {0xFFE0, 0xFFE6},
	{0x1F300, 0x1F64F}, {0x1F900, 0x1F9FF}, {0x20000, 0x3FFFD},
}

func runeWidth(r rune) int {
	if slices.ContainsFunc(wideRanges, func(w [2]rune) bool { return r >= w[0] && r <= w[1] }) {
		return 2
	}
	return 1
}
