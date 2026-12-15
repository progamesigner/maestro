package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/progamesigner/maestro/internal/ensemble"
	"github.com/progamesigner/maestro/internal/hc"
)

func (r *runner) peek(args []string) error {
	fs, id := r.flags("peek")
	n := fs.Int("lines", 40, "how many of the last lines to show")
	asJSON := fs.Bool("json", false, "print JSON")
	c, m, err := r.player(fs, id, args)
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
	addr := m.Terminal
	t, err := r.core.Get(r.ctx, addr)
	he, ok := errors.AsType[*hc.Error](err)
	switch {
	case (ok && he.Kind == "not_found") || (err == nil && t.State != "live"):
		if m.Cwd == "" {
			return fmt.Errorf("%s is gone (%s ended); restart its agent yourself", m.Name, m.Terminal)
		}
		return fmt.Errorf("%s is gone (%s ended); start it again with baton revive %s", m.Name, m.Terminal, m.Name)
	case err != nil:
		return err
	}
	// Only show a terminal that says it is this player, so a wrong address never reveals someone else's screen.
	if t.Labels[ensemble.LabelEnsemble] != c.ID || t.Labels[ensemble.LabelPlayer] != m.Name {
		if t.Labels[ensemble.LabelEnsemble] == "" && t.Labels[ensemble.LabelPlayer] == "" {
			return fmt.Errorf("%s at %s carries no maestro labels (labeling it may have failed when it joined); not showing it", m.Name, addr)
		}
		return fmt.Errorf("%s belongs to %s of ensemble %s, not to %s; not showing it", addr, t.Labels[ensemble.LabelPlayer], t.Labels[ensemble.LabelEnsemble], m.Name)
	}
	text, err := r.core.Read(r.ctx, addr, *n)
	if err != nil {
		return err
	}
	lines := lastLines(text, *n)
	if *asJSON {
		return json.NewEncoder(r.Stdout).Encode(struct {
			Player   string   `json:"player"`
			Terminal string   `json:"terminal"`
			Status   string   `json:"status"`
			Lines    []string `json:"lines"`
		}{m.Name, m.Terminal, t.StatusWord(), lines})
	}
	// A screen is text the player controls, so every line is prefixed, as a post's body is, and none passes for a post.
	for _, l := range strings.Split(ensemble.Clean(strings.Join(lines, "\n")), "\n") {
		fmt.Fprintln(r.Stdout, ensemble.Continuation+l)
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
