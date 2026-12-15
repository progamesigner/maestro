package cli

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/progamesigner/maestro/internal/ensemble"
)

// limit shows or sets how many players the ensemble may hold; only the person may set it.
func (r *runner) limit(args []string) error {
	fs, id := r.flags("limit")
	c, pos, err := r.target(fs, id, args, "[N]")
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		fmt.Fprintf(r.Stdout, "Ensemble %s has %d of %d players.\n", c.ID, len(c.Players), c.Limit())
		return nil
	}
	n, err := strconv.Atoi(pos[0])
	if err != nil {
		return fmt.Errorf("baton limit %s: give a number", pos[0])
	}
	if me, err := r.sender(c); err != nil {
		return err
	} else if me != ensemble.You {
		return errors.New("only you can change the player limit; ask @you")
	}
	if c, err = r.st.SetLimit(r.ctx, c.ID, n); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Ensemble %s may hold %d players now.\n", c.ID, c.Limit())
	return nil
}
