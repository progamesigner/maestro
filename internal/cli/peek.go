package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
	"github.com/progamesigner/maestro/internal/hc"
)

func init() { commands["peek"] = (*runner).peek }

func (r *runner) peek(args []string) error {
	fs, id := r.flags("peek")
	n := fs.Int("lines", 40, "how many of the last lines to show")
	asJSON := fs.Bool("json", false, "print JSON")
	c, m, err := r.member(fs, id, args)
	if err != nil {
		return err
	}
	if *n < 1 {
		return errors.New("--lines must be at least 1")
	}
	*n = min(*n, maxPeekLines)
	if m.Terminal == "" {
		return fmt.Errorf("%s has no terminal", m.Name)
	}
	call := m.Terminal
	addr := call
	t, err := r.core.Get(r.ctx, call)
	var he *hc.Error
	kind := ""
	if errors.As(err, &he) {
		kind = he.Kind
	}
	notFound := kind == "not_found"
	switch {
	case notFound || (err == nil && t.State != "live"):
		if m.Cwd == "" {
			return fmt.Errorf("%s is gone (%s ended); restart its agent yourself", m.Name, m.Terminal)
		}
		return fmt.Errorf("%s is gone (%s ended); start it again with baton revive %s", m.Name, m.Terminal, m.Name)
	case err != nil:
		return err
	}
	// Only show a terminal that says it is this member, so a wrong address never reveals someone else's screen.
	if t.Labels[crew.LabelCrew] != c.ID || t.Labels[crew.LabelMember] != m.Name {
		if t.Labels[crew.LabelCrew] == "" && t.Labels[crew.LabelMember] == "" {
			return fmt.Errorf("%s at %s carries no maestro labels (labeling it may have failed when it joined); not showing it", m.Name, addr)
		}
		return fmt.Errorf("%s belongs to %s of ensemble %s, not to %s; not showing it", addr, t.Labels[crew.LabelMember], t.Labels[crew.LabelCrew], m.Name)
	}
	text, err := r.core.Read(r.ctx, call, *n)
	if err != nil {
		return err
	}
	lines := lastLines(text, *n)
	if *asJSON {
		return json.NewEncoder(r.Stdout).Encode(struct {
			Member   string   `json:"member"`
			Terminal string   `json:"terminal"`
			Status   string   `json:"status"`
			Lines    []string `json:"lines"`
		}{m.Name, m.Terminal, t.StatusWord(), lines})
	}
	// A screen is text the member controls, so every line is prefixed, as a post's body is, and none passes for a post.
	for _, l := range strings.Split(crew.Clean(strings.Join(lines, "\n")), "\n") {
		fmt.Fprintln(r.Stdout, crew.Continuation+l)
	}
	return nil
}

// lastLines returns at most n lines of text, without trailing blank lines.
func lastLines(text string, n int) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	if lines == nil {
		lines = []string{}
	}
	return lines
}

// maxPeekLines bounds how much history peek asks the core for.
const maxPeekLines = 2000
