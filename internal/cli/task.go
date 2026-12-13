package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/progamesigner/maestro/internal/crew"
)

func init() { commands["task"] = (*runner).task }

const taskUsage = `usage: baton task add "title" [--to NAME] | claim N | done N [--note TEXT] | drop N | give N NAME | reopen N [--note TEXT] | list [--json]`

func (r *runner) task(args []string) error {
	if len(args) == 0 {
		return errors.New(taskUsage)
	}
	sub, args := args[0], args[1:]
	fs, id := r.flags("task " + sub)
	to := fs.String("to", "", "with add: claim the task for this member and tell it")
	note := fs.String("note", "", "with done: what came of it, for the lead; with reopen: what is still wrong")
	asJSON := fs.Bool("json", false, "with list: print JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me := r.me(c)
	if sub == "list" {
		return r.taskList(c, *asJSON)
	}
	if sub == "add" {
		if len(pos) == 0 {
			return errors.New(taskUsage)
		}
		t, err := r.st.AddTask(r.ctx, c.ID, me, strings.Join(pos, " "), *to)
		if err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Task #%d added", t.ID)
		if t.Owner != "" {
			fmt.Fprintf(r.Stdout, ", claimed by %s", t.Owner)
		}
		fmt.Fprintln(r.Stdout, ".")
		if t.Owner != "" && t.Owner != me {
			r.tell(c, me, fmt.Sprintf("@%s task #%d: %s", t.Owner, t.ID, t.Title))
		}
		return nil
	}
	if len(pos) != 1+btoi(sub == "give") {
		return errors.New(taskUsage)
	}
	n, err := strconv.Atoi(strings.TrimPrefix(pos[0], "#"))
	if err != nil {
		return fmt.Errorf("%q is not a task number", pos[0])
	}
	switch sub {
	case "claim":
		t, err := r.st.ClaimTask(r.ctx, c.ID, n, me)
		if err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "%s has task #%d: %s\n", t.Owner, t.ID, t.Title)
	case "done":
		t, c, err := r.st.FinishTask(r.ctx, c.ID, n, me, *note)
		if err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Task #%d is done.\n", t.ID)
		if c.Lead != me {
			what := t.Note
			if what == "" {
				what = t.Title
			}
			r.tell(c, me, fmt.Sprintf("@%s task #%d done: %s", c.Lead, t.ID, what))
		}
	case "drop":
		t, err := r.st.DropTask(r.ctx, c.ID, n, me)
		if err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Task #%d is open again.\n", t.ID)
	case "give":
		t, prev, c, err := r.st.GiveTask(r.ctx, c.ID, n, me, pos[1])
		if err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "%s has task #%d: %s\n", t.Owner, t.ID, t.Title)
		if text := crew.GiveNotice(c, t, prev, me); text != "" {
			r.tell(c, me, text)
		}
	case "reopen":
		t, c, err := r.st.ReopenTask(r.ctx, c.ID, n, me, *note)
		if err != nil {
			return err
		}
		if t.Owner == "" {
			fmt.Fprintf(r.Stdout, "Task #%d is open again", t.ID)
		} else {
			fmt.Fprintf(r.Stdout, "Task #%d is %s's again", t.ID, t.Owner)
		}
		if t.Note != "" {
			fmt.Fprintf(r.Stdout, ": %s", t.Note)
		}
		fmt.Fprintln(r.Stdout)
		if text := crew.ReopenNotice(c, t, me); text != "" {
			r.tell(c, me, text)
		}
	default:
		return errors.New(taskUsage)
	}
	return nil
}

// tell posts a notice and delivers it now where it can. The task change already happened, so a failed post
// is reported but does not fail the command.
func (r *runner) tell(c *crew.Crew, from, text string) {
	p, err := r.st.Notice(r.ctx, c, from, text)
	if err != nil {
		fmt.Fprintln(r.Stderr, "baton: could not post:", err)
		return
	}
	var sent []string
	for _, d := range r.st.Notify(r.ctx, c, p) {
		if d.Posts > 0 {
			sent = append(sent, d.Member)
		}
	}
	fmt.Fprintf(r.Stdout, "Posted #%d.", p.Seq)
	if len(sent) > 0 {
		fmt.Fprintf(r.Stdout, " Delivered to %s.", strings.Join(sent, ", "))
	}
	fmt.Fprintln(r.Stdout)
}

func (r *runner) taskList(c *crew.Crew, asJSON bool) error {
	if asJSON {
		tasks := c.Tasks
		if tasks == nil {
			tasks = []crew.Task{}
		}
		return json.NewEncoder(r.Stdout).Encode(tasks)
	}
	if len(c.Tasks) == 0 {
		fmt.Fprintln(r.Stdout, `No tasks yet. Add one with: baton task add "title" [--to NAME]`)
		return nil
	}
	tw := tabwriter.NewWriter(r.Stdout, 0, 0, 2, ' ', 0)
	for _, t := range c.Tasks {
		line := fmt.Sprintf("  #%d\t%s\t%s\t%s", t.ID, t.State, orDash(t.Owner), t.Title)
		if t.Note != "" {
			line += " (" + t.Note + ")"
		}
		fmt.Fprintln(tw, line)
	}
	return tw.Flush()
}
