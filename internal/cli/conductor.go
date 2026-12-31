package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/progamesigner/maestro/internal/ensemble"
)

// conductorOpts are the init flags that start an agent to conduct.
type conductorOpts struct {
	source                        sourcePlan
	agent, model, name, role, cwd string
	noHooks, noCourier            bool
	maxPlayers                    int
	notes                         io.Writer // where to say which hooks it installed
}

// initConductor starts an ensemble with one new agent conducting it. The conductor adds the other players.
// Once the agent runs, it returns it even when a later step fails; if it fails to start, it closes the ensemble.
func (r *runner) initConductor(title, goal string, o conductorOpts) (initDone, error) {
	var done initDone
	var missing []string
	if title == "" {
		missing = append(missing, "--title")
	}
	if goal == "" {
		missing = append(missing, "--goal (the conductor's first post carries it)")
	}
	if len(missing) > 0 {
		return done, fmt.Errorf(`--conductor needs %s; for example: baton init --conductor %s --title "Checkout revamp" --goal "Ship the cart behind a flag"`,
			strings.Join(missing, " and "), o.agent)
	}
	m := ensemble.Player{Name: o.name, Agent: o.agent, Model: o.model, Role: o.role, Mode: ensemble.Shared}
	if _, err := ensemble.AgentArgv(m.Agent, m.Model, ""); err != nil {
		return done, err
	}
	if err := m.Check(); err != nil {
		return done, err
	}
	cwd, err := r.abs(o.cwd)
	if err != nil {
		return done, err
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return done, fmt.Errorf("--cwd %s is not a folder here", cwd)
	}
	if !o.noHooks {
		r.ensureHooks(cwd, m.Agent == "claude", o.notes)
	}
	c, err := r.st.InitWith(r.ctx, ensemble.InitOptions{Title: title, Goal: goal, Conductor: ensemble.You, Repo: cwd, MaxPlayers: o.maxPlayers, TaskSource: o.source.Source, SourceItems: o.source.Items})
	if err != nil {
		return done, err
	}
	briefs := *c
	briefs.Conductor = m.Name                   // the brief names the conductor it will be
	var started []ensemble.Player               // a failed spawn ends its own terminal
	got, err := r.spawn(&briefs, m, cwd, false) // the hooks went in above
	if err == nil {
		started = append(started, got)
		_, err = r.st.Pass(r.ctx, c.ID, ensemble.You, m.Name)
	}
	if err != nil {
		return done, r.abandon(c, started, m.Name, err)
	}
	fmt.Fprintf(r.Stdout, "Ensemble %s (%s) started, conducted by %s.\n", c.ID, ensemble.Flat(c.Title), m.Name)
	done = initDone{id: c.ID, title: c.Title, conductor: m.Name, players: []ensemble.Player{got}}
	if !o.noCourier {
		done.courier = r.launchCourier(c.ID)
	}
	if c, err = r.st.Load(r.ctx, c.ID); err != nil {
		return done, fmt.Errorf("ensemble %s runs, but reading it back for the goal post failed: %w", done.id, err)
	}
	// An agent may start an ensemble of its own. It posts as you, since it is not a player here, but says who it is.
	via, by := r.terminalID(), ""
	if t, err := r.core.Get(r.ctx, via); via != "" && err == nil && t.Labels[ensemble.LabelPlayer] != "" {
		by = fmt.Sprintf("Started by %s of ensemble %s (terminal %s), not by the person: ",
			t.Labels[ensemble.LabelPlayer], t.Labels[ensemble.LabelEnsemble], via)
	}
	work := "Split the goal into tasks with baton task add \"title\" --to NAME, and ask @you for decisions."
	if len(o.source.Items) > 0 {
		work = "Read the imported plan with baton task list --json before assigning work. Ask @you for decisions."
	}
	text := fmt.Sprintf("@%s %sYou conduct this ensemble. Goal: %s "+
		"No players yet: start them with baton add NAME --agent AGENT --spawn; the ensemble holds at most %d players, you included. "+
		work,
		m.Name, by, ensemble.Sentence(goal), c.Limit())
	p, err := r.st.PostVia(r.ctx, c, ensemble.You, via, text)
	if err != nil {
		return done, fmt.Errorf("ensemble %s runs, but the goal post to %s failed: %w", done.id, m.Name, err)
	}
	r.st.Notify(r.ctx, c, p)
	fmt.Fprintf(r.Stdout, "Posted the goal to %s (#%d).\n", m.Name, p.Seq)
	fmt.Fprintf(r.Stdout, "Next: baton status to watch the ensemble, baton log to read the board, %s attach %s to see %s work.\n",
		r.hcCommand(), got.Terminal, m.Name)
	return done, nil
}

// abandon undoes an init whose conductor failed to start: it ends what started and closes the ensemble.
func (r *runner) abandon(c *ensemble.Ensemble, started []ensemble.Player, name string, cause error) error {
	var ended, left []string
	for _, m := range started {
		if err := r.core.Kill(r.ctx, m.Terminal); err != nil {
			left = append(left, fmt.Sprintf("%s (%s: %v)", m.Name, m.Terminal, err))
			continue
		}
		ended = append(ended, fmt.Sprintf("%s (%s)", m.Name, m.Terminal))
	}
	msg := fmt.Sprintf("could not start %s: %v. Stopped there", name, cause)
	if len(ended) > 0 {
		msg += "; ended " + strings.Join(ended, ", ")
	}
	if len(left) > 0 {
		msg += "; could not end " + strings.Join(left, ", ")
	}
	if _, err := r.st.Close(r.ctx, c.ID, ensemble.You); err != nil {
		return fmt.Errorf("%s; could not close ensemble %s: %v", msg, c.ID, err)
	}
	return fmt.Errorf("%s; closed ensemble %s, which stays listed as closed", msg, c.ID)
}
