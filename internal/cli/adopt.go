package cli

import (
	"fmt"
	"regexp"

	"github.com/progamesigner/maestro/internal/ensemble"
)

var localTerminal = regexp.MustCompile("^t[0-9a-z]+$")

func (r *runner) existingAgent(addr string) (string, error) {
	if !localTerminal.MatchString(addr) {
		return "", fmt.Errorf("--conduct-terminal needs a terminal ID on this machine, such as t8")
	}
	t, err := r.core.Get(r.ctx, addr)
	if err != nil {
		return "", err
	}
	if t.Address != addr || t.State != "live" || (t.StatusWord() != "idle" && t.StatusWord() != "done") || t.Status.App == "" {
		return "", fmt.Errorf("choose a live idle or done agent instead of %s", addr)
	}
	for _, key := range []string{ensemble.LabelEnsemble, ensemble.LabelPlayer, ensemble.LabelKind, ensemble.LabelRole} {
		if t.Labels[key] != "" {
			return "", fmt.Errorf("terminal %s already belongs to Maestro", addr)
		}
	}
	if t.Status.App == "claude-code" {
		return "claude", nil
	}
	return ensemble.Flat(t.Status.App), nil
}

// Check after publication so two concurrent inits cannot both claim the same terminal.
func (r *runner) checkAdoption(id string, m *ensemble.Player) error {
	ids, err := r.st.Open(r.ctx)
	if err != nil {
		return err
	}
	for _, other := range ids {
		if other == id {
			continue
		}
		c, err := r.st.Load(r.ctx, other)
		if err != nil {
			return err
		}
		if c.PlayerAt(m.Terminal) != nil {
			return fmt.Errorf("terminal %s already belongs to ensemble %s", m.Terminal, other)
		}
	}
	app, err := r.existingAgent(m.Terminal)
	if err != nil {
		return err
	}
	if app != m.Agent {
		return fmt.Errorf("agent in %s changed; choose it again", m.Terminal)
	}
	return nil
}
