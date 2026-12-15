package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
)

const leaseBreakUsage = "usage: baton lease break GLOB|NAME [--player | --glob]"

// leaseBreak releases leases another member holds, tells each holder on the board, and says what it did.
func (r *runner) leaseBreak(args []string) error {
	fs, id := r.flags("lease break")
	member := fs.Bool("player", false, "NAME is a player: break every lease it holds")
	fs.BoolFunc("member", "old name of --player", func(string) error {
		r.renamed("--member", "--player")
		*member = true
		return nil
	})
	glob := fs.Bool("glob", false, "GLOB is a leased pattern, even if a player has the same name")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || (*member && *glob) {
		return errors.New(leaseBreakUsage)
	}
	kind := crew.BreakAuto
	if *member {
		kind = crew.BreakMember
	} else if *glob {
		kind = crew.BreakGlob
	}
	c, err := r.crew(*id)
	if err != nil {
		return err
	}
	me := r.me(c)
	broken, err := r.st.BreakLease(r.ctx, c.ID, me, pos[0], kind)
	if err != nil {
		return err
	}
	byHolder := map[string][]crew.Lease{}
	var holders []string
	for _, l := range broken {
		if byHolder[l.Member] == nil {
			holders = append(holders, l.Member)
		}
		byHolder[l.Member] = append(byHolder[l.Member], l)
	}
	for _, h := range holders {
		var globs []string
		for _, l := range byHolder[h] {
			globs = append(globs, l.Glob)
		}
		flat := crew.Flat(h)
		fmt.Fprintf(r.Stdout, "Broke %s's lease on %s.", flat, crew.Flat(strings.Join(globs, ", ")))
		if h == me {
			fmt.Fprintln(r.Stdout)
			continue
		}
		text := fmt.Sprintf("@%s I broke your lease on %s; others may change those paths now. Ask me before you take it again.",
			h, strings.Join(globs, ", "))
		p, err := r.st.Post(r.ctx, c, me, text)
		if err != nil {
			fmt.Fprintf(r.Stdout, " Could not tell %s: %s\n", flat, crew.Flat(err.Error()))
			continue
		}
		r.st.Notify(r.ctx, c, p)
		fmt.Fprintf(r.Stdout, " Told %s in #%d.\n", flat, p.Seq)
	}
	return nil
}
