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
	if m.Terminal == "" {
		return fmt.Errorf("%s has no terminal", m.Name)
	}
	addr := r.reach(c, m)
	t, err := r.core.Get(r.ctx, addr)
	var he *hc.Error
	if (errors.As(err, &he) && he.Kind == "not_found") || (err == nil && t.State != "live") {
		if m.Cwd == "" {
			return fmt.Errorf("%s is gone (%s ended); restart its agent yourself", m.Name, m.Terminal)
		}
		return fmt.Errorf("%s is gone (%s ended); start it again with baton revive %s", m.Name, m.Terminal, m.Name)
	}
	if err != nil {
		return err
	}
	text, err := r.core.Read(r.ctx, addr, *n)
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
	for _, l := range lines {
		fmt.Fprintln(r.Stdout, l)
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

// reach turns a member's terminal address, which is relative to the hub, into one this machine's core can use.
// Off the hub, a member on this machine is a local tN, and a member on the hub is <hub>/tN.
func (r *runner) reach(c *crew.Crew, m *crew.Member) string {
	hub := r.Getenv("MAESTRO_HUB")
	if hub == "" && r.Getenv("MAESTRO_OUTBOX") != "1" {
		return m.Terminal
	}
	machine := crew.MachineOf(m.Terminal)
	if me := c.Members[r.me(c)]; me != nil && machine != "" && crew.MachineOf(me.Terminal) == machine {
		return strings.TrimPrefix(m.Terminal, machine+"/")
	}
	if machine == "" && hub != "" {
		return hub + "/" + m.Terminal
	}
	return m.Terminal
}
