package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/progamesigner/maestro/internal/ensemble"
)

const taskUsage = `usage: baton task add "title" [--to NAME] | claim N | done N [--note TEXT] | drop N | give N NAME | reopen N [--note TEXT] | list [--json]`

func (r *runner) task(args []string) error {
	if len(args) == 0 {
		return errors.New(taskUsage)
	}
	sub, args := args[0], args[1:]
	fs, id := r.flags("task " + sub)
	to := fs.String("to", "", "with add: claim the task for this player and tell it")
	note := fs.String("note", "", "with done: what came of it, for the conductor; with reopen: what is still wrong")
	asJSON := fs.Bool("json", false, "with list: print JSON")
	c, pos, err := r.target(fs, id, args, "")
	if err != nil {
		return err
	}
	if sub == "list" {
		return r.taskList(c, *asJSON)
	}
	me, err := r.sender(c)
	if err != nil {
		return err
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
			fmt.Fprintf(r.Stdout, ", claimed by %s", ensemble.Flat(t.Owner))
		}
		fmt.Fprintln(r.Stdout, ".")
		if t.Owner != "" && t.Owner != me {
			r.tell(c, me, ensemble.TaskNotice(t.Owner, t.ID, t.Title))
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
		if t.Owner == ensemble.You {
			fmt.Fprintf(r.Stdout, "You have task #%d: %s\n", t.ID, ensemble.Flat(t.Title))
		} else {
			fmt.Fprintf(r.Stdout, "%s has task #%d: %s\n", ensemble.Flat(t.Owner), t.ID, ensemble.Flat(t.Title))
		}
	case "done":
		t, c, err := r.st.FinishTask(r.ctx, c.ID, n, me, *note)
		if err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Task #%d is done.\n", t.ID)
		if c.Conductor != me {
			what := t.Note
			if what == "" {
				what = t.Title
			}
			r.tell(c, me, ensemble.TaskDoneNotice(c.Conductor, t.ID, what))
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
		fmt.Fprintf(r.Stdout, "%s has task #%d: %s\n", ensemble.Flat(t.Owner), t.ID, ensemble.Flat(t.Title))
		if text := ensemble.GiveNotice(c, t, prev, me); text != "" {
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
			fmt.Fprintf(r.Stdout, "Task #%d is %s's again", t.ID, ensemble.Flat(t.Owner))
		}
		if t.Note != "" {
			fmt.Fprintf(r.Stdout, ": %s", ensemble.Flat(t.Note))
		}
		fmt.Fprintln(r.Stdout)
		if text := ensemble.ReopenNotice(c, t, me); text != "" {
			r.tell(c, me, text)
		}
	default:
		return errors.New(taskUsage)
	}
	return nil
}

// tell posts a notice and delivers it now where it can. The task change already happened, so a failed post
// is reported but does not fail the command.
func (r *runner) tell(c *ensemble.Ensemble, from, text string) {
	p, err := r.st.Notice(r.ctx, c, from, r.terminalID(), text)
	if err != nil {
		fmt.Fprintln(r.Stderr, "baton: could not post:", err)
		return
	}
	r.reportPost(c, p, r.st.Notify(r.ctx, c, p))
}

func (r *runner) taskList(c *ensemble.Ensemble, asJSON bool) error {
	if asJSON {
		tasks := c.Tasks
		if tasks == nil {
			tasks = []ensemble.Task{}
		}
		return json.NewEncoder(r.Stdout).Encode(tasks)
	}
	if len(c.Tasks) == 0 {
		fmt.Fprintln(r.Stdout, `No tasks yet. Add one with: baton task add "title" [--to NAME]`)
		return nil
	}
	tw := tabwriter.NewWriter(r.Stdout, 0, 0, 2, ' ', 0)
	for _, t := range c.Tasks {
		line := fmt.Sprintf("  #%d\t%s\t%s\t%s", t.ID, ensemble.Flat(t.State), orDash(t.Owner), ensemble.Flat(t.Title))
		if t.Note != "" {
			line += " (" + ensemble.Flat(t.Note) + ")"
		}
		fmt.Fprintln(tw, line)
	}
	return tw.Flush()
}
