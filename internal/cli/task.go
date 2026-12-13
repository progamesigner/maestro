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

const taskUsage = `usage: baton task add "title" [--to NAME] | claim N | done N [--note TEXT] | drop N | list [--all] [--json]`

func (r *runner) task(args []string) error {
	if len(args) == 0 {
		return errors.New(taskUsage)
	}
	sub, args := args[0], args[1:]
	fs, id := r.flags("task " + sub)
	to := fs.String("to", "", "with add: claim the task for this member and tell it")
	note := fs.String("note", "", "with done: what came of it, for the lead")
	asJSON := fs.Bool("json", false, "with list: print JSON")
	all := fs.Bool("all", false, "with list: include finished tasks moved out of the crew document")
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
		return r.taskList(c, *all, *asJSON)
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
	if len(pos) != 1 {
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
		if t.Owner == crew.You {
			fmt.Fprintf(r.Stdout, "You have task #%d: %s\n", t.ID, t.Title)
		} else {
			fmt.Fprintf(r.Stdout, "%s has task #%d: %s\n", t.Owner, t.ID, t.Title)
		}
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
	default:
		return errors.New(taskUsage)
	}
	return nil
}

// tell posts a message and delivers it now where it can. The task change already happened, so a failed post
// is reported but does not fail the command.
func (r *runner) tell(c *crew.Crew, from, text string) {
	p, err := r.st.Post(r.ctx, c, from, text)
	if err != nil {
		fmt.Fprintln(r.Stderr, "baton: could not post:", err)
		return
	}
	r.reportPost(p, r.st.Notify(r.ctx, c, p))
}

func (r *runner) taskList(c *crew.Crew, all, asJSON bool) error {
	tasks := c.Tasks
	if all {
		var err error
		if tasks, err = r.st.AllTasks(r.ctx, c); err != nil {
			return err
		}
	}
	if asJSON {
		if tasks == nil {
			tasks = []crew.Task{}
		}
		return json.NewEncoder(r.Stdout).Encode(tasks)
	}
	if len(tasks) == 0 {
		fmt.Fprintln(r.Stdout, `No tasks yet. Add one with: baton task add "title" [--to NAME]`)
		return nil
	}
	tw := tabwriter.NewWriter(r.Stdout, 0, 0, 2, ' ', 0)
	for _, t := range tasks {
		line := fmt.Sprintf("  #%d\t%s\t%s\t%s", t.ID, t.State, orDash(t.Owner), t.Title)
		if t.Note != "" {
			line += " (" + t.Note + ")"
		}
		fmt.Fprintln(tw, line)
	}
	if !all && c.Archived > 0 {
		fmt.Fprintf(tw, "  and %d older finished tasks: baton task list --all\n", c.Archived)
	}
	return tw.Flush()
}
