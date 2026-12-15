package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
)

// shapes lists the members of each starting shape, lead first.
var shapes = map[string][]crew.Member{
	"pair": {
		{Name: "lead", Agent: "claude", Role: "lead", Mode: crew.Shared},
		{Name: "impl", Agent: "claude", Role: "implementer", Mode: crew.Shared},
	},
	"trio": {
		{Name: "lead", Agent: "claude", Role: "lead", Mode: crew.Shared},
		{Name: "impl", Agent: "claude", Role: "implementer", Mode: crew.Shared},
		{Name: "review", Agent: "codex", Role: "reviewer", Mode: crew.Readonly},
	},
}

type shapeOpts struct {
	name, cwd *string
	agents    map[string]*string // by member name
	noHooks   *bool
	notes     io.Writer // where to say which hooks it installed
}

func shapeFlags(fs *flag.FlagSet) shapeOpts {
	return shapeOpts{
		name:    fs.String("shape", "", "start an ensemble of new agents: pair (lead, implementer) or trio (and a reviewer)"),
		cwd:     fs.String("cwd", "", "with --shape: the folder the players work in (default: this one)"),
		noHooks: fs.Bool("no-hooks", false, "with --shape: do not install the lease hooks in the repository"),
		agents: map[string]*string{
			"lead":   fs.String("agent-lead", "", "with --shape: the lead's agent (default claude)"),
			"impl":   fs.String("agent-impl", "", "with --shape: the implementer's agent (default claude)"),
			"review": fs.String("agent-review", "", "with --shape trio: the reviewer's agent (default codex)"),
		},
	}
}

func (o shapeOpts) given() bool {
	if *o.cwd != "" || *o.noHooks {
		return true
	}
	for _, a := range o.agents {
		if *a != "" {
			return true
		}
	}
	return false
}

// initShape starts a crew of new agents. Once they all run, it returns them even when a later step fails. It checks every agent before it starts anything; if a member fails
// to start, it ends the members it started and closes the crew.
func (r *runner) initShape(title, goal string, o shapeOpts, noCourier bool) (initDone, error) {
	var done initDone
	base, ok := shapes[*o.name]
	if !ok {
		return done, fmt.Errorf("shape %q: use pair or trio", *o.name)
	}
	var missing []string
	if title == "" {
		missing = append(missing, "--title")
	}
	if goal == "" {
		missing = append(missing, "--goal (the lead's first post carries it)")
	}
	if len(missing) > 0 {
		return done, fmt.Errorf(`--shape %s needs %s; for example: baton init --shape %[1]s --title "Checkout revamp" --goal "Ship the cart behind a flag"`,
			*o.name, strings.Join(missing, " and "))
	}
	plan := make([]crew.Member, len(base))
	copy(plan, base)
	if len(plan) < 3 && *o.agents["review"] != "" {
		return done, errors.New("a pair has no reviewer; use --shape trio")
	}
	for i := range plan {
		if a := *o.agents[plan[i].Name]; a != "" {
			plan[i].Agent = a
		}
	}
	for _, m := range plan {
		if _, err := crew.AgentArgv(m.Agent, "", ""); err != nil {
			return done, err
		}
	}
	cwd, err := r.abs(*o.cwd)
	if err != nil {
		return done, err
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return done, fmt.Errorf("--cwd %s is not a folder here", cwd)
	}
	if !*o.noHooks {
		claude := false
		for _, m := range plan {
			claude = claude || (m.Mode == crew.Shared && m.Agent == "claude")
		}
		r.ensureHooks(cwd, claude, o.notes)
	}
	c, err := r.st.Init(r.ctx, title, goal, crew.You, nil)
	if err != nil {
		return done, err
	}
	lead := plan[0].Name
	briefs := *c
	briefs.Lead = lead // every brief names the lead it will have
	var started []crew.Member
	for i, m := range plan {
		got, err := r.spawn(&briefs, m, cwd, false) // the hooks went in above
		if err == nil {
			started = append(started, got)
			if i == 0 {
				_, err = r.st.Pass(r.ctx, c.ID, crew.You, lead)
			}
		}
		if err != nil {
			return done, r.abandon(c, started, m.Name, err)
		}
	}
	fmt.Fprintf(r.Stdout, "Ensemble %s (%s) started as a %s, conducted by %s.\n", c.ID, crew.Flat(c.Title), *o.name, lead)
	done = initDone{id: c.ID, title: c.Title, lead: lead, members: started}
	if !noCourier {
		done.courier = r.launchCourier(c.ID)
	}
	if c, err = r.st.Load(r.ctx, c.ID); err != nil {
		return done, fmt.Errorf("ensemble %s runs, but reading it back for the goal post failed: %w", done.id, err)
	}
	var roster []string
	for _, m := range started[1:] {
		roster = append(roster, fmt.Sprintf("%s (%s, %s, %s)", m.Name, m.Agent, m.Role, m.Mode))
	}
	// An agent may start a crew of its own. It posts as you, since it is not a member here, but says who it is.
	via, by := r.terminalID(), ""
	if t, err := r.core.Get(r.ctx, via); via != "" && err == nil && t.Labels[crew.LabelMember] != "" {
		by = fmt.Sprintf("Started by %s of ensemble %s (terminal %s), not by the person: ",
			t.Labels[crew.LabelMember], t.Labels[crew.LabelCrew], via)
	}
	text := fmt.Sprintf("@%s %sYou lead this ensemble. Goal: %s Players: %s. "+
		"Split the goal into tasks with baton task add \"title\" --to NAME, and ask @you for decisions.",
		lead, by, crew.Sentence(goal), strings.Join(roster, ", "))
	p, err := r.st.PostVia(r.ctx, c, crew.You, via, text)
	if err != nil {
		return done, fmt.Errorf("ensemble %s runs, but the goal post to %s failed: %w", done.id, lead, err)
	}
	r.st.Notify(r.ctx, c, p)
	fmt.Fprintf(r.Stdout, "Posted the goal to %s (#%d).\n", lead, p.Seq)
	fmt.Fprintf(r.Stdout, "Next: baton status to watch the ensemble, baton log to read the board, hc attach %s to see %s work.\n",
		started[0].Terminal, lead)
	return done, nil
}

// abandon undoes a shape that failed while starting member name: it ends the members started so far and closes the crew.
func (r *runner) abandon(c *crew.Crew, started []crew.Member, name string, cause error) error {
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
	if _, err := r.st.Close(r.ctx, c.ID, crew.You); err != nil {
		return fmt.Errorf("%s; could not close ensemble %s: %v", msg, c.ID, err)
	}
	return fmt.Errorf("%s; closed ensemble %s, which stays listed as closed", msg, c.ID)
}
