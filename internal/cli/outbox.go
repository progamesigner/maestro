package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
)

// queued replaces the write commands when MAESTRO_OUTBOX=1: the crew documents on this core are then a mirror
// of the hub's, so writes go to the member's outbox and the hub applies them. Run consults it before dispatch.
var queued = map[string]func(r *runner, args []string) error{
	"cue":     func(r *runner, a []string) error { return r.queueCue(a, "") },
	"tutti":   func(r *runner, a []string) error { return r.queueCue(a, "@all ") },
	"lease":   (*runner).queueLease,
	"unlease": (*runner).queueUnlease,
	"pass":    (*runner).queuePass,
	"task":    (*runner).queueTask,
	"add": func(*runner, []string) error {
		return errors.New("add members on the hub; this machine has a copy of the crew")
	},
}

// onCopy lists the commands that also run as they are when MAESTRO_OUTBOX=1: they only read the crew. Run
// refuses every other command that queued does not replace. diff is refused: the hub names its folders.
var onCopy = map[string]bool{"read": true, "status": true, "snapshot": true, "wait": true, "outbox": true, "log": true, "peek": true, "install-remote": true}

func init() { commands["outbox"] = (*runner).outbox }

func (r *runner) outboxMember(c *crew.Crew) (string, error) {
	me, err := r.sender(c)
	if err != nil {
		return "", err
	}
	if c.Members[me] == nil {
		return "", errors.New("MAESTRO_OUTBOX needs MAESTRO_MEMBER set to your member name")
	}
	return me, nil
}

func (r *runner) queue(c *crew.Crew, me, op string, args any) error {
	n, err := r.st.Queue(r.ctx, c.ID, me, op, args)
	if err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Queued #%d for the hub.\n", n)
	return nil
}

func (r *runner) queueCue(args []string, prefix string) error {
	fs, id := r.flags("cue")
	if err := fs.Parse(args); err != nil {
		return err
	}
	text := strings.TrimSpace(prefix + strings.Join(fs.Args(), " "))
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me, err := r.outboxMember(c)
	if err != nil {
		return err
	}
	if _, err := c.CheckPost(me, text); err != nil {
		return err
	}
	return r.queue(c, me, crew.OpCue, crew.CueArgs{Text: text})
}

func (r *runner) queueLease(args []string) error {
	if len(args) > 0 && args[0] == "break" {
		return errors.New("lease break is not queued for the hub; ask the person or a lead on the hub's machine")
	}
	fs, id := r.flags("lease")
	ttl := fs.Duration("ttl", time.Hour, "how long to hold it")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: baton lease GLOB [--ttl 1h]")
	}
	if err := crew.ValidGlob(pos[0]); err != nil {
		return err
	}
	if *ttl <= 0 {
		return errors.New("a lease needs a positive --ttl")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me, err := r.outboxMember(c)
	if err != nil {
		return err
	}
	if err := c.MayLease(me); err != nil { // the hub would refuse it later; say so now
		return err
	}
	return r.queue(c, me, crew.OpLease, crew.LeaseArgs{Glob: pos[0], TTL: ttl.String()})
}

func (r *runner) queueUnlease(args []string) error {
	fs, id := r.flags("unlease")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return errors.New("usage: baton unlease [GLOB]")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me, err := r.outboxMember(c)
	if err != nil {
		return err
	}
	a := crew.UnleaseArgs{}
	if len(pos) == 1 {
		a.Glob = pos[0]
	}
	return r.queue(c, me, crew.OpUnlease, a)
}

func (r *runner) queuePass(args []string) error {
	fs, id := r.flags("pass")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: baton pass NAME")
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me, err := r.outboxMember(c)
	if err != nil {
		return err
	}
	if me != c.Lead {
		return fmt.Errorf("only the lead (%s) or you can pass the baton", c.Lead)
	}
	if pos[0] != crew.You && c.Members[pos[0]] == nil {
		return fmt.Errorf("%s is not in the crew", pos[0])
	}
	return r.queue(c, me, crew.OpPass, crew.PassArgs{To: pos[0]})
}

// outbox wait runs on a remote member's machine, called by the hub through hc exec --on.
func (r *runner) outbox(args []string) error {
	if len(args) == 0 || args[0] != "wait" {
		return errors.New("usage: baton outbox wait --crew ID --member NAME --after N [--timeout 25s]")
	}
	fs, id := r.flags("outbox wait")
	member := fs.String("member", "", "whose outbox")
	after := fs.Int("after", 0, "the last op the hub applied")
	timeout := fs.Duration("timeout", crew.RemoteWait, "how long to wait; exit 3 when nothing came")
	if _, err := parse(fs, args[1:]); err != nil {
		return err
	}
	if *id == "" || *member == "" {
		return errors.New("baton outbox wait needs --crew and --member")
	}
	ctx, cancel := context.WithTimeout(r.ctx, *timeout)
	defer cancel()
	ops, err := r.st.OutboxWait(ctx, *id, *member, *after)
	if errors.Is(err, context.DeadlineExceeded) {
		return errTimeout
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(r.Stdout).Encode(ops)
}

func (r *runner) queueTask(args []string) error {
	if len(args) == 0 || args[0] == "list" {
		return r.task(args) // reads the mirror, or prints the usage
	}
	sub, args := args[0], args[1:]
	fs, id := r.flags("task " + sub)
	to := fs.String("to", "", "with add: claim the task for this member and tell it")
	note := fs.String("note", "", "with done: what came of it, for the lead; with reopen: what is still wrong")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	op, ok := map[string]string{"add": crew.OpTaskAdd, "claim": crew.OpTaskClaim, "done": crew.OpTaskDone, "drop": crew.OpTaskDrop,
		"give": crew.OpTaskGive, "reopen": crew.OpTaskReopen}[sub]
	if !ok || len(pos) == 0 || (sub != "add" && len(pos) != 1+btoi(sub == "give")) {
		return errors.New(taskUsage)
	}
	a := crew.TaskArgs{Title: strings.Join(pos, " "), To: *to, Note: *note}
	if sub == "give" {
		a.To = pos[1]
	}
	if sub != "add" {
		if a.N, err = strconv.Atoi(strings.TrimPrefix(pos[0], "#")); err != nil {
			return fmt.Errorf("%q is not a task number", pos[0])
		}
		a.Title = ""
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me, err := r.outboxMember(c)
	if err != nil {
		return err
	}
	if _, err := c.CheckTask(me, op, a); err != nil {
		return err
	}
	return r.queue(c, me, op, a)
}
