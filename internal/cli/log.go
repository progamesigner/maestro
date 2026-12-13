package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
)

func init() { commands["log"] = (*runner).log }

// logWidth caps the text shown for one post, so each post stays on one line.
const logWidth = 100

// log prints the board for a person: one line per post, oldest first. Under MAESTRO_OUTBOX it reads the mirror,
// like every read.
func (r *runner) log(args []string) error {
	fs, id := r.flags("log")
	from := fs.String("from", "", "only posts from this member (or you)")
	to := fs.String("to", "", "only posts addressed to this member (or you), @all included")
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
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	needle := strings.ToLower(*grep)
	posts, err := r.st.Recent(r.ctx, c, *since, *n, func(p crew.Post) bool {
		return (*from == "" || p.From == *from) &&
			(*to == "" || p.Addressed(*to)) &&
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
	for _, p := range posts {
		fmt.Fprintln(r.Stdout, logLine(p))
	}
	return nil
}

// logLine is one post as `#12 10:41 pm -> engineer, qa: first line`. A long post ends with its size and the
// command that prints it.
func logLine(p crew.Post) string {
	text, rest, _ := strings.Cut(p.Text, "\n")
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) > logWidth {
		text = string(r[:logWidth]) + "…"
	} else if strings.TrimSpace(rest) != "" {
		text += " …"
	}
	line := fmt.Sprintf("#%d %s %s -> %s: %s", p.Seq, p.At.Local().Format("15:04"), p.From, strings.Join(p.To, ", "), text)
	if p.Att != "" {
		line += fmt.Sprintf(" [long, %.1f KB: baton read %d]", float64(p.Size)/1024, p.Seq)
	}
	return line
}
