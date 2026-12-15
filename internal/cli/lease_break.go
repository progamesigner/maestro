package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/progamesigner/maestro/internal/ensemble"
)

const leaseBreakUsage = "usage: baton lease break GLOB|NAME [--player | --glob]"

// leaseBreak releases leases another player holds, tells each holder on the board, and says what it did.
func (r *runner) leaseBreak(args []string) error {
	fs, id := r.flags("lease break")
	player := fs.Bool("player", false, "NAME is a player: break every lease it holds")
	glob := fs.Bool("glob", false, "GLOB is a leased pattern, even if a player has the same name")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || (*player && *glob) {
		return errors.New(leaseBreakUsage)
	}
	kind := ensemble.BreakAuto
	if *player {
		kind = ensemble.BreakPlayer
	} else if *glob {
		kind = ensemble.BreakGlob
	}
	c, err := r.ensemble(*id)
	if err != nil {
		return err
	}
	me := r.me(c)
	broken, err := r.st.BreakLease(r.ctx, c.ID, me, pos[0], kind)
	if err != nil {
		return err
	}
	byHolder := map[string][]string{}
	var holders []string
	for _, l := range broken {
		if byHolder[l.Player] == nil {
			holders = append(holders, l.Player)
		}
		byHolder[l.Player] = append(byHolder[l.Player], l.Glob)
	}
	for _, h := range holders {
		paths := strings.Join(byHolder[h], ", ")
		flat := ensemble.Flat(h)
		fmt.Fprintf(r.Stdout, "Broke %s's lease on %s.", flat, ensemble.Flat(paths))
		if h == me {
			fmt.Fprintln(r.Stdout)
			continue
		}
		text := fmt.Sprintf("@%s I broke your lease on %s; others may change those paths now. Ask me before you take it again.",
			h, paths)
		p, err := r.st.Post(r.ctx, c, me, text)
		if err != nil {
			fmt.Fprintf(r.Stdout, " Could not tell %s: %s\n", flat, ensemble.Flat(err.Error()))
			continue
		}
		r.st.Notify(r.ctx, c, p)
		fmt.Fprintf(r.Stdout, " Told %s in #%d.\n", flat, p.Seq)
	}
	return nil
}
