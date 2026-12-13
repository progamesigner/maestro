package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/progamesigner/maestro/internal/crew"
)

// exitCode ends baton with that code and no message.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

// With MAESTRO_OUTBOX=1 the crew documents on this core are a mirror of the hub's, so writes go to the
// member's outbox instead, and the hub applies them.
func init() {
	queued := map[string]func(r *runner, args []string) error{
		"cue":     func(r *runner, a []string) error { return r.queueCue(a, "") },
		"tutti":   func(r *runner, a []string) error { return r.queueCue(a, "@all ") },
		"lease":   (*runner).queueLease,
		"unlease": (*runner).queueUnlease,
		"pass":    (*runner).queuePass,
		"add": func(*runner, []string) error {
			return errors.New("add members on the hub; this machine has a copy of the crew")
		},
	}
	for name, q := range queued {
		local := commands[name]
		commands[name] = func(r *runner, args []string) error {
			if r.Getenv("MAESTRO_OUTBOX") == "1" {
				return q(r, args)
			}
			return local(r, args)
		}
	}
	commands["outbox"] = (*runner).outbox
}

func (r *runner) outboxMember(c *crew.Crew) (string, error) {
	me := r.me(c)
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
		return exitCode(3)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(r.Stdout).Encode(ops)
}
